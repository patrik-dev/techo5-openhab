package turn

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/gemini"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/live"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/live/livetest"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
)

func getState(item string) gemini.Call { return fc("get_state", map[string]any{"item": item}) }

func errText(res map[string]any) string {
	e, _ := res["error"].(string)
	return e
}

// promptLine returns the prompt line of item, "" if it is not listed.
func promptLine(r *Runner, item string) string {
	for _, l := range strings.Split(r.system(r.now()), "\n") {
		if strings.HasPrefix(l, item+" | ") {
			return l
		}
	}
	return ""
}

func TestItemLevelPermissions(t *testing.T) {
	h := house()
	h.perms = map[string]string{"Licht_Wohnzimmer": "READ_ONLY", "Dimmer_Flur": "NO_ACCESS", "Garage_Tor": "READ_WRITE"}
	r := toolRunner(t, h, nil)

	if l := promptLine(r, "Licht_Wohnzimmer"); !strings.HasSuffix(l, "| nur lesen") {
		t.Errorf("read-only line %q", l)
	}
	if l := promptLine(r, "Garage_Tor"); !strings.HasSuffix(l, "| schalten") {
		t.Errorf("read-write line %q", l)
	}
	if l := promptLine(r, "Dimmer_Flur"); l != "" {
		t.Errorf("NO_ACCESS item listed: %q", l)
	}

	var st turnState
	// NO_ACCESS: neither read nor switched.
	if res := r.exec(context.Background(), getState("Dimmer_Flur"), &st); !strings.Contains(errText(res), "nicht freigegeben") {
		t.Errorf("get_state NO_ACCESS: %v", res)
	}
	if res := r.exec(context.Background(), send("Dimmer_Flur", "50"), &st); !strings.Contains(errText(res), "nicht freigegeben") {
		t.Errorf("send NO_ACCESS: %v", res)
	}
	// READ_ONLY: read, never switched.
	if res := r.exec(context.Background(), getState("Licht_Wohnzimmer"), &st); res["ok"] != true || res["state"] != "OFF" {
		t.Errorf("get_state READ_ONLY: %v", res)
	}
	res := r.exec(context.Background(), send("Licht_Wohnzimmer", "ON"), &st)
	if e := errText(res); !strings.Contains(e, "nur zum Lesen freigegeben") || !strings.Contains(e, "Es wurde nichts geschaltet.") {
		t.Errorf("send READ_ONLY: %v", res)
	}
	// READ_WRITE: as before.
	if res := r.exec(context.Background(), send("Garage_Tor", "UP"), &st); res["ok"] != true {
		t.Errorf("send READ_WRITE: %v", res)
	}
	if got := h.sent(); !reflect.DeepEqual(got, []string{"Garage_Tor=UP"}) {
		t.Errorf("sends %v", got)
	}
	if st.acted != true {
		t.Error("acted not set by the allowed send")
	}
}

// Two group levels: Licht -> gDemoRaum -> gHaus.
func nestedHouse() *fakeHouse {
	return &fakeHouse{items: []openhab.Item{
		{Name: "gHaus", Label: "Haus", Type: "Group"},
		{Name: "gDemoRaum", Label: "Wohnzimmer", Type: "Group", Groups: []string{"gHaus"}},
		{Name: "gLicht", Label: "Lichter", Type: "Group"},
		{Name: "Licht_Wohnzimmer", Label: "Licht Wohnzimmer", Type: "Switch", State: "OFF", Groups: []string{"gDemoRaum", "gLicht"}},
		{Name: "Garage_Tor", Label: "Garagentor", Type: "Rollershutter", State: "0"},
	}}
}

