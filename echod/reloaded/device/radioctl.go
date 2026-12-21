package device

import (
	"context"
	"errors"
	"image"
	"net/url"
	"path"
	"strings"
	"sync"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/radio"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/settings"
)

const (
	// radioNameMax is how many runes of a station's name a favorite saved on the Show keeps.
	radioNameMax = 100
	// radioLogosKept is how many logos the view's memory holds (the display keeps its scaled copies).
	radioLogosKept = 64
)

// radioCtl is the radio view on the device (display.RadioModel): it plays through musicCtl, saves
// favorites through the settings store as the page does (radio is a live section: the music plays
// on), and remembers every station that starts (radio.Recent).
//
// What the view reads while drawing (favorites, stations heard last, the station playing, logos) is
// served from memory and never waits: the store holds its lock while it writes the file, Recent while
// it writes its own, and a logo may need the disk or the network. Run keeps the copies fresh; a save
// or a station start here refreshes them at once.
type radioCtl struct {
	st     *settings.Store
	mc     *musicCtl
	recent *radio.Recent
	logos  *radio.Logos // nil: no logos
	subs   <-chan config.Config

	changed chan struct{} // the view's Changed, buffer 1

	// getLogo looks a logo up in the cache (Logos.Get); touchLogo marks one as used (Logos.Touch).
	// Both replaced in tests.
	getLogo   func(u string) (image.Image, bool)
	touchLogo func(u string)
	// beforeSave, if set, runs between reading the revision and saving (tests).
	beforeSave func()

	mu       sync.Mutex
	favs     []config.RadioStation
	list     []radio.Station
	last     radio.Station
	hasLast  bool
	open     bool // the view is open (its OnOpen)
	logoMem  map[string]image.Image
	logoBusy map[string]bool // looked up now, or not found since the last Ready
}

// newRadioCtl makes the radio view's model; logos may be nil (no logos: Logo never has one).
func newRadioCtl(st *settings.Store, mc *musicCtl, recent *radio.Recent, logos *radio.Logos) *radioCtl {
	r := &radioCtl{st: st, mc: mc, recent: recent, logos: logos, subs: st.Subscribe(),
		changed: make(chan struct{}, 1), logoMem: map[string]image.Image{}, logoBusy: map[string]bool{}}
	if logos != nil {
		r.getLogo = logos.Get
		r.touchLogo = logos.Touch
	}
	r.favs = st.Get().Radio.Favorites
	r.loadRecent()
	return r
}

// model is the view's model; onOpen hears when the view opens and closes (the player stage's Hold),
// and again (true) at each command from the open view, so a hold lasts as long as the view is used.
func (r *radioCtl) model(onOpen func(bool)) display.RadioModel {
	touch := func() {
		r.mu.Lock()
		open := r.open
		r.mu.Unlock()
		if open && onOpen != nil {
			onOpen(true)
		}
	}
	return display.RadioModel{
		Favorites: func() []config.RadioStation {
			r.mu.Lock()
			defer r.mu.Unlock()
			return append([]config.RadioStation(nil), r.favs...)
		},
		Recent: func() []config.RadioStation {
			r.mu.Lock()
			defer r.mu.Unlock()
			out := make([]config.RadioStation, 0, len(r.list))
			for _, s := range r.list {
				out = append(out, toConfig(s))
			}
			return out
		},
		Last: func() (config.RadioStation, bool) {
			r.mu.Lock()
			defer r.mu.Unlock()
			return toConfig(r.last), r.hasLast
		},
		Playing: r.playing,
		Play: func(ctx context.Context, st config.RadioStation) error {
			touch()
			return r.play(ctx, st)
		},
		Stop: func(ctx context.Context) error {
			touch()
			return r.mc.Stop(ctx)
		},
		Step: func(delta int) int {
			touch()
			return r.mc.Volume(nil, &delta)
		},
		Save: func(slot int, was string, st config.RadioStation) error {
			touch()
			return r.save(slot, was, st)
		},
		Remove: func(slot int, was string) error {
			touch()
			return r.remove(slot, was)
		},
		Logo:    r.logo,
		Changed: r.changed,
		OnOpen: func(open bool) {
			r.mu.Lock()
			opened := open && !r.open
			r.open = open
			r.mu.Unlock()
			if opened {
				r.touchLogos()
			}
			if onOpen != nil {
				onOpen(open)
			}
		},
	}
}

