// Command webdemo serves the configuration page on the PC with made-up data: no device, no openHAB.
// It is for looking at the page and for screenshots; it never runs on the device.
//
//	go run ./cmd/reloaded/webdemo            # page on http://127.0.0.1:8187/, codes on :8188/code
//
// GET http://127.0.0.1:8188/code issues a login code. A saved change that needs a restart builds the
// server again from the saved file (as the daemon's restart would).
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/api"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/mass"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/nearest"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/settings"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/share"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/update"
)

// demoConfig is the made-up configuration: no real addresses, keys, places or items.
const demoConfig = `{
 "gemini": {"api_key": "demo-gemini-key"},
 "openhab": {"url": "http://openhab.invalid:8080", "token": "demo-openhab-token"},
 "api": {"token": "demo-api-token-0123456789-0123456789-abcdef"},
 "announce": {"phrases": ["Es klingelt an der Haustür.", "Die Waschmaschine ist fertig."]},
 "radio": {"favorites": [{"name": "Demo Radio", "url": "https://radio.invalid/demo.mp3"}, {"name": "Jazz Demo", "url": "https://radio.invalid/jazz.mp3"}]},
 "airplay": {"enabled": true, "name": "Echo Show", "mode": "airplay2"},
 "music_assistant": {"url": "http://musicassistant.local:8095", "token": "demo-ma-token", "player": ""},
 "cameras": {"haustuer": {"host": "kamera.invalid", "user": "demo", "password": "demo-camera-password", "trigger_item": "Demo_Klingel"}},
 "panel": {"columns": 4, "rows": 3,
  "tiles": [
   {"item": "Demo_Licht", "label": "", "icon": "", "kind": ""},
   {"item": "Demo_Leselicht", "label": "Lesen", "icon": "lightbulb", "kind": ""},
   {"item": "Demo_Dimmer", "label": "", "icon": "", "kind": "dimmer"},
   {"item": "Demo_Rollladen", "label": "", "icon": "", "kind": "rollershutter"},
   {"item": "Demo_Heizung", "label": "", "icon": "", "kind": "setpoint"},
   {"item": "Demo_Steckdose", "label": "", "icon": "", "kind": ""},
   {"item": "Demo_Szene", "label": "Szene", "icon": "", "kind": "scene"},
   {"item": "Demo_Temperatur", "label": "", "icon": "", "kind": "number"}
  ],
  "power": [{"item": "Demo_Solar", "label": "Solar", "icon": ""}, {"item": "Demo_Verbrauch", "label": "Verbrauch", "icon": ""}]},
 "web": {"enabled": true}
}`

// demoReport is a made-up report.
const demoReport = `techo-reloaded 2026-01-02 15:04 +01:00

reloaded:      v0.12.0
device:        cronos (Show)
running:       26h4m0s
memory:        MemTotal: 953344 kB, MemAvailable: 402120 kB

--- log ---
time=2026-01-02T15:03:59 level=INFO msg="api: request" method=GET path=/web/config status=200 ms=2
`

var demoItems = []openhab.Item{
	{Name: "Demo_Meldung", Label: "Meldung Demo", Type: "String"},
	{Name: "Demo_Licht", Label: "Licht Demo", Type: "Switch"},
	{Name: "Demo_Leselicht", Label: "Leselicht Demo", Type: "Switch"},
	{Name: "Demo_Dimmer", Label: "Dimmer Demo", Type: "Dimmer"},
	{Name: "Demo_Rollladen", Label: "Rollladen Demo", Type: "Rollershutter"},
	{Name: "Demo_Heizung", Label: "Heizung Demo Soll", Type: "Number:Temperature"},
	{Name: "Demo_Steckdose", Label: "Steckdose Demo", Type: "Switch"},
	{Name: "Demo_Szene", Label: "Szene Demo", Type: "Switch"},
	{Name: "Demo_Temperatur", Label: "Temperatur Demo", Type: "Number:Temperature"},
	{Name: "Demo_Solar", Label: "Solarleistung Demo", Type: "Number:Power"},
	{Name: "Demo_Verbrauch", Label: "Verbrauch Demo", Type: "Number:Power"},
	{Name: "Demo_Fenster", Label: "Fenster Demo", Type: "Contact"},
	{Name: "Demo_Klingel", Label: "Klingel Demo", Type: "Switch"},
	{Name: "Demo_Bewegung", Label: "Bewegung Demo", Type: "Switch"},
}