func TestPermissionInheritedThroughTwoGroupLevels(t *testing.T) {
	h := nestedHouse()
	h.perms = map[string]string{"gHaus": "READ_ONLY"}
	r := toolRunner(t, h, nil)
	if l := promptLine(r, "Licht_Wohnzimmer"); !strings.HasSuffix(l, "| nur lesen") {
		t.Errorf("line %q, want read-only from the grandparent", l)
	}
	if l := promptLine(r, "Garage_Tor"); !strings.HasSuffix(l, "| schalten") {
		t.Errorf("line %q, want the implicit READ_WRITE", l)
	}

	h = nestedHouse()
	h.perms = map[string]string{"gHaus": "NO_ACCESS"}
	r = toolRunner(t, h, nil)
	if l := promptLine(r, "Licht_Wohnzimmer"); l != "" {
		t.Errorf("line %q, want NO_ACCESS from the grandparent", l)
	}

	// The closest layer wins over a more restrictive one further away.
	h = nestedHouse()
	h.perms = map[string]string{"gDemoRaum": "READ_WRITE", "gHaus": "NO_ACCESS"}
	r = toolRunner(t, h, nil)
	if l := promptLine(r, "Licht_Wohnzimmer"); !strings.HasSuffix(l, "| schalten") {
		t.Errorf("line %q, want READ_WRITE from the closest parent", l)
	}

	// The item's own value wins over its groups.
	h = nestedHouse()
	h.perms = map[string]string{"gDemoRaum": "NO_ACCESS", "Licht_Wohnzimmer": "READ_WRITE"}
	r = toolRunner(t, h, nil)
	if l := promptLine(r, "Licht_Wohnzimmer"); !strings.HasSuffix(l, "| schalten") {
		t.Errorf("line %q, want the item's own READ_WRITE", l)
	}
}

func TestMostRestrictiveOfTwoParents(t *testing.T) {
	h := nestedHouse()
	h.perms = map[string]string{"gDemoRaum": "READ_WRITE", "gLicht": "READ_ONLY"}
	r := toolRunner(t, h, nil)
	if l := promptLine(r, "Licht_Wohnzimmer"); !strings.HasSuffix(l, "| nur lesen") {
		t.Errorf("line %q, want the more restrictive READ_ONLY", l)
	}
	var st turnState
	if res := r.exec(context.Background(), send("Licht_Wohnzimmer", "ON"), &st); res["ok"] == true || len(h.sent()) != 0 {
		t.Errorf("switched: %v %v", res, h.sent())
	}
}

func TestResolvePermissionsSurvivesGroupCycle(t *testing.T) {
	items := []openhab.Item{
		{Name: "gA", Type: "Group", Groups: []string{"gB"}},
		{Name: "gB", Type: "Group", Groups: []string{"gA"}},
		{Name: "X", Label: "X", Type: "Switch", Groups: []string{"gA"}},
	}
	got, bad := resolvePermissions(items, map[string]string{"gB": "READ_ONLY", "gA": "bogus"}, openhab.ReadWrite)
	if got["X"] != openhab.NoAccess {
		t.Errorf("X = %v, want NO_ACCESS from the invalid value on its parent", got["X"])
	}
	if !reflect.DeepEqual(bad, []string{"gA"}) {
		t.Errorf("bad %v", bad)
	}
	got, _ = resolvePermissions(items, map[string]string{"gB": "READ_ONLY"}, openhab.ReadWrite)
	if got["X"] != openhab.ReadOnly {
		t.Errorf("X = %v, want READ_ONLY from the grandparent", got["X"])
	}
}

func TestImplicitReadOnlyMakesEverythingReadOnly(t *testing.T) {
	h := house()
	h.implicit = "READ_ONLY"
	r := toolRunner(t, h, nil)
	for _, n := range []string{"Licht_Wohnzimmer", "Dimmer_Flur", "Garage_Tor"} {
		if l := promptLine(r, n); !strings.HasSuffix(l, "| nur lesen") {
			t.Errorf("line %q", l)
		}
		var st turnState
		if res := r.exec(context.Background(), send(n, "ON"), &st); res["ok"] == true {
			t.Errorf("%s switched", n)
		}
	}
	if len(h.sent()) != 0 {
		t.Errorf("sends %v", h.sent())
	}
}

