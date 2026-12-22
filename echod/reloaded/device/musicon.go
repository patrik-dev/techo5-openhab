package device

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/mass"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// maPlayOnWithin bounds a start on another speaker or a group, which goes on after the answer.
const maPlayOnWithin = 20 * time.Second

// fillers are words of a spoken target that name nothing.
var fillers = map[string]bool{"gruppe": true, "der": true, "die": true, "das": true, "dem": true, "den": true,
	"auf": true, "im": true, "in": true, "lautsprecher": true, "echo": true}

// targetWords are the words of a name that tell speakers apart; all of them if none does.
func targetWords(s string) []string {
	all := strings.Fields(foldWords(s))
	var out []string
	for _, w := range all {
		if !fillers[w] {
			out = append(out, w)
		}
	}
	if len(out) == 0 {
		return all
	}
	return out
}

// pickTarget is the player meant by name: the one called so, else the only one whose name has all the
// words ("Dot" is "Echo Dot").
func pickTarget(ps []mass.Player, name string) (mass.Player, error) {
	var names []string
	var same, part []mass.Player
	words := targetWords(name)
	for _, p := range ps {
		if !p.Available || p.Name == "" {
			continue
		}
		names = append(names, p.Name)
		own := targetWords(p.Name)
		if slices.Equal(own, words) {
			same = append(same, p)
		}
		if len(words) > 0 && !slices.ContainsFunc(words, func(w string) bool { return !slices.Contains(own, w) }) {
			part = append(part, p)
		}
	}
	for _, hits := range [][]mass.Player{same, part} {
		if len(hits) == 1 {
			return hits[0], nil
		}
	}
	return mass.Player{}, &mass.TargetError{Names: distinct(names, len(names))}
}

// target looks the speaker or group called name up; here: it is this device.
func (c *musicCtl) target(ctx context.Context, name string) (p mass.Player, here bool, err error) {
	if c.ma == nil {
		return p, false, mass.ErrNotConfigured
	}
	ps, err := c.ma.Players(ctx)
	c.w.note(ctx, err)
	if err != nil {
		return p, false, orDone(ctx, err)
	}
	if p, err = pickTarget(ps, name); err != nil {
		return p, false, err
	}
	own, err := c.w.Player(ctx)
	return p, err == nil && own.ID == p.ID, nil // not found itself: the other one can still play
}

// orDone is ctx's error if it is over (the turn ran out of time), else err.
func orDone(ctx context.Context, err error) error {
	if cerr := ctx.Err(); cerr != nil {
		return cerr
	}
	return err
}

// grouped says whether this device plays as part of a group of MA.
func (c *musicCtl) grouped(ctx context.Context) bool {
	if c.w == nil {
		return false
	}
	_, g := c.w.playsFrom(ctx)
	return g
}

// SongPlayOn is SongPlay on another speaker or group of MA.
func (c *musicCtl) SongPlayOn(ctx context.Context, target, track, artist string) (string, string, []string, error) {
	p, here, err := c.target(ctx, target)
	if err != nil {
		return "", "", nil, err
	}
	if here {
		played, cands, err := c.SongPlay(ctx, track, artist)
		return played, p.Name, cands, err
	}
	res, err := c.ma.Search(ctx, track, artist)
	c.w.note(ctx, err)
	if err != nil {
		return "", p.Name, nil, orDone(ctx, err)
	}
	hit, cands, ok := pickSong(res, track, artist)
	if !ok {
		return "", p.Name, cands, nil
	}
	played, err := c.playOn(ctx, p, hitName(hit), hit.URI)
	return played, p.Name, nil, err
}

// RadioPlayOn has MA play a station on another speaker or group.
func (c *musicCtl) RadioPlayOn(ctx context.Context, target, name string) (string, string, []string, error) {
	p, here, err := c.target(ctx, target)
	if err != nil {
		return "", "", nil, err
	}
	if here {
		played, cands, err := c.RadioPlay(ctx, name)
		return played, p.Name, cands, err
	}
	st, cands, err := c.pickStation(ctx, name)
	if err != nil || st.Name == "" {
		return "", p.Name, cands, err
	}
	played, err := c.playOn(ctx, p, st.Name, st.URL)
	return played, p.Name, nil, err
}

// playOn has MA play uri on p. MA answers once it plays there, for a group after several seconds: after
// songWait, or at the turn's end, the answer is music.ErrStarting and the start goes on.
func (c *musicCtl) playOn(ctx context.Context, p mass.Player, name, uri string) (string, error) {
	if own, err := c.w.Player(ctx); err == nil && slices.Contains(p.Members, own.ID) && c.rcv != nil {
		// The group plays here too, as in SongPlay.
		c.cancelMAStop()
		c.rcv.Unsilence()
		c.rcv.SetFromMA(true)
	}
	if err := ctx.Err(); err != nil {
		return "", err // too late to start anything
	}
	done := make(chan error, 1)
	safego.Go("music assistant play on", func() {
		pctx, cancel := context.WithTimeout(context.Background(), maPlayOnWithin)
		defer cancel()
		err := c.ma.PlayMedia(pctx, p.QueueID, uri)
		c.w.note(pctx, err)
		c.w.forgetActive()
		done <- err
	})
	t := time.NewTimer(c.songWait)
	defer t.Stop()
	select {
	case err := <-done:
		if err != nil {
			return "", err
		}
		return name, nil
	case <-t.C:
	case <-ctx.Done():
	}
	return name, music.ErrStarting
}

// onlyPlaying is the player or group MA plays on, if there is exactly one; here: it is this device alone.
func (c *musicCtl) onlyPlaying(ctx context.Context) (p mass.Player, here, ok bool) {
	ps, err := c.ma.Players(ctx)
	if err != nil {
		return p, false, false
	}
	from := ""
	for _, x := range ps {
		if !x.Available || !maPlays(x.State) {
			continue
		}
		q, err := c.ma.ActiveQueue(ctx, x.ID)
		if err != nil || (from != "" && q.ID != from) {
			return p, false, false
		}
		from = q.ID
	}
	for _, x := range ps {
		if from != "" && x.QueueID == from {
			own, err := c.w.Player(ctx)
			return x, err == nil && own.ID == x.ID, true
		}
	}
	return p, false, false
}

// StopOn stops MA on another speaker or group; the music of a group a speaker plays in ends as a whole.
func (c *musicCtl) StopOn(ctx context.Context, target string) (string, error) {
	p, here, err := c.target(ctx, target)
	if te := (*mass.TargetError)(nil); errors.As(err, &te) {
		var only bool
		if p, here, only = c.onlyPlaying(ctx); only {
			err = nil // a name misheard ("Nord" for "Dot"): no other music can be meant
		}
	}
	if err != nil {
		return "", err
	}
	if here {
		return p.Name, c.Stop(ctx)
	}
	q, err := c.ma.ActiveQueue(ctx, p.ID)
	c.w.note(ctx, err)
	switch {
	case errors.Is(err, mass.ErrPlayerMissing), err == nil && !maPlays(q.State):
		return p.Name, music.ErrNothingPlaying
	case err != nil:
		return p.Name, orDone(ctx, err)
	}
	if from, _ := c.w.playsFrom(ctx); from == q.ID && c.onAirPlay() {
		return p.Name, c.Stop(ctx) // the same music plays here
	}
	err = c.ma.Stop(ctx, q.ID)
	c.w.note(ctx, err)
	if err != nil {
		return p.Name, orDone(ctx, err)
	}
	return p.Name, nil
}
