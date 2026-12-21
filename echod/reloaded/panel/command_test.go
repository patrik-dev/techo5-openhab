package panel

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
)

func TestTapCommand(t *testing.T) {
	sw := Tile{Item: "S", Kind: KindSwitch}
	dim := Tile{Item: "D", Kind: KindDimmer}
	cases := []struct {
		t       Tile
		raw     string
		want    string
		wantOK  bool
		comment string
	}{
		{sw, "ON", "OFF", true, "switch on"},
		{sw, " on ", "OFF", true, "switch on, odd case and spaces"},
		{sw, "OFF", "ON", true, "switch off"},
		{sw, "NULL", "ON", true, "switch without value"},
		{sw, "", "ON", true, "switch never read"},
		{dim, "60", "", false, "dimmer at 60 (opens its sheet)"},
		{dim, "0", "", false, "dimmer at 0 (opens its sheet)"},
		{dim, "OFF", "", false, "dimmer reporting OFF (opens its sheet)"},
		{Tile{Kind: KindScene}, "ON", "ON", true, "scene"},
		{Tile{Kind: KindScene}, "", "ON", true, "scene never read"},
		{Tile{Kind: KindRollershutter}, "0", "", false, "rollershutter (zones)"},
		{Tile{Kind: KindNumber}, "21", "", false, "number"},
		{Tile{Kind: KindSetpoint}, "21", "", false, "setpoint"},
		{Tile{Kind: KindContact}, "OPEN", "", false, "contact"},
		{Tile{Kind: KindString}, "x", "", false, "string"},
	}
	for _, c := range cases {
		got, ok := TapCommand(c.t, c.raw)
		if got != c.want || ok != c.wantOK {
			t.Errorf("%s: TapCommand(%q) = %q, %v; want %q, %v", c.comment, c.raw, got, ok, c.want, c.wantOK)
		}
	}
}

// fakeSwitcher records what is asked of it.
type fakeSwitcher struct {
	mu      sync.Mutex
	allow   bool
	unknown bool            // items or permissions unreadable
	badCmd  map[string]bool // commands that do not fit the item's type
	sendErr error
	sends   []string
	asked   int
	onSend  func(name, cmd string) // called inside Send, before it returns
}

func (f *fakeSwitcher) CanSwitch(ctx context.Context, name string) (ok, known bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked++
	if f.unknown {
		return false, false
	}
	return f.allow, true
}

// CanSend normalises the command as the voice gate does (trimmed, upper case).
func (f *fakeSwitcher) CanSend(ctx context.Context, name, cmd string) (norm string, ok, known bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.unknown {
		return "", false, false
	}
	norm = strings.ToUpper(strings.TrimSpace(cmd))
	if !f.allow || f.badCmd[cmd] || norm == "" {
		return "", false, true
	}
	return norm, true, true
}

func (f *fakeSwitcher) Send(ctx context.Context, name, cmd string) error {
	f.mu.Lock()
	err, hook := f.sendErr, f.onSend
	if err == nil {
		f.sends = append(f.sends, name+"="+cmd)
	}
	f.mu.Unlock()
	if err == nil && hook != nil {
		hook(name, cmd)
	}
	return err
}

func (f *fakeSwitcher) sent() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.sends...)
}

// fakeNow is a clock the test moves by hand.
type fakeNow struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeNow) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeNow) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newCmdEnv(allow bool) (*Commander, *fakeSwitcher, *Store, *fakeNow) {
	clk := &fakeNow{t: time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)}
	sw := &fakeSwitcher{allow: allow}
	s := NewStore([]string{"Licht", "Lampe", "Szene"})
	s.Set("Licht", "OFF")
	return NewCommander(sw, s, clk.Now), sw, s, clk
}

var licht = Tile{Item: "Licht", Label: "Licht", Kind: KindSwitch}

func TestDoRefusesNotWritable(t *testing.T) {
	c, sw, s, clk := newCmdEnv(false)
	res := c.Do(context.Background(), licht, "ON")
	if res.Sent || res.Toast != "Nicht freigegeben" {
		t.Fatalf("result %+v, want not sent with %q", res, "Nicht freigegeben")
	}
	if got := sw.sent(); len(got) != 0 {
		t.Fatalf("sent %v to a tile that is not allowed", got)
	}
	if s.Pending("Licht", clk.Now()) {
		t.Error("refused command left the tile pending")
	}
	if allowed, known := c.Allowed("Licht", clk.Now()); allowed || !known {
		t.Errorf("Allowed = %v, %v; want false, known", allowed, known)
	}
	if toast, ok := c.TakeToast(); !ok || toast != ToastNotAllowed {
		t.Errorf("TakeToast = %q, %v", toast, ok)
	}
	// The answer is kept 10 minutes, then forgotten.
	clk.add(10*time.Minute - time.Second)
	if _, known := c.Allowed("Licht", clk.Now()); !known {
		t.Error("answer forgotten before 10 minutes")
	}
	clk.add(time.Second)
	if _, known := c.Allowed("Licht", clk.Now()); known {
		t.Error("answer still kept after 10 minutes")
	}
}

