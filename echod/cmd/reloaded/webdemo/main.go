// Command webdemo serves the configuration page on the PC with made-up data: no device, no openHAB.
// It is for looking at the page and for screenshots; it never runs on the device.
//
//	go run ./cmd/reloaded/webdemo            # page on http://127.0.0.1:8187/, codes on :8188/code
//
// GET http://127.0.0.1:8188/code issues a login code. A saved change that needs a restart builds the
// server again from the saved file (as the daemon's restart would).
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/api"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/settings"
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

var demoItems = []openhab.Item{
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

func main() {
	addr := flag.String("addr", "127.0.0.1:8187", "address of the page")
	side := flag.String("side", "127.0.0.1:8188", "address of the login codes")
	dir := flag.String("dir", "", "folder for the demo's files (default: a new temporary one)")
	flag.Parse()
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
	sessions := api.OpenSessions(filepath.Join(*dir, "web-sessions.json"), time.Now)

	var cur atomic.Pointer[http.Handler]
	var build func()
	build = func() {
		c, err := config.Load(path)
		if err != nil {
			log.Fatal(err)
		}
		store := settings.New(path, c, config.Save)
		h := api.NewServer(api.Options{
			API:      c.API,
			Status:   func() api.Status { return api.Status{} },
			Settings: store,
			Items: func(context.Context) ([]openhab.Item, error) {
				return demoItems, nil
			},
			Models:   func() []string { return []string{"alexa", "hey_jarvis"} },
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
			AirPlay: func() *api.AirPlay {
				return &api.AirPlay{Enabled: c.AirPlay.Enabled, Running: c.AirPlay.Enabled, Mode: c.AirPlay.Mode}
			},
		})
		cur.Store(&h)
		safego.Go("webdemo restart", func() {
			<-store.RestartRequested()
			slog.Info("webdemo: restarting")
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
