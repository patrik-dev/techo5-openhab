package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

func writeConfig(t *testing.T, url, token string) string {
	t.Helper()
	b, err := config.DefaultJSON()
	if err != nil {
		t.Fatal(err)
	}
	s := strings.Replace(string(b), `"url": "",`, `"url": "`+url+`",`, 1)
	s = strings.Replace(s, `"token": "",`, `"token": "`+token+`",`, 1)
	p := filepath.Join(t.TempDir(), "config.json.new")
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// -check-config (tools/install.py): the wizard's file is checked by the reloaded that will read it,
// before it is swapped in; a file reloaded would refuse at start is refused here, exit 2.
func TestCheckConfigFlag(t *testing.T) {
	const secret = "s3cr3t-token-value"
	var out bytes.Buffer
	if code := checkConfig(writeConfig(t, "http://openhab.local:8080", secret), &out); code != 0 || out.Len() != 0 {
		t.Errorf("valid: exit %d, printed %q", code, out.String())
	}
	// Go's url.Parse takes a port of 99999 (digits only are checked), so the start does too; the
	// installer's own check refuses it earlier.
	for _, bad := range []string{"http://openhab:808O", "http://open hab:8080", "ftp://openhab.local"} {
		out.Reset()
		code := checkConfig(writeConfig(t, bad, secret), &out)
		if code != 2 || !strings.Contains(out.String(), "openhab.url") {
			t.Errorf("%q: exit %d, printed %q; want 2 naming openhab.url", bad, code, out.String())
		}
		if strings.Contains(out.String(), secret) {
			t.Errorf("%q: the token was printed", bad)
		}
	}
	out.Reset()
	if code := checkConfig(filepath.Join(t.TempDir(), "none.json"), &out); code != 2 {
		t.Errorf("missing file: exit %d, want 2", code)
	}
	out.Reset()
	p := filepath.Join(t.TempDir(), "broken.json")
	os.WriteFile(p, []byte(`{"openhab": {"token": "`+secret+`"`), 0o600)
	if code := checkConfig(p, &out); code != 2 || strings.Contains(out.String(), secret) {
		t.Errorf("broken JSON: exit %d, printed %q", code, out.String())
	}
}