func TestDoDebounce(t *testing.T) {
	c, sw, _, clk := newCmdEnv(true)
	ctx := context.Background()
	if res := c.Do(ctx, licht, "ON"); !res.Sent {
		t.Fatalf("first Do: %+v", res)
	}
	clk.add(300 * time.Millisecond)
	if res := c.Do(ctx, licht, "ON"); res.Sent || res.Toast != "" {
		t.Fatalf("second Do within 300 ms: %+v, want nothing", res)
	}
	if got := sw.sent(); len(got) != 1 || got[0] != "Licht=ON" {
		t.Fatalf("sent %v, want exactly Licht=ON", got)
	}
	// Another tile is not held back.
	if res := c.Do(ctx, Tile{Item: "Lampe", Kind: KindSwitch}, "ON"); !res.Sent {
		t.Fatalf("other tile: %+v", res)
	}
	// From 700 ms on the same command goes again.
	clk.add(400 * time.Millisecond)
	if res := c.Do(ctx, licht, "ON"); !res.Sent {
		t.Fatalf("Do after 700 ms: %+v", res)
	}
	// Another command to the same tile is not held back, and STOP never is.
	roll := Tile{Item: "Lampe", Kind: KindRollershutter}
	clk.add(time.Second)
	for i, cmd := range []string{"DOWN", "STOP", "STOP", "UP"} {
		if res := c.Do(ctx, roll, cmd); !res.Sent {
			t.Fatalf("shutter command %d %s within 700 ms: %+v", i, cmd, res)
		}
	}
	if res := c.Do(ctx, roll, "DOWN"); res.Sent {
		t.Fatal("repeated DOWN within 700 ms sent")
	}
}

func TestDoOpenHABDown(t *testing.T) {
	c, sw, s, clk := newCmdEnv(true)
	sw.sendErr = fmt.Errorf("openhab: %w", openhab.ErrUnreachable)
	res := c.Do(context.Background(), licht, "ON")
	if res.Sent || res.Toast != "openHAB nicht erreichbar" {
		t.Fatalf("result %+v", res)
	}
	if s.Pending("Licht", clk.Now()) {
		t.Error("failed command left the tile pending")
	}
}

func TestPendingTimesOutWithToast(t *testing.T) {
	c, _, s, clk := newCmdEnv(true)
	if res := c.Do(context.Background(), licht, "ON"); !res.Sent || res.Toast != "" {
		t.Fatalf("Do: %+v", res)
	}
	if !s.Pending("Licht", clk.Now()) {
		t.Fatal("not pending after a sent command")
	}
	_, _ = c.TakeToast()
	<-s.Changed()
	clk.add(2900 * time.Millisecond)
	c.expire()
	if _, ok := c.TakeToast(); ok {
		t.Fatal("toast before 3 s")
	}
	clk.add(100 * time.Millisecond)
	c.expire()
	if toast, ok := c.TakeToast(); !ok || toast != "Keine Rückmeldung von openHAB" {
		t.Fatalf("toast %q, %v after 3 s", toast, ok)
	}
	if s.Pending("Licht", clk.Now()) {
		t.Error("still pending after 3 s")
	}
	select {
	case <-c.Changed():
	default:
		t.Error("no redraw signal when the pending mark ran out")
	}
	if c.nextDue().IsZero() == false {
		t.Error("something still due after the mark ran out")
	}
}

func TestPendingClearedByEvent(t *testing.T) {
	c, _, s, clk := newCmdEnv(true)
	c.Do(context.Background(), licht, "ON")
	_, _ = c.TakeToast()
	clk.add(400 * time.Millisecond)
	s.Set("Licht", "ON") // openHAB's answer
	if s.Pending("Licht", clk.Now()) {
		t.Fatal("event did not clear the pending mark")
	}
	clk.add(3 * time.Second)
	c.expire()
	if toast, ok := c.TakeToast(); ok {
		t.Fatalf("toast %q although openHAB answered", toast)
	}
}