// touchLogos marks the logos the view shows (favorites, stations heard last, the last station) as
// used, in the background (it touches files): the view and radioCtl draw them from memory, which
// Logos does not see, and page searches must not trim them.
func (r *radioCtl) touchLogos() {
	if r.touchLogo == nil {
		return
	}
	r.mu.Lock()
	var urls []string
	for _, f := range r.favs {
		urls = append(urls, f.Logo)
	}
	for _, s := range r.list {
		urls = append(urls, s.Logo)
	}
	if r.hasLast {
		urls = append(urls, r.last.Logo)
	}
	r.mu.Unlock()
	touch := r.touchLogo
	safego.Go("radio logo touch", func() {
		seen := map[string]bool{}
		for _, u := range urls {
			if u = strings.TrimSpace(u); u != "" && !seen[u] {
				seen[u] = true
				touch(u)
			}
		}
	})
}

func toConfig(s radio.Station) config.RadioStation {
	return config.RadioStation{Name: s.Name, URL: s.URL, Logo: s.Logo}
}

// playing is the station started last and its title, while the player plays it. It never waits
// (musicCtl.Station and Now take only short locks).
func (r *radioCtl) playing() (config.RadioStation, string, bool) {
	st, ok := r.mc.Station()
	if !ok {
		return config.RadioStation{}, "", false
	}
	t, _ := r.mc.Now()
	title := t.Title
	if t.Artist != "" && t.Title != "" {
		title = t.Artist + " – " + t.Title
	}
	return toConfig(st), title, true
}

// favorite is the favorite with address u now (read from the store: not on the drawing goroutine).
func (r *radioCtl) favorite(u string) (config.RadioStation, bool) {
	u = strings.TrimSpace(u)
	for _, f := range r.st.Get().Radio.Favorites {
		if strings.TrimSpace(f.URL) == u {
			return f, true
		}
	}
	return config.RadioStation{}, false
}

// play plays st from the view: as a favorite if it is one now (P8-PF3), otherwise as a station of
// its own. A station still starting is no error (no toast for a slow station), and neither is one
// left for another station, or stopped, before it started (music.ErrReplaced: tapping through the
// stations); one that failed to start is.
func (r *radioCtl) play(ctx context.Context, st config.RadioStation) error {
	st.URL = strings.TrimSpace(st.URL)
	s := radio.Station{Name: st.Name, URL: st.URL, Logo: strings.TrimSpace(st.Logo), HLS: hlsAddress(st.URL)}
	if f, ok := r.favorite(st.URL); ok {
		f.URL = st.URL
		s = radio.FromConfig(f)
	}
	_, err := r.mc.PlayStation(ctx, s)
	if errors.Is(err, music.ErrStarting) || errors.Is(err, music.ErrReplaced) {
		return nil
	}
	return err
}

// hlsAddress says whether a stream address is an HLS playlist (by its ending, as radio decides it).
func hlsAddress(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && strings.EqualFold(path.Ext(u.Path), ".m3u8")
}

// record remembers a station that started (musicCtl.onStart): it is the last one, and one of the
// stations heard last unless it is a favorite now (P8-R6).
func (r *radioCtl) record(st radio.Station) {
	_, fav := r.favorite(st.URL)
	r.recent.Add(st, fav)
	r.loadRecent()
	r.signal()
}

// loadRecent copies the stations heard last into memory.
func (r *radioCtl) loadRecent() {
	list := r.recent.List()
	last, ok := r.recent.Last()
	r.mu.Lock()
	r.list, r.last, r.hasLast = list, last, ok
	r.mu.Unlock()
}

func (r *radioCtl) setFavs(favs []config.RadioStation) {
	r.mu.Lock()
	r.favs = favs
	r.mu.Unlock()
}

