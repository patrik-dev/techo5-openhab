package device

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

func TestDiagnosisHidesTheHousehold(t *testing.T) {
	var c config.Config
	c.Gemini.APIKey = "gemini-schluessel"
	c.OpenHAB.URL, c.OpenHAB.Token = "http://hausserver:8080", "oh-token"
	c.TimeTree.Email, c.TimeTree.Password = "wer@example.org", "tt-passwort"
	c.MusicAssistant.URL, c.MusicAssistant.Token = "http://musik.local:8095", "ma-token"
	c.Cameras = map[string]config.Camera{"haustuer": {Host: "kamera1", User: "beobachter", Password: "cam-passwort"}}
	c.Panel.Tiles = []config.PanelTile{{Item: "Beispiel_Kammer"}}
	c.Notify.Item = "Haus_Meldung"
	log := strings.Join([]string{
		`time=2026-01-02 level=INFO msg="api: request" method=GET path=/web/config status=200`,
		`level=WARN msg=x err="Get \"http://hausserver:8080/rest?a=b\": dial tcp 192.0.2.7:8080: refused"`,
		`level=INFO msg="nearest: found" device="Echo Dot Beispiel_Text" address=192.0.2.8`,
		`msg=y a=192.0.2.7 mac=00:11:22:aa:bb:cc v6=fe80::1:2:3:4 key=gemini-schluessel tok=oh-token ma-token tt-passwort cam-passwort beobachter kamera1 haustuer`,
		`msg="timer: done" name="Tabletten Oma" item=Beispiel_Kammer x=Haus_Meldung mail=wer@example.org other@example.net`,
		`msg=z secret=abcdefghijklmnopqrstuvwxyz0123456789ABCD station="SWR3 \"Live\"" url=https://radio.example/stream?user=me`,
	}, "\n")
	got := diagnosis([]diagFact{{"reloaded", "v1.2.3"}, {"settings", diagSettings(c)}}, c, log, time.Now())
	for _, bad := range []string{"gemini-schluessel", "oh-token", "ma-token", "tt-passwort", "cam-passwort", "beobachter", "hausserver", "musik.local",
		"kamera1", "haustuer", "Beispiel_Text", "192.0.2", "00:11", "fe80", "Oma", "Kammer", "Haus_Meldung", "example", "abcdefghij", "SWR3", "Live"} {
		if strings.Contains(got, bad) {
			t.Errorf("the report has %q:\n%s", bad, got)
		}
	}
	for _, want := range []string{"v1.2.3", "path=/web/config status=200", "<ip-1>", "<ip-2>", "openhab=true", "cameras=1"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if strings.Count(got, "<ip-1>") != 2 {
		t.Error("the same address has two names")
	}
}

func TestTail(t *testing.T) {
	p := filepath.Join(t.TempDir(), "log")
	if got := tail(p, 3); got != "(no log)" {
		t.Error(got)
	}
	_ = os.WriteFile(p, []byte("1\n2\n3\n4\n5\n"), 0o600)
	if got := tail(p, 3); got != "3\n4\n5" {
		t.Errorf("%q", got)
	}
}