func TestImplicitNoAccessListsOnlyExplicitItems(t *testing.T) {
	h := house()
	h.implicit = "NO_ACCESS"
	h.perms = map[string]string{"gDemoRaum": "READ_WRITE"}
	r := toolRunner(t, h, nil)
	if r.ItemCount() != 1 || promptLine(r, "Licht_Wohnzimmer") == "" {
		t.Errorf("%d items; Licht line %q", r.ItemCount(), promptLine(r, "Licht_Wohnzimmer"))
	}
}

func TestImplicitUnreadableDefaultsToReadWrite(t *testing.T) {
	h := house()
	h.implicitErr = fmt.Errorf("x: %w", openhab.ErrNoItem)
	r := toolRunner(t, h, nil)
	if l := promptLine(r, "Licht_Wohnzimmer"); !strings.HasSuffix(l, "| schalten") {
		t.Errorf("line %q", l)
	}
	// Unreachable is no answer about the setting: fail closed.
	h = house()
	h.implicitErr = fmt.Errorf("x: %w", openhab.ErrUnreachable)
	r = toolRunner(t, h, nil)
	var st turnState
	if res := r.exec(context.Background(), send("Licht_Wohnzimmer", "ON"), &st); res["ok"] == true {
		t.Error("switched although the default permission could not be read")
	}
}

func TestVoiceItemsIntersectPermissions(t *testing.T) {
	h := house()
	h.perms = map[string]string{"Dimmer_Flur": "NO_ACCESS", "Garage_Tor": "READ_ONLY"}
	r := toolRunner(t, h, []string{"Licht_Wohnzimmer", "Dimmer_Flur", "Garage_Tor", "Unlabelled_Thing", "gDemoRaum"})
	if r.ItemCount() != 2 {
		t.Errorf("%d items, want Licht_Wohnzimmer and Garage_Tor", r.ItemCount())
	}
	for n, want := range map[string]string{"Licht_Wohnzimmer": "| schalten", "Garage_Tor": "| nur lesen", "Dimmer_Flur": "", "Unlabelled_Thing": "", "gDemoRaum": ""} {
		l := promptLine(r, n)
		if (want == "" && l != "") || !strings.HasSuffix(l, want) {
			t.Errorf("%s: line %q", n, l)
		}
	}
	var st turnState
	if res := r.exec(context.Background(), getState("Dimmer_Flur"), &st); res["ok"] == true {
		t.Error("NO_ACCESS voice item read")
	}
	// An item outside voice_items stays out even with READ_WRITE.
	h = house()
	r = toolRunner(t, h, []string{"Licht_Wohnzimmer"})
	if res := r.exec(context.Background(), send("Garage_Tor", "UP"), &st); res["ok"] == true {
		t.Error("item outside voice_items switched")
	}
}

func TestReadOnlyRefusesSendOverTTS(t *testing.T) {
	h := house()
	h.perms = map[string]string{"Licht_Wohnzimmer": "READ_ONLY"}
	b := &fakeBrain{steps: []step{
		{reply: calls(heard("Licht an"), send("Licht_Wohnzimmer", "ON"))},
		{reply: text("Das darf ich nicht schalten.")},
	}}
	e := newEnv(t, b, h, nil)
	e.r.Handle(context.Background(), wav, Meta{})
	if len(h.sent()) != 0 {
		t.Fatalf("sends %v", h.sent())
	}
	reqs := b.requests()
	if !strings.Contains(reqs[0].System, "Licht_Wohnzimmer | Licht Wohnzimmer | Switch | Wohnzimmer | nur lesen") {
		t.Errorf("prompt:\n%s", reqs[0].System)
	}
	rs := results(t, reqs, 1)
	if len(rs) != 2 || !strings.Contains(respText(rs[1]), "nur zum Lesen freigegeben") {
		t.Errorf("results %v", rs)
	}
}

