package camera

import (
	"context"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/panel"
)

// opens records the cameras a Triggers opened.
type opens struct {
	mu    sync.Mutex
	names []string
	got   chan string
}

func newOpens() *opens { return &opens{got: make(chan string, 16)} }

func (o *opens) open(name string) error {
	o.mu.Lock()
	o.names = append(o.names, name)
	o.mu.Unlock()
	o.got <- name
	return nil
}

// wait returns the next opened camera, or "" after a short while.
func (o *opens) wait(d time.Duration) string {
	select {
	case n := <-o.got:
		return n
	case <-time.After(d):
		return ""
	}
}

func trigCams() map[string]config.Camera {
	return map[string]config.Camera{
		"haustuer": {Host: "a", TriggerItem: "Demo_Klingel"},
		"garten":   {Host: "b", TriggerItem: "Demo_Bewegung"},
		"garage":   {Host: "c"}, // no trigger
	}
}

func TestTriggerOffToOnOpens(t *testing.T) {
	o := newOpens()
	tr := NewTriggers(trigCams(), o.open)
	tr.Changed(openhab.StateEvent{Item: "Demo_Klingel", State: "ON", Old: "OFF"})
	if got := o.wait(2 * time.Second); got != "haustuer" {
		t.Fatalf("opened %q, want haustuer", got)
	}
	if got := o.wait(100 * time.Millisecond); got != "" {
		t.Errorf("opened %q as well", got)
	}
}

func TestTriggerNullOrUndefToOnOpens(t *testing.T) {
	for _, old := range []string{"NULL", "UNDEF", ""} {
		o := newOpens()
		tr := NewTriggers(trigCams(), o.open)
		tr.Changed(openhab.StateEvent{Item: "Demo_Klingel", State: "ON", Old: old})
		if got := o.wait(2 * time.Second); got != "haustuer" {
			t.Errorf("old %q: opened %q, want haustuer", old, got)
		}
	}
}

func TestTriggerNotOnOrStillOnIgnored(t *testing.T) {
	o := newOpens()
	tr := NewTriggers(trigCams(), o.open)
	for _, e := range []openhab.StateEvent{
		{Item: "Demo_Klingel", State: "ON", Old: "ON"},    // stays on
		{Item: "Demo_Klingel", State: "OFF", Old: "ON"},   // switches off
		{Item: "Demo_Klingel", State: "NULL", Old: "OFF"}, // becomes unknown
		{Item: "Demo_Klingel", State: "on", Old: "OFF"},   // not openHAB's ON
		{Item: "Demo_Lampe", State: "ON", Old: "OFF"},     // another item
		{Item: "", State: "ON", Old: "OFF"},               // no item
		{Item: "demo_klingel", State: "ON", Old: "OFF"},   // names are case sensitive
	} {
		tr.Changed(e)
	}
	if got := o.wait(200 * time.Millisecond); got != "" {
		t.Errorf("opened %q", got)
	}
}

func TestTriggerCamerasIndependent(t *testing.T) {
	o := newOpens()
	tr := NewTriggers(trigCams(), o.open)
	tr.Changed(openhab.StateEvent{Item: "Demo_Bewegung", State: "ON", Old: "OFF"})
	if got := o.wait(2 * time.Second); got != "garten" {
		t.Fatalf("opened %q, want garten", got)
	}
	tr.Changed(openhab.StateEvent{Item: "Demo_Klingel", State: "ON", Old: "OFF"})
	if got := o.wait(2 * time.Second); got != "haustuer" {
		t.Fatalf("opened %q, want haustuer", got)
	}
	// Switching on again after it went off opens again (the viewer extends a camera still shown).
	tr.Changed(openhab.StateEvent{Item: "Demo_Klingel", State: "OFF", Old: "ON"})
	tr.Changed(openhab.StateEvent{Item: "Demo_Klingel", State: "ON", Old: "OFF"})
	if got := o.wait(2 * time.Second); got != "haustuer" {
		t.Fatalf("second ON: opened %q, want haustuer", got)
	}
}

func TestTriggerSharedItemOpensEachInOrder(t *testing.T) {
	o := newOpens()
	cams := map[string]config.Camera{
		"b": {Host: "b", TriggerItem: "Demo_Klingel"},
		"a": {Host: "a", TriggerItem: "Demo_Klingel"},
	}
	tr := NewTriggers(cams, o.open)
	tr.Changed(openhab.StateEvent{Item: "Demo_Klingel", State: "ON", Old: "OFF"})
	if a, b := o.wait(2*time.Second), o.wait(2*time.Second); a != "a" || b != "b" {
		t.Errorf("opened %q, %q, want a, b", a, b)
	}
}

func TestTriggerItemsAndLen(t *testing.T) {
	tr := NewTriggers(trigCams(), func(string) error { return nil })
	items := tr.Items()
	sort.Strings(items)
	if len(items) != 2 || items[0] != "Demo_Bewegung" || items[1] != "Demo_Klingel" || tr.Len() != 2 {
		t.Errorf("Items = %v, Len = %d", items, tr.Len())
	}
	if NewTriggers(map[string]config.Camera{"x": {Host: "x"}}, nil).Len() != 0 {
		t.Error("a camera without trigger counted")
	}
	var nilT *Triggers
	nilT.Changed(openhab.StateEvent{Item: "Demo_Klingel", State: "ON", Old: "OFF"}) // no panic
}

