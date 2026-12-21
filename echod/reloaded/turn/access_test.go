package turn

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
)

func TestVoiceAccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/items":
			w.Write([]byte(`[{"name":"Lamp","metadata":{"voiceSystem":{"value":"x","config":{"permission":"READ_ONLY"}}}},
				{"name":"Hidden","metadata":{"voiceSystem":{"value":"x","config":{"permission":"NO_ACCESS"}}}}]`))
		case "/rest/services/org.openhab.voice/config":
			w.Write([]byte(`{}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	items := []openhab.Item{
		{Name: "Lamp", Label: "Lampe", Type: "Switch"},
		{Name: "Hidden", Label: "Versteckt", Type: "Switch"},
		{Name: "Plug", Label: "Steckdose", Type: "Switch"},
	}
	allowed, writable, err := VoiceAccess(context.Background(), openhab.New(srv.URL, "t"), items, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := allowed["Hidden"]; ok {
		t.Error("NO_ACCESS item allowed")
	}
	if _, ok := allowed["Lamp"]; !ok || writable["Lamp"] {
		t.Errorf("READ_ONLY item: allowed=%v writable=%v", ok, writable["Lamp"])
	}
	if !writable["Plug"] {
		t.Error("implicit READ_WRITE item not writable")
	}
}