// openHAB's event may come before Send returns: then the tile is not marked at all.
func TestEventBeforeSendReturns(t *testing.T) {
	c, sw, s, clk := newCmdEnv(true)
	sw.onSend = func(name, cmd string) { s.Set(name, cmd) }
	if res := c.Do(context.Background(), licht, "ON"); !res.Sent {
		t.Fatalf("Do: %+v", res)
	}
	if s.Pending("Licht", clk.Now()) {
		t.Fatal("pending although the answer came already")
	}
	clk.add(3 * time.Second)
	c.expire()
	if toast, ok := c.TakeToast(); ok {
		t.Fatalf("toast %q although openHAB answered", toast)
	}
}

func TestSceneTriggered(t *testing.T) {
	c, sw, s, clk := newCmdEnv(true)
	scene := Tile{Item: "Szene", Label: "Abend", Kind: KindScene}
	res := c.Do(context.Background(), scene, "ON")
	if !res.Sent {
		t.Fatalf("Do: %+v", res)
	}
	if got := sw.sent(); len(got) != 1 || got[0] != "Szene=ON" {
		t.Fatalf("sent %v", got)
	}
	if s.Pending("Szene", clk.Now()) {
		t.Error("a scene is marked pending")
	}
	if !c.Triggered("Szene", clk.Now()) {
		t.Fatal("scene not shown as triggered")
	}
	if due := c.nextDue(); !due.Equal(clk.Now().Add(2 * time.Second)) {
		t.Errorf("next due %v, want in 2 s", due)
	}
	clk.add(2 * time.Second)
	if c.Triggered("Szene", clk.Now()) {
		t.Error("still triggered after 2 s")
	}
	c.expire()
	if _, ok := c.TakeToast(); ok {
		t.Error("toast after a scene")
	}
}

// Run wakes at the pending deadline by itself.
func TestCommanderRunExpires(t *testing.T) {
	c, _, _, clk := newCmdEnv(true)
	fire := make(chan time.Time)
	c.after = func(time.Duration) <-chan time.Time { return fire }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); _ = c.Run(ctx) }()
	c.Do(ctx, licht, "ON")
	_, _ = c.TakeToast()
	clk.add(3 * time.Second)
	deadline := time.After(2 * time.Second)
	for {
		select {
		case fire <- clk.Now():
		case <-deadline:
			t.Fatal("Run never showed the toast")
		case <-time.After(10 * time.Millisecond):
		}
		if toast, ok := c.TakeToast(); ok {
			if toast != ToastNoAnswer {
				t.Fatalf("toast %q", toast)
			}
			cancel()
			<-done
			return
		}
	}
}

func TestSendErrorToasts(t *testing.T) {
	for err, want := range map[error]string{
		fmt.Errorf("x: %w", openhab.ErrUnreachable):  "openHAB nicht erreichbar",
		fmt.Errorf("x: %w", openhab.ErrUnauthorized): "openHAB verweigert den Zugriff",
		fmt.Errorf("x: %w", openhab.ErrNoItem):       "Item fehlt in openHAB",
		errors.New("400 Bad Request"):                "Schalten fehlgeschlagen",
	} {
		c, sw, _, _ := newCmdEnv(true)
		sw.sendErr = err
		if res := c.Do(context.Background(), licht, "ON"); res.Sent || res.Toast != want {
			t.Errorf("%v: %+v, want toast %q", err, res, want)
		}
	}
}

// A command voice would refuse for the item's type is not sent (P4-R12).
func TestDoRefusesUnfitCommand(t *testing.T) {
	c, sw, s, clk := newCmdEnv(true)
	sw.badCmd = map[string]bool{"ON": true}
	text := Tile{Item: "Licht", Kind: KindSwitch} // a kind override on, say, a String item
	if res := c.Do(context.Background(), text, "ON"); res.Sent || res.Toast != "Nicht freigegeben" {
		t.Fatalf("result %+v", res)
	}
	if got := sw.sent(); len(got) != 0 {
		t.Fatalf("sent %v", got)
	}
	if s.Pending("Licht", clk.Now()) {
		t.Error("pending after a refused command")
	}
}

// Unreadable permissions: "openHAB nicht erreichbar", and nothing kept for the lock.
func TestDoUnknownNotCached(t *testing.T) {
	c, sw, _, clk := newCmdEnv(true)
	sw.unknown = true
	if res := c.Do(context.Background(), licht, "ON"); res.Sent || res.Toast != "openHAB nicht erreichbar" {
		t.Fatalf("result %+v", res)
	}
	if len(sw.sent()) != 0 {
		t.Fatal("sent while permissions unreadable")
	}
	if _, known := c.Allowed("Licht", clk.Now()); known {
		t.Error("unknown answer cached")
	}
}

