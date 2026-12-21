package radio

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// HLS is fetched in Go, like every other stream, so that every playlist and segment address passes
// the same checks (P3-R5); ffmpeg only ever reads the segments' bytes from its stdin.

// errHLSGone: a live playlist or its segments stopped being served; the source reconnects.
var errHLSGone = errors.New("HLS stream no longer served")

// maxMissingSegments is how many segments in a row may be missing (4xx) before the feed ends.
const maxMissingSegments = 3

// errUnsupportedHLS: fMP4 segments (#EXT-X-MAP) or encrypted ones (#EXT-X-KEY other than NONE).
var errUnsupportedHLS = errors.New("HLS form not supported")

const (
	minVariantBandwidth = 64000    // bit/s: the lowest audio variant at least this good is taken
	liveStartSegments   = 3        // a live stream starts this many segments before its end
	maxSegmentBytes     = 16 << 20 // one segment, at most
	maxPlaylistLines    = 10000
)

// variant is one stream of a master playlist.
type variant struct {
	uri       string
	bandwidth int
	audio     bool // CODECS names no video codec
}

// minTarget is the least target duration taken from a playlist, so a tiny one does not make the
// feed reload it in a tight loop.
const minTarget = time.Second

// mediaPlaylist is one load of a media playlist.
type mediaPlaylist struct {
	target time.Duration
	seq    int64    // media sequence number of segs[0]
	segs   []string // absolute addresses
	end    bool     // #EXT-X-ENDLIST
}

// parsePlaylist reads an M3U8 playlist fetched from base: a master (variants) or a media playlist.
// Every address in it must pass allowed, or the whole playlist is refused (errNotPublic) before
// anything in it is fetched.
func parsePlaylist(base *url.URL, data string, allowed func(string) bool) ([]variant, *mediaPlaylist, error) {
	var vars []variant
	pl := &mediaPlaylist{target: 6 * time.Second}
	var pending *variant
	resolve := func(ref string) (string, error) {
		r, err := url.Parse(ref)
		if err != nil {
			return "", errNotPublic
		}
		abs := base.ResolveReference(r).String()
		if !allowed(abs) {
			return "", errNotPublic
		}
		return abs, nil
	}
	sc := bufio.NewScanner(strings.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 64<<10)
	for n := 0; sc.Scan(); n++ {
		if n > maxPlaylistLines {
			return nil, nil, errNotAudio
		}
		line := strings.TrimSpace(sc.Text())
		switch {
		case line == "":
		case strings.HasPrefix(line, "#EXT-X-STREAM-INF:"):
			a := attrs(strings.TrimPrefix(line, "#EXT-X-STREAM-INF:"))
			bw, _ := strconv.Atoi(a["BANDWIDTH"])
			c := strings.ToLower(a["CODECS"])
			video := strings.Contains(c, "avc") || strings.Contains(c, "hvc") || strings.Contains(c, "hev") ||
				strings.Contains(c, "vp0") || strings.Contains(c, "av01")
			pending = &variant{bandwidth: bw, audio: !video}
		case strings.HasPrefix(line, "#EXT-X-TARGETDURATION:"):
			if v, err := strconv.ParseFloat(strings.TrimPrefix(line, "#EXT-X-TARGETDURATION:"), 64); err == nil && v > 0 && v < 120 {
				pl.target = max(time.Duration(v*float64(time.Second)), minTarget)
			}
		case strings.HasPrefix(line, "#EXT-X-MEDIA-SEQUENCE:"):
			pl.seq, _ = strconv.ParseInt(strings.TrimPrefix(line, "#EXT-X-MEDIA-SEQUENCE:"), 10, 64)
		case strings.HasPrefix(line, "#EXT-X-KEY:"):
			if m := attrs(strings.TrimPrefix(line, "#EXT-X-KEY:"))["METHOD"]; !strings.EqualFold(m, "NONE") {
				return nil, nil, errUnsupportedHLS
			}
		case strings.HasPrefix(line, "#EXT-X-MAP"):
			return nil, nil, errUnsupportedHLS
		case line == "#EXT-X-ENDLIST":
			pl.end = true
		case strings.HasPrefix(line, "#"):
		default:
			abs, err := resolve(line)
			if err != nil {
				return nil, nil, err
			}
			if pending != nil {
				pending.uri = abs
				vars = append(vars, *pending)
				pending = nil
			} else {
				pl.segs = append(pl.segs, abs)
			}
		}
	}
	if len(vars) > 0 {
		return vars, nil, nil
	}
	if len(pl.segs) == 0 && !pl.end {
		return nil, nil, errNotAudio
	}
	return nil, pl, nil
}

// attrs reads an M3U8 attribute list (KEY=value,KEY="quoted, with commas").
func attrs(s string) map[string]string {
	out := map[string]string{}
	for s != "" {
		k, rest, ok := strings.Cut(s, "=")
		if !ok {
			break
		}
		var v string
		if strings.HasPrefix(rest, `"`) {
			end := strings.Index(rest[1:], `"`)
			if end < 0 {
				v, s = rest[1:], ""
			} else {
				v, s = rest[1:1+end], strings.TrimPrefix(rest[2+end:], ",")
			}
		} else {
			v, s, _ = strings.Cut(rest, ",")
		}
		out[strings.ToUpper(strings.TrimSpace(k))] = v
	}
	return out
}