func TestReadOnlyRefusesSendOverLive(t *testing.T) {
	var results map[string]string
	b := &fakeBrain{}
	srv := livetest.New(t, func(c *livetest.Conn) {
		if !c.Ready() || !c.AwaitQuestion() {
			return
		}
		c.ToolCall("c1", "send_command", map[string]any{"item": "Licht_Wohnzimmer", "command": "ON"})
		c.TurnComplete()
		results, _ = c.ToolResponse(2 * time.Second)
		answer(c, "Das darf ich nicht schalten.")
	})
	h := house()
	h.perms = map[string]string{"Licht_Wohnzimmer": "READ_ONLY"}
	e := newEnv(t, b, h, nil)
	cl := live.New("test-key", "gemini-3.8-live", "Kore")
	cl.SetEndpoint(srv.URL)
	e.r.SetLive(cl)
	e.r.timeout = 2 * time.Second
	e.r.Handle(context.Background(), question, Meta{})
	if len(h.sent()) != 0 {
		t.Fatalf("sends %v", h.sent())
	}
	if !strings.Contains(results["c1"], "nur zum Lesen freigegeben") {
		t.Errorf("tool response %v", results)
	}
}

func TestPermissionsUnreadableMeansNothingWritable(t *testing.T) {
	h := house()
	h.perms = map[string]string{"Dimmer_Flur": "NO_ACCESS"}
	e := newEnv(t, &fakeBrain{}, h, nil)
	e.r.Warm(context.Background())
	if l := promptLine(e.r, "Licht_Wohnzimmer"); !strings.HasSuffix(l, "| schalten") {
		t.Fatalf("line %q", l)
	}

	h.setPerms(nil, fmt.Errorf("x: %w", openhab.ErrUnreachable))
	e.r.Warm(context.Background())
	if l := promptLine(e.r, "Licht_Wohnzimmer"); !strings.HasSuffix(l, "| nur lesen") {
		t.Errorf("line %q, want read-only while permissions are unreadable", l)
	}
	if l := promptLine(e.r, "Dimmer_Flur"); l != "" {
		t.Errorf("NO_ACCESS item listed while permissions are unreadable: %q", l)
	}
	if !strings.Contains(e.r.system(e.r.now()), "Sprachfreigaben") {
		t.Error("prompt does not say the permissions are unreadable")
	}
	var st turnState
	res := e.r.exec(context.Background(), send("Licht_Wohnzimmer", "ON"), &st)
	if e := errText(res); !strings.Contains(e, "Sprachfreigaben") || !strings.Contains(e, "nichts geschaltet") {
		t.Errorf("res %v", res)
	}
	if len(h.sent()) != 0 {
		t.Fatalf("sends %v", h.sent())
	}

	h.setPerms(map[string]string{}, nil)
	e.r.Warm(context.Background())
	if res := e.r.exec(context.Background(), send("Licht_Wohnzimmer", "ON"), &st); res["ok"] != true {
		t.Errorf("not writable again after the permissions are back: %v", res)
	}
}

func TestPermissionsNeverReadListNothing(t *testing.T) {
	h := house()
	h.permsErr = errors.New("boom")
	r := toolRunner(t, h, nil)
	if r.ItemCount() != 0 {
		t.Errorf("%d items without ever reading the permissions", r.ItemCount())
	}
	var st turnState
	if res := r.exec(context.Background(), getState("Licht_Wohnzimmer"), &st); res["ok"] == true {
		t.Error("read an item without ever reading the permissions")
	}
}