// demoHits are three made-up stations whose names contain q (at least 2 characters, as the page asks);
// their addresses are under .invalid, so nothing is ever fetched.
func demoHits(_ context.Context, q string) ([]api.RadioHit, error) {
	q = strings.TrimSpace(q)
	if len([]rune(q)) < 2 {
		return nil, nil
	}
	out := make([]api.RadioHit, 0, 3)
	for i, s := range []struct {
		name, country, tags, codec string
		kbit                       int
	}{
		{q + " Demo", "Germany", "pop, rock", "MP3", 128},
		{"Radio " + q + " Jazz", "Austria", "jazz", "AAC", 96},
		{q + " Klassik", "Switzerland", "classical", "MP3", 192},
	} {
		out = append(out, api.RadioHit{Name: s.name, URL: fmt.Sprintf("https://radio.invalid/demo%d.mp3", i+1),
			Logo: fmt.Sprintf("https://radio.invalid/demo%d.png", i+1), Country: s.country, Tags: s.tags,
			Codec: s.codec, Bitrate: s.kbit})
	}
	return out, nil
}

// demoLogo is a coloured 160x160 PNG, made at start, that stands for every station logo.
func demoLogo() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 160, 160))
	for y := range 160 {
		for x := range 160 {
			img.Set(x, y, color.RGBA{R: uint8(40 + x/2), G: uint8(90 + y/3), B: 200, A: 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		log.Fatal(err)
	}
	return b.Bytes()
}

// demoGroups is a made-up Music Assistant whose groups can be changed; nothing leaves the PC.
type demoGroups struct {
	mu     sync.Mutex
	n      int
	groups []mass.Group
}

var demoMA = &demoGroups{groups: []mass.Group{{ID: "g0", Name: "Überall", Members: []string{"show", "dot"}}}}

func (d *demoGroups) Groups(context.Context) ([]mass.Speaker, []mass.Group, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return []mass.Speaker{
		{ID: "dot", Name: "Echo Dot", Available: true, Fits: []string{"show", "dot5"}},
		{ID: "dot5", Name: "Echo Dot 5", Available: true, Fits: []string{"show", "dot"}},
		{ID: "show", Name: "Echo Show", Available: true, Fits: []string{"dot", "dot5"}},
		{ID: "cast", Name: "Fernseher", Available: true, Fits: []string{"cast2"}},
		{ID: "cast2", Name: "Küchenradio", Available: true, Fits: []string{"cast"}},
	}, slices.Clone(d.groups), nil
}

func (d *demoGroups) CreateGroup(_ context.Context, name string, members []string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.n++
	d.groups = append(d.groups, mass.Group{ID: fmt.Sprintf("g%d", d.n), Name: name, Members: members})
	return nil
}

func (d *demoGroups) ChangeGroup(_ context.Context, id, name string, members []string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range d.groups {
		if d.groups[i].ID == id {
			d.groups[i].Name, d.groups[i].Members = name, members
			return nil
		}
	}
	return mass.ErrGroup
}

func (d *demoGroups) RemoveGroup(_ context.Context, id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.groups = slices.DeleteFunc(d.groups, func(g mass.Group) bool { return g.ID == id })
	return nil
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8187", "address of the page")
	side := flag.String("side", "127.0.0.1:8188", "address of the login codes")
	dir := flag.String("dir", "", "folder for the demo's files (default: a new temporary one)")
	peer := flag.String("peer", "", "address of another webdemo, to try the shared settings")
	flag.Parse()
	var peers []string
	if *peer != "" {
		peers = []string{*peer}
	}
	if *dir == "" {
		d, err := os.MkdirTemp("", "webdemo-")
		if err != nil {
			log.Fatal(err)
		}
		*dir = d
	}
	path := filepath.Join(*dir, "config.json")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		if err := os.WriteFile(path, []byte(demoConfig), 0o600); err != nil {
			log.Fatal(err)
		}
	}
	codes := api.NewLoginCodes(time.Now)
	logo := demoLogo()
	sessions := api.OpenSessions(filepath.Join(*dir, "web-sessions.json"), time.Now)

	var cur atomic.Pointer[http.Handler]
	var build func()
	build = func() {
		c, err := config.Load(path)
		if err != nil {
			log.Fatal(err)
		}
		i18n.Use(c.Language, filepath.Join(*dir, "lang"))
		store := settings.New(path, c, config.Save)
		shared := share.New(filepath.Join(*dir, "share.json"), store, func() string { return c.AirPlay.Name }, func() []string { return peers })
		// The real newest release is downloaded and checked, but no program for a device starts here.
		checker := update.New("v0.12.0")
		updater := (&update.Installer{Checker: checker, Dir: *dir, Asset: board.Asset, Compat: board.CompatAsset,
			TECHO5: func() (string, error) { return board.TestedTECHO5[0], nil }, Restart: store.RequestRestart,
			Peers: shared, Supervised: true}).Init()
		shared.SetUpdater("v0.12.0", updater)
		h := api.NewServer(api.Options{
			API:      c.API,
			Status:   func() api.Status { return api.Status{} },
			Settings: store,
			Items: func(context.Context) ([]openhab.Item, error) {
				return demoItems, nil
			},
			Models:   func() []string { return []string{"alexa", "hey_jarvis", "vendor_alexa"} },
			Codes:    codes,
			Sessions: sessions,
			Restart:  store.RequestRestart,
			Fallback: func() string { return "" },
			// Made-up answers: the saved demo token is accepted, any other is refused; no network.
			MATest: func(_ context.Context, _, token, _ string) api.MATestResult {
				if token != "demo-ma-token" {
					return api.MARefused()
				}
				return api.MAConnected("2.0-demo", true)
			},
			MAGroups:   demoMA,
			WakeEngine: func() string { return map[bool]string{true: "running"}[c.Wake.Model == "vendor_alexa"] },
			AirPlay: func() *api.AirPlay {
				return &api.AirPlay{Enabled: c.AirPlay.Enabled, Running: c.AirPlay.Enabled, Mode: c.AirPlay.Mode}
			},
			NearestFound: func() []nearest.Peer {
				return []nearest.Peer{{Name: "Echo Dot Küche", Address: "192.0.2.20"}, {Name: "Echo Show", Address: "192.0.2.21"}}
			},
			// Made-up stations and one made-up logo; no network.
			RadioSearch: demoHits,
			RadioLogo:   func(context.Context, string) ([]byte, bool) { return logo, true },
			Share:       shared,
			Update:      checker,
			Updater:     updater,
			Diagnose:    func() string { return demoReport },
		})
		cur.Store(&h)
		ctx, stop := context.WithCancel(context.Background())
		changes := store.Subscribe()
		safego.Go("webdemo share", func() { _ = shared.Run(ctx, changes) })
		safego.Go("webdemo restart", func() {
			<-store.RestartRequested()
			slog.Info("webdemo: restarting")
			stop()
			time.Sleep(1500 * time.Millisecond)
			build()
		})
	}
	build()

	sideMux := http.NewServeMux()
	sideMux.HandleFunc("/code", func(w http.ResponseWriter, _ *http.Request) {
		code, _ := codes.Issue()
		fmt.Fprintln(w, code)
	})
	safego.Go("webdemo side", func() { log.Fatal(http.ListenAndServe(*side, sideMux)) })

	fmt.Printf("page: http://%s/  codes: http://%s/code  files: %s\n", *addr, *side, *dir)
	log.Fatal(http.ListenAndServe(*addr, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		(*cur.Load()).ServeHTTP(w, r)
	})))
}
