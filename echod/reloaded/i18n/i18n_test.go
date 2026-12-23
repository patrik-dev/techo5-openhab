package i18n

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestLanguages(t *testing.T) {
	t.Cleanup(func() { Use("de", "") })
	if T("Speichern") != "Speichern" || Decimal() != "," || len(Texts()) != 0 {
		t.Error("German")
	}
	Use("en", "")
	if T("Speichern") != "Save" || T("gibt es nicht") != "gibt es nicht" || Decimal() != "." || F("Platz %d", 3) != "Place 3" {
		t.Error("English")
	}
	Use("fr", t.TempDir()) // nothing translated yet: English
	if T("Speichern") != "Save" || Decimal() != "," {
		t.Error("French without a translation")
	}
	Use("xx", "")
	if Current().Code != German {
		t.Error("unknown language")
	}
}

// fakeModel answers as the model does: each text in capitals, one of them damaged.
func fakeModel(calls *int) Generate {
	return func(_ context.Context, system, text string) (string, error) {
		*calls++
		if !strings.Contains(system, "French") {
			return "", errors.New("no language")
		}
		if strings.HasPrefix(text, "[") {
			var in []map[string]string
			_ = json.Unmarshal([]byte(text), &in)
			out := map[string]string{}
			for _, e := range in {
				out[e["id"]] = "FR " + e["en"]
				if e["de"] == "Platz %d" {
					out[e["id"]] = "place"
				}
			}
			b, _ := json.Marshal(out)
			return "```json\n" + string(b) + "\n```", nil
		}
		return strings.ReplaceAll(text, "Hallo", "Bonjour"), nil
	}
}

func TestTranslator(t *testing.T) {
	t.Cleanup(func() { Use("de", "") })
	dir := t.TempDir()
	pages := map[string]string{"bedienung": "# Hallo\n\nHallo [Welt](musik.md#x)\n\n## Zwei\n\n" + strings.Repeat("Hallo du. ", 600) + "\n\n## Drei\n\nEnde\n"}
	Use("fr", dir)
	calls := 0
	tr := NewTranslator(dir, pages, fakeModel(&calls), nil)
	tr.pause = 0
	tr.Run(context.Background())
	if j := tr.State(); j.Running || j.Error != "" || j.Done != j.Total || j.Total == 0 {
		t.Fatalf("%+v", j)
	}
	check := func() {
		t.Helper()
		if T("Speichern") != "FR Save" || F("Platz %d", 2) != "Place 2" || T("02.01.") != "02/01" {
			t.Errorf("%q %q %q", T("Speichern"), F("Platz %d", 2), T("02.01."))
		}
		h, ok := Help("bedienung")
		if !ok || !strings.HasPrefix(h, "# Bonjour") || !strings.Contains(h, "](musik.md#x)") || strings.Contains(h, "Hallo") || !strings.Contains(h, "## Drei") {
			t.Errorf("help %t %.80q", ok, h)
		}
	}
	check()
	// After a restart it is all there, and nothing is asked again but what came back damaged.
	first := calls
	Use("fr", dir)
	check()
	for range 5 {
		NewTranslator(dir, pages, fakeModel(&calls), nil).Run(context.Background())
	}
	if calls != first+maxTries-1 {
		t.Errorf("asked %d times more", calls-first)
	}
}

func TestTranslatorErrors(t *testing.T) {
	t.Cleanup(func() { Use("de", "") })
	dir := t.TempDir()
	Use("fr", dir)
	tr := NewTranslator(dir, nil, nil, nil)
	tr.Run(context.Background())
	if tr.State().Error != msgNoKey {
		t.Errorf("%+v", tr.State())
	}
	quota := errors.New("quota")
	tr = NewTranslator(dir, nil, func(context.Context, string, string) (string, error) { return "", quota }, func(err error) bool { return errors.Is(err, quota) })
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	tr.Run(ctx)
	if tr.State().Error != msgQuota || tr.State().Running {
		t.Errorf("%+v", tr.State())
	}
	if (*Translator)(nil).State() != (Job{}) {
		t.Error("nil")
	}
}
