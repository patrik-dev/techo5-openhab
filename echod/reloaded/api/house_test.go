package api

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/share"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/update"
)

func TestHouseRoutes(t *testing.T) {
	var sh *share.Sync
	e := newWebEnvWith(t, webConfig(true), func(o *Options) {
		sh = share.New(filepath.Join(t.TempDir(), "share.json"), o.Settings, func() string { return "Show" }, func() []string { return nil })
		o.Share = sh
		o.Update = update.New("dev")
		o.Updater = (&update.Installer{Checker: o.Update, Dir: t.TempDir()}).Init()
		o.Diagnose = func() string { return "report" }
	})
	l := e.login()
	for _, r := range []struct {
		method, path, body string
		code               int
		want               string
	}{
		{"GET", "/web/share", "", 200, `"on":false`},
		{"POST", "/web/share/join", `{"code":"abc"}`, 400, "20 Zeichen"},
		{"POST", "/web/share/join", `{"code":"ABCDE-ABCDE-ABCDE-ABCDE"}`, 502, "kein anderes Gerät"},
		{"POST", "/web/share/code", "", 200, `"minutes":10`},
		{"GET", "/web/share", "", 200, `"on":true`},
		{"POST", "/web/share/leave", "", 200, `"on":false`},
		{"GET", "/web/update", "", 200, `"current":"dev"`},
		{"GET", "/web/update/house", "", 200, `"peers":[]`},
		{"POST", "/web/update/start", `{}`, 400, "Ungültige"},
		{"POST", "/web/update/start", `{"version":"v1.0.0"}`, 409, "nicht mit dem Installer"},
		{"POST", "/web/update/all", "", 409, "nicht mit dem Installer"},
		{"GET", "/web/diagnose", "", 200, `"text":"report"`},
		{"GET", "/web/translation", "", 200, `"running":false`},
	} {
		if w := e.req(r.method, r.path, r.body, "Origin", webOrigin); w.Code != 401 {
			t.Errorf("%s without a login: %d", r.path, w.Code)
		}
		w := e.authed(l, r.method, r.path, r.body)
		if w.Code != r.code || !strings.Contains(w.Body.String(), r.want) {
			t.Errorf("%s %s: %d %s", r.method, r.path, w.Code, w.Body)
		}
	}
	// The devices' own door needs no login, but the code or the key.
	if w := e.req("POST", share.Path, `{"kind":"sync","id":"x"}`); w.Code != 403 {
		t.Errorf("share: %d", w.Code)
	}
}