// chooseVariant takes the lowest-bandwidth audio-only variant of at least 64 kbit/s (among all
// variants if none is audio-only), or else the first.
func chooseVariant(vars []variant) variant {
	cand := make([]variant, 0, len(vars))
	for _, v := range vars {
		if v.audio {
			cand = append(cand, v)
		}
	}
	if len(cand) == 0 {
		cand = vars
	}
	best := -1
	for i, v := range cand {
		if v.bandwidth >= minVariantBandwidth && (best < 0 || v.bandwidth < cand[best].bandwidth) {
			best = i
		}
	}
	if best < 0 {
		return cand[0]
	}
	return cand[best]
}

// loadPlaylist fetches and parses a playlist through the checked client.
func (s *source) loadPlaylist(ctx context.Context, u string) ([]variant, *mediaPlaylist, string, error) {
	resp, err := s.get(ctx, u, false)
	if err != nil {
		return nil, nil, "", err
	}
	data, err := readPlaylist(resp)
	if err != nil {
		return nil, nil, "", err
	}
	final := resp.Request.URL
	vars, pl, err := parsePlaylist(final, string(data), s.pol.url)
	return vars, pl, final.String(), err
}

// openHLS follows an HLS address (data, when not nil, is its already fetched text, from base) to a
// media playlist, checks it, and returns a feed of its segments' bytes.
func (s *source) openHLS(ctx context.Context, u string, base *url.URL, data []byte) (input, error) {
	var vars []variant
	var pl *mediaPlaylist
	var err error
	if data != nil {
		vars, pl, err = parsePlaylist(base, string(data), s.pol.url)
		u = base.String()
	} else {
		vars, pl, u, err = s.loadPlaylist(ctx, u)
	}
	if err != nil {
		return input{}, err
	}
	if pl == nil {
		v := chooseVariant(vars)
		var nested []variant
		nested, pl, u, err = s.loadPlaylist(ctx, v.uri)
		if err != nil {
			return input{}, err
		}
		if pl == nil || len(nested) > 0 {
			return input{}, errNotAudio
		}
	}
	return input{body: s.newHLSFeed(ctx, u, pl)}, nil
}

// hlsFeed reads a media playlist's segments in order, reloading a live playlist, and hands their
// bytes on through a pipe (no buffer beyond the segment being copied: ffmpeg sets the pace).
type hlsFeed struct {
	pr     *io.PipeReader
	cancel context.CancelFunc
	done   chan struct{}
}

func (s *source) newHLSFeed(ctx context.Context, u string, pl *mediaPlaylist) *hlsFeed {
	ctx, cancel := context.WithCancel(ctx)
	pr, pw := io.Pipe()
	h := &hlsFeed{pr: pr, cancel: cancel, done: make(chan struct{})}
	safego.Go("radio HLS feed", func() {
		defer close(h.done)
		err := errHLSGone // if feedHLS panics: the source reconnects
		safego.Run("radio HLS feed", func() { err = s.feedHLS(ctx, u, pl, pw) })
		if err == nil {
			err = io.EOF
		}
		pw.CloseWithError(err)
	})
	return h
}

func (h *hlsFeed) Read(p []byte) (int, error) { return h.pr.Read(p) }

// Close ends the feed and waits for its goroutine.
func (h *hlsFeed) Close() error {
	h.cancel()
	_ = h.pr.Close()
	<-h.done
	return nil
}

// feedHLS copies segments to w: each media sequence number once, starting near the live end (or at
// the start of a finished playlist), reloading the playlist after its target duration (half of it
// when nothing new came). A reload whose numbering jumped back (the server restarted it) is taken up
// at its live end again. Any error ends the feed; the source then reconnects.
func (s *source) feedHLS(ctx context.Context, u string, pl *mediaPlaylist, w io.Writer) error {
	next := liveStart(pl)
	missing := 0
	for {
		if next < pl.seq {
			next = pl.seq // fell behind the window: carry on with the oldest still listed
		}
		if last := pl.seq + int64(len(pl.segs)) - 1; last < next-seqSlack {
			next = liveStart(pl) // numbering jumped back: everything listed would be skipped
		}
		progressed := false
		for i, seg := range pl.segs {
			if pl.seq+int64(i) < next {
				continue
			}
			if err := s.copySegment(ctx, seg, w); err != nil {
				// A live CDN may list a segment it no longer (or not yet) serves: skip a few.
				if !errors.Is(err, errRefused) {
					return err
				}
				if missing++; missing > maxMissingSegments {
					return errHLSGone
				}
			} else {
				missing = 0
			}
			next = pl.seq + int64(i) + 1
			progressed = true
		}
		if pl.end {
			return nil
		}
		wait := pl.target
		if !progressed {
			wait /= 2
		}
		if s.reload > 0 {
			wait = s.reload
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
		vars, npl, _, err := s.loadPlaylist(ctx, u)
		if errors.Is(err, errRefused) {
			return errHLSGone // worked a moment ago: reconnect rather than give up
		}
		if err != nil {
			return err
		}
		if npl == nil || len(vars) > 0 {
			return errNotAudio
		}
		pl = npl
	}
}

// seqSlack is how far a reloaded playlist's last segment may lag behind the one fed last before its
// numbering counts as restarted: a CDN may hand out a copy one reload old.
const seqSlack = 2

// liveStart is the first sequence number to feed of pl: liveStartSegments before the end of a live
// playlist, the start of a finished one.
func liveStart(pl *mediaPlaylist) int64 {
	if !pl.end && len(pl.segs) > liveStartSegments {
		return pl.seq + int64(len(pl.segs)-liveStartSegments)
	}
	return pl.seq
}

// copySegment fetches one segment through the checked client and writes it to w.
func (s *source) copySegment(ctx context.Context, u string, w io.Writer) error {
	resp, err := s.get(ctx, u, false)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, err = io.Copy(w, io.LimitReader(resp.Body, maxSegmentBytes))
	return err
}