func TestTriggerOpenErrorNotFatal(t *testing.T) {
	calls := make(chan string, 4)
	tr := NewTriggers(trigCams(), func(n string) error { calls <- n; return ErrNoScreen })
	tr.Changed(openhab.StateEvent{Item: "Demo_Klingel", State: "ON", Old: "OFF"})
	tr.Changed(openhab.StateEvent{Item: "Demo_Klingel", State: "ON", Old: "OFF"})
	for i := 0; i < 2; i++ {
		select {
		case <-calls:
		case <-time.After(2 * time.Second):
			t.Fatal("open not called again after an error")
		}
	}
}

func TestTriggerChangedDoesNotBlock(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	tr := NewTriggers(trigCams(), func(string) error { <-release; return nil })
	done := make(chan struct{})
	go func() {
		tr.Changed(openhab.StateEvent{Item: "Demo_Klingel", State: "ON", Old: "OFF"})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Changed waited for the open (it is called on the event reader)")
	}
}

func TestCheckTrigger(t *testing.T) {
	items := []openhab.Item{
		{Name: "Demo_Klingel", Type: "Switch"},
		{Name: "Demo_Dimmer", Type: "Dimmer"},
		{Name: "Demo_Gruppe", Type: "Group", GroupType: "Switch"},
	}
	if err := CheckTrigger("Demo_Klingel", items); err != nil {
		t.Errorf("switch: %v", err)
	}
	if err := CheckTrigger("Demo_Fehlt", items); !errors.Is(err, ErrTriggerMissing) {
		t.Errorf("missing: %v", err)
	}
	for _, n := range []string{"Demo_Dimmer", "Demo_Gruppe"} {
		if err := CheckTrigger(n, items); !errors.Is(err, ErrTriggerNotSwitch) {
			t.Errorf("%s: %v", n, err)
		}
	}
}

// eventScript is an openHAB event source for panel.Watch: each round reads items(round) and then
// streams events(round) and ends (round 1) or waits for the end of the test (round 2 and later).
type eventScript struct {
	mu     sync.Mutex
	rounds int
	items  func(round int) []openhab.Item
	events func(round int) []openhab.StateEvent
	synced chan int // round whose stream has delivered everything
}

func (s *eventScript) Items(context.Context) ([]openhab.Item, error) {
	s.mu.Lock()
	n := s.rounds
	s.mu.Unlock()
	return s.items(n), nil
}

func (s *eventScript) Events(ctx context.Context, opened func(), fn func(openhab.StateEvent)) error {
	s.mu.Lock()
	s.rounds++
	n := s.rounds
	s.mu.Unlock()
	opened()
	for _, e := range s.events(n) {
		fn(e)
	}
	s.synced <- n
	if n == 1 {
		time.Sleep(50 * time.Millisecond) // let the round apply the states before it ends
		return errors.New("connection lost")
	}
	<-ctx.Done()
	return ctx.Err()
}

// TestTriggerThroughPanelWatch wires the triggers into the panel's one event stream: the state at
// the start and after a reconnect (ON both times) opens nothing, a change event OFF→ON does, and
// the panel's store still gets every event.
func TestTriggerThroughPanelWatch(t *testing.T) {
	o := newOpens()
	tr := NewTriggers(trigCams(), o.open)
	src := &eventScript{synced: make(chan int, 4)}
	src.items = func(int) []openhab.Item {
		return []openhab.Item{{Name: "Demo_Klingel", Type: "Switch", State: "ON"}, {Name: "Demo_Lampe", Type: "Switch", State: "OFF"}}
	}
	src.events = func(round int) []openhab.StateEvent {
		if round == 1 {
			return []openhab.StateEvent{
				{Item: "Demo_Lampe", State: "ON", Old: "OFF"},    // not a trigger
				{Item: "Demo_Bewegung", State: "ON", Old: "OFF"}, // a trigger: garten
			}
		}
		return nil // the reconnect reads Demo_Klingel ON again: no change event, nothing opens
	}
	store := panel.NewStore([]string{"Demo_Lampe"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- panel.Watch(ctx, panel.Tap(src, tr.Changed), store) }()

	if got := o.wait(2 * time.Second); got != "garten" {
		t.Fatalf("opened %q, want garten", got)
	}
	for want := 1; want <= 2; want++ {
		select {
		case n := <-src.synced:
			if n != want {
				t.Fatalf("round %d, want %d", n, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("round %d never streamed", want)
		}
	}
	if got := o.wait(300 * time.Millisecond); got != "" {
		t.Errorf("opened %q at start or reconnect", got)
	}
	if v, _ := store.Get("Demo_Lampe"); v != "OFF" {
		// Round 2 read OFF again after round 1's event said ON: the store follows the stream and the reads.
		t.Errorf("store Demo_Lampe = %q, want OFF (read at the reconnect)", v)
	}
	cancel()
	<-done
}

func TestCheckTriggers(t *testing.T) {
	items := []openhab.Item{{Name: "Demo_Klingel", Type: "Switch"}, {Name: "Demo_Dimmer", Type: "Dimmer"}}
	cams := map[string]config.Camera{
		"a": {TriggerItem: "Demo_Klingel"},
		"b": {TriggerItem: "Demo_Dimmer"},
		"c": {TriggerItem: "Demo_Fehlt"},
		"d": {},
	}
	got := CheckTriggers(cams, items)
	if len(got) != 2 || !errors.Is(got["b"], ErrTriggerNotSwitch) || !errors.Is(got["c"], ErrTriggerMissing) {
		t.Errorf("CheckTriggers = %v", got)
	}
}