func (r *radioCtl) signal() { signal(r.changed) }

// cleanStation is a station as the Show saves it: name on one line, trimmed and at most 100 runes,
// addresses trimmed.
func cleanStation(s config.RadioStation) config.RadioStation {
	name := strings.Join(strings.Fields(s.Name), " ")
	if rs := []rune(name); len(rs) > radioNameMax {
		name = strings.TrimSpace(string(rs[:radioNameMax]))
	}
	return config.RadioStation{Name: name, URL: strings.TrimSpace(s.URL), Logo: strings.TrimSpace(s.Logo)}
}

// holds says whether favorite slot still holds address was ("" for no favorite there).
func holds(favs []config.RadioStation, slot int, was string) bool {
	if slot < 0 {
		return false
	}
	if slot >= len(favs) {
		return was == ""
	}
	return strings.TrimSpace(favs[slot].URL) == strings.TrimSpace(was) && was != ""
}

// save puts s at slot (past the end: appended) if the slot still holds was (P8-R4), unless its
// address is another favorite's already (P8-R2). The checks run on the configuration each try sees.
func (r *radioCtl) save(slot int, was string, s config.RadioStation) error {
	s = cleanStation(s)
	err := writeConfig(r.st, "radio favorite", func(c *config.Config) error {
		favs := c.Radio.Favorites
		if !holds(favs, slot, was) {
			return display.ErrRadioChanged
		}
		for i, f := range favs {
			if i != slot && strings.TrimSpace(f.URL) == s.URL {
				return display.ErrRadioDuplicate
			}
		}
		if slot >= len(favs) {
			c.Radio.Favorites = append(favs, s)
		} else {
			c.Radio.Favorites[slot] = s
		}
		return nil
	}, r.beforeSave)
	r.saved()
	return err
}

// remove takes slot out if it still holds was (P8-R4).
func (r *radioCtl) remove(slot int, was string) error {
	err := writeConfig(r.st, "radio favorite removed", func(c *config.Config) error {
		favs := c.Radio.Favorites
		if slot >= len(favs) || !holds(favs, slot, was) {
			return display.ErrRadioChanged
		}
		c.Radio.Favorites = append(favs[:slot:slot], favs[slot+1:]...)
		return nil
	}, r.beforeSave)
	r.saved()
	return err
}

// saved takes the favorites as the store has them now (also after a refusal: they changed).
func (r *radioCtl) saved() {
	r.setFavs(r.st.Get().Radio.Favorites)
	r.signal()
}

// logo is the logo at address u if memory has it. It never waits: one not in memory is looked up in
// the background (the cache's file, or a fetch it starts) and Changed signals when it is there; one
// not found is asked for again after the next fetch finished (Ready).
func (r *radioCtl) logo(u string) (image.Image, bool) {
	if u == "" || r.getLogo == nil {
		return nil, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if img, ok := r.logoMem[u]; ok {
		return img, true
	}
	if r.logoBusy[u] {
		return nil, false
	}
	r.logoBusy[u] = true
	get := r.getLogo
	safego.Go("radio logo", func() {
		img, ok := get(u)
		if !ok || img == nil {
			return // stays busy until the next Ready
		}
		r.mu.Lock()
		if len(r.logoMem) >= radioLogosKept {
			r.logoMem = map[string]image.Image{}
		}
		r.logoMem[u] = img
		delete(r.logoBusy, u)
		r.mu.Unlock()
		r.signal()
	})
	return nil, false
}

// Run keeps the view's copies in step: favorites changed (by the page too), a station started, a
// logo fetched. Each signals Changed.
func (r *radioCtl) Run(ctx context.Context) error {
	var ready <-chan struct{}
	if r.logos != nil {
		ready = r.logos.Ready()
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case c := <-r.subs:
			r.setFavs(c.Radio.Favorites)
		case <-r.recent.Changed():
			r.loadRecent()
		case <-ready:
			r.mu.Lock()
			r.logoBusy = map[string]bool{}
			r.mu.Unlock()
		}
		r.signal()
	}
}