// A turn retries unreadable permissions, but at most once a minute.
func TestTurnRetriesUnreadablePermissions(t *testing.T) {
	h := house()
	h.permsErr = errors.New("boom")
	clk := &clock{t: time.Date(2026, 12, 19, 14, 3, 0, 0, time.Local)}
	b := &fakeBrain{steps: []step{{reply: text("A.")}}, repeatLast: true}
	e := newEnv(t, b, h, nil)
	e.r.now = clk.now
	e.r.Warm(context.Background())
	e.r.Handle(context.Background(), wav, Meta{})
	if h.permCalls != 1 {
		t.Errorf("%d permission reads, want 1 within the minute", h.permCalls)
	}
	h.setPerms(nil, nil)
	clk.add(61 * time.Second)
	e.r.Handle(context.Background(), wav, Meta{})
	if h.permCalls != 2 {
		t.Errorf("%d permission reads, want 2 after a minute", h.permCalls)
	}
	if l := promptLine(e.r, "Licht_Wohnzimmer"); !strings.HasSuffix(l, "| schalten") {
		t.Errorf("line %q", l)
	}
}

// voiceSystem metadata without a valid permission (as VoicePermissions passes
// it on: the invalid text, maybe "") hides the item; a valid value counts.
func TestMetadataWithoutValidPermissionIsNoAccess(t *testing.T) {
	h := house()
	h.perms = map[string]string{"Licht_Wohnzimmer": "", "Dimmer_Flur": "maybe", "Garage_Tor": "READ_ONLY"}
	r := toolRunner(t, h, nil)
	for _, n := range []string{"Licht_Wohnzimmer", "Dimmer_Flur"} {
		if l := promptLine(r, n); l != "" {
			t.Errorf("%s listed: %q", n, l)
		}
		var st turnState
		if res := r.exec(context.Background(), getState(n), &st); res["ok"] == true {
			t.Errorf("%s read", n)
		}
	}
	if l := promptLine(r, "Garage_Tor"); !strings.HasSuffix(l, "| nur lesen") {
		t.Errorf("Garage_Tor line %q", l)
	}
}

// A refused token (401/403) for an implicitItemPermission never read gives
// READ_ONLY: openHAB may be set stricter than its default.
func TestImplicitRefusedNeverReadIsReadOnly(t *testing.T) {
	h := house()
	h.implicitErr = fmt.Errorf("x: %w", openhab.ErrUnauthorized)
	r := toolRunner(t, h, nil)
	if l := promptLine(r, "Licht_Wohnzimmer"); !strings.HasSuffix(l, "| nur lesen") {
		t.Errorf("line %q, want READ_ONLY", l)
	}
	var st turnState
	if res := r.exec(context.Background(), send("Licht_Wohnzimmer", "ON"), &st); res["ok"] == true || len(h.sent()) != 0 {
		t.Errorf("switched: %v %v", res, h.sent())
	}
}

// A refused or garbled answer for implicitItemPermission keeps the value
// read before.
func TestImplicitKeepsLastValueWhenRefused(t *testing.T) {
	h := house()
	h.implicit = "READ_ONLY"
	e := newEnv(t, &fakeBrain{}, h, nil)
	e.r.Warm(context.Background())
	h.mu.Lock()
	h.implicit, h.implicitErr = "", fmt.Errorf("x: %w", openhab.ErrUnauthorized)
	h.mu.Unlock()
	e.r.Warm(context.Background())
	if l := promptLine(e.r, "Licht_Wohnzimmer"); !strings.HasSuffix(l, "| nur lesen") {
		t.Errorf("line %q, want the READ_ONLY read before", l)
	}
	var st turnState
	if res := e.r.exec(context.Background(), send("Licht_Wohnzimmer", "ON"), &st); res["ok"] == true || len(h.sent()) != 0 {
		t.Errorf("switched: %v %v", res, h.sent())
	}
	// A real answer replaces it.
	h.mu.Lock()
	h.implicit, h.implicitErr = "READ_WRITE", nil
	h.mu.Unlock()
	e.r.Warm(context.Background())
	if l := promptLine(e.r, "Licht_Wohnzimmer"); !strings.HasSuffix(l, "| schalten") {
		t.Errorf("line %q", l)
	}
}
