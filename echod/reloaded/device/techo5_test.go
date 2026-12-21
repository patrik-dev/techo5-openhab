//go:build linux

package device

import (
	"encoding/json"
	"testing"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/api"
)

func TestStatusCarriesTECHO5(t *testing.T) {
	f := withTECHO5(func() api.Status { return api.Status{Version: "x"} }, api.TECHO5{Version: "v1.6.84", Supported: true})
	b, _ := json.Marshal(f())
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if got := string(m["techo5"]); got != `{"version":"v1.6.84","supported":true}` {
		t.Errorf("techo5 = %s", got)
	}
}