// STOP, UP on an open and DOWN on a closed shutter (and a command equal to the state) are not
// waited for: no "…", no false "Keine Rückmeldung".
func TestNoPendingWithoutChange(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		state, cmd string
		pending    bool
	}{
		{"40", "STOP", false},
		{"0", "UP", false},
		{"100", "DOWN", false},
		{"100", "UP", true},
		{"0", "DOWN", true},
		{"40", "40", false},
	} {
		cm, _, s, clk := newCmdEnv(true)
		s.Set("Lampe", c.state)
		if res := cm.Do(ctx, Tile{Item: "Lampe", Kind: KindRollershutter}, c.cmd); !res.Sent {
			t.Fatalf("%s at %s: %+v", c.cmd, c.state, res)
		}
		if got := s.Pending("Lampe", clk.Now()); got != c.pending {
			t.Errorf("%s at %s: pending %v, want %v", c.cmd, c.state, got, c.pending)
		}
		clk.add(3 * time.Second)
		cm.expire()
		if toast, ok := cm.TakeToast(); ok != c.pending { // a mark without an answer says so
			t.Errorf("%s at %s: toast %q, %v", c.cmd, c.state, toast, ok)
		}
	}
	// A switch already ON told ON again (a sheet button) is not waited for either.
	cm, _, s, clk := newCmdEnv(true)
	s.Set("Licht", "ON")
	cm.Do(ctx, licht, "ON")
	if s.Pending("Licht", clk.Now()) {
		t.Error("ON to a switch that is ON: pending")
	}
}

func TestOldToastDropped(t *testing.T) {
	c, _, _, clk := newCmdEnv(false)
	c.Do(context.Background(), licht, "ON")
	clk.add(5*time.Second + time.Millisecond)
	if toast, ok := c.TakeToast(); ok {
		t.Fatalf("toast %q older than 5 s shown", toast)
	}
	clk.add(time.Second)
	c.Do(context.Background(), licht, "ON")
	clk.add(5 * time.Second)
	if _, ok := c.TakeToast(); !ok {
		t.Fatal("toast of 5 s dropped")
	}
}

// What is sent, and what is judged to change the state, is the command as the voice gate writes it.
func TestDoSendsNormalizedCommand(t *testing.T) {
	c, sw, s, clk := newCmdEnv(true)
	if res := c.Do(context.Background(), licht, " on "); !res.Sent {
		t.Fatalf("result %+v", res)
	}
	if got := sw.sent(); len(got) != 1 || got[0] != "Licht=ON" {
		t.Fatalf("sent %v, want Licht=ON", got)
	}
	if !s.Pending("Licht", clk.Now()) {
		t.Error("OFF switch told ON is not waited for")
	}
	// Told ON again as " on " while it is ON: nothing to wait for.
	c2, _, s2, clk2 := newCmdEnv(true)
	s2.Set("Licht", "ON")
	c2.Do(context.Background(), licht, " on ")
	if s2.Pending("Licht", clk2.Now()) {
		t.Error("ON switch told ON: pending")
	}
}

// Every numeric kind compares numbers, not texts: "50" is "50.0", "21.5" is "21.5 °C", a dimmer
// above 0 is already ON.
func TestNoPendingNumericKinds(t *testing.T) {
	ctx := context.Background()
	dim := Tile{Item: "Lampe", Kind: KindDimmer}
	num := Tile{Item: "Lampe", Kind: KindNumber}
	sp := Tile{Item: "Lampe", Kind: KindSetpoint}
	for _, c := range []struct {
		t          Tile
		state, cmd string
		pending    bool
	}{
		{dim, "50", "50", false},
		{dim, "50.0", "50", false},
		{dim, "50", "60", true},
		{dim, "60", "ON", false},
		{dim, "0.5", "ON", false},
		{dim, "0", "ON", true},
		{dim, "OFF", "ON", true},
		{dim, "0", "OFF", false},
		{dim, "OFF", "OFF", false},
		{dim, "60", "OFF", true},
		{dim, "OFF", "0", false},
		{dim, "ON", "ON", false},
		{dim, "NULL", "50", true},
		{sp, "21.5 °C", "21.5", false},
		{sp, "21.5", "21.50", false},
		{sp, "21.5 °C", "22.0", true},
		{num, "21 °C", "21.0", false},
		{num, "UNDEF", "21.0", true},
		{Tile{Item: "Lampe", Kind: KindRollershutter}, "40.0", "40", false},
	} {
		cm, _, s, clk := newCmdEnv(true)
		s.Set("Lampe", c.state)
		if res := cm.Do(ctx, c.t, c.cmd); !res.Sent {
			t.Fatalf("%s at %s: %+v", c.cmd, c.state, res)
		}
		if got := s.Pending("Lampe", clk.Now()); got != c.pending {
			t.Errorf("%s %s at %q: pending %v, want %v", c.t.Kind, c.cmd, c.state, got, c.pending)
		}
	}
}
