package panel

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/openmeteo"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
)

func TestResolveKinds(t *testing.T) {
	items := []openhab.Item{
		{Name: "Sw", Type: "Switch", Label: "Schalter"},
		{Name: "Lamp", Type: "Switch", Tags: []string{"Lighting"}},
		{Name: "Lamp2", Type: "Switch", Tags: []string{"Light"}},
		{Name: "Dim", Type: "Dimmer"},
		{Name: "Roll", Type: "Rollershutter"},
		{Name: "Soll", Type: "Number:Temperature", Tags: []string{"Setpoint"}},
		{Name: "Num", Type: "Number"},
		{Name: "Temp", Type: "Number:Temperature"},
		{Name: "Door", Type: "Contact"},
		{Name: "Txt", Type: "String"},
		{Name: "Grp", Type: "Group"},
		{Name: "Scn", Type: "Switch"},
	}
	cfg := config.Panel{Tiles: []config.PanelTile{
		{Item: "Sw"}, {Item: "Lamp"}, {Item: "Lamp2"}, {Item: "Dim"}, {Item: "Roll"}, {Item: "Soll"}, {Item: "Num"},
		{Item: "Temp"}, {Item: "Door"}, {Item: "Txt"}, {Item: "Grp"},
		{Item: "Scn", Kind: "scene", Label: "Abend"},
		{Item: "Sw", Kind: "number", Icon: "flash"},
	}}
	got, missing := Resolve(cfg, items)
	if len(missing) != 0 {
		t.Fatalf("missing %v", missing)
	}
	want := []Tile{
		{"Sw", "Schalter", "power", KindSwitch, false},
		{"Lamp", "Lamp", "lightbulb", KindSwitch, false},
		{"Lamp2", "Lamp2", "lightbulb", KindSwitch, false},
		{"Dim", "Dim", "lightbulb", KindDimmer, false},
		{"Roll", "Roll", "window-shutter", KindRollershutter, false},
		{"Soll", "Soll", "thermostat", KindSetpoint, false},
		{"Num", "Num", "gauge", KindNumber, false},
		{"Temp", "Temp", "gauge", KindNumber, false},
		{"Door", "Door", "window-closed-variant", KindContact, false},
		{"Txt", "Txt", "text", KindString, false},
		{"Grp", "Grp", "text", KindString, true},
		{"Scn", "Abend", "palette", KindScene, false},
		{"Sw", "Schalter", "flash", KindNumber, false},
	}
	if !reflect.DeepEqual(got, want) {
		for i := range want {
			if i >= len(got) || got[i] != want[i] {
				t.Errorf("tile %d = %+v, want %+v", i, got[i], want[i])
			}
		}
	}
}

func TestResolveMissingItem(t *testing.T) {
	cfg := config.Panel{Tiles: []config.PanelTile{{Item: "A"}, {Item: "Weg"}, {Item: "B"}, {Item: "AuchWeg"}}}
	tiles, missing := Resolve(cfg, []openhab.Item{{Name: "A", Type: "Switch"}, {Name: "B", Type: "Dimmer"}})
	if len(tiles) != 2 || tiles[0].Item != "A" || tiles[1].Item != "B" {
		t.Errorf("tiles %+v", tiles)
	}
	if !reflect.DeepEqual(missing, []string{"Weg", "AuchWeg"}) {
		t.Errorf("missing %v", missing)
	}
}

func TestContactIconFollowsState(t *testing.T) {
	tl := Tile{Kind: KindContact, Icon: "window-closed-variant"}
	if tl.IconFor("OPEN") != "window-open-variant" || tl.IconFor("CLOSED") != "window-closed-variant" {
		t.Error("contact icon does not follow the state")
	}
	if (Tile{Kind: KindContact, Icon: "door"}).IconFor("OPEN") != "door" {
		t.Error("a chosen icon was replaced")
	}
}

func TestFormat(t *testing.T) {
	for _, c := range []struct {
		k    Kind
		raw  string
		want string
	}{
		{KindSwitch, "ON", "An"}, {KindSwitch, "OFF", "Aus"},
		{KindDimmer, "0", "Aus"}, {KindDimmer, "60", "60 %"}, {KindDimmer, "59.6078431373", "60 %"}, {KindDimmer, "ON", "An"},
		{KindRollershutter, "0", "Offen"}, {KindRollershutter, "100", "Geschlossen"}, {KindRollershutter, "40", "40 %"},
		{KindContact, "OPEN", "Offen"}, {KindContact, "CLOSED", "Zu"},
		{KindNumber, "21.5 °C", "21,5 °C"}, {KindNumber, "21.0 °C", "21 °C"}, {KindNumber, "21.456 °C", "21,5 °C"},
		{KindNumber, "42", "42"}, {KindSetpoint, "-3.25 °C", "−3,3 °C"}, {KindNumber, "-0.04 °C", "0 °C"},
		{KindSwitch, "NULL", "–"}, {KindNumber, "UNDEF", "–"}, {KindString, "", "–"}, {KindString, "  ", "–"},
		{KindString, "Hallo", "Hallo"}, {KindNumber, "abc", "abc"},
	} {
		if got := Format(c.k, c.raw); got != c.want {
			t.Errorf("Format(%s, %q) = %q, want %q", c.k, c.raw, got, c.want)
		}
	}
}

func TestFormatPower(t *testing.T) {
	for in, want := range map[string]string{
		"2400 W": "2,4 kW", "850 W": "850 W", "-900": "−900 W", "2.46 kW": "2,5 kW", "NULL": "–", "UNDEF": "–", "": "–",
		"0": "0 W", "999.6 W": "1 kW", "0.85 kW": "850 W", "-2400 W": "−2,4 kW", "1 A": "–", "abc": "–", "3000 W": "3 kW",
	} {
		if got := FormatPower(in); got != want {
			t.Errorf("FormatPower(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStoreSignalsOnlyOnChange(t *testing.T) {
	s := NewStore([]string{"A", "B"})
	drain := func() bool {
		select {
		case <-s.Changed():
			return true
		default:
			return false
		}
	}
	if drain() {
		t.Fatal("signal before any change")
	}
	s.Set("A", "ON")
	if !drain() {
		t.Error("no signal for a new value")
	}
	s.Set("A", "ON")
	if drain() {
		t.Error("signal for the same value")
	}
	s.Set("X", "1")
	if drain() {
		t.Error("signal for an unobserved name")
	}
	if _, ok := s.Get("X"); ok {
		t.Error("unobserved name stored")
	}
	s.Set("A", "OFF")
	s.Set("A", "ON") // two changes, one buffered signal, Set never blocks
	if !drain() || drain() {
		t.Error("signals are not coalesced")
	}
	if v, ok := s.Get("A"); !ok || v != "ON" {
		t.Errorf("Get = %q, %v", v, ok)
	}
	if _, ok := s.Get("B"); ok {
		t.Error("B has a value before any Set")
	}
}

func TestStorePending(t *testing.T) {
	s := NewStore([]string{"A"})
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	s.MarkPending("A", t0.Add(3*time.Second))
	if !s.Pending("A", t0.Add(2*time.Second)) || s.Pending("A", t0.Add(3*time.Second)) {
		t.Error("pending does not end at the deadline")
	}
	s.MarkPending("A", t0.Add(3*time.Second))
	s.Set("A", "ON")
	if s.Pending("A", t0) {
		t.Error("a new state did not end pending")
	}
	if s.Pending("Z", t0) {
		t.Error("unknown name pending")
	}
}

// fakeClock advances only when asked to sleep; onSleep may end the test's loop.
type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	sleeps  []time.Duration
	onSleep func(n int)
}

func (f *fakeClock) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *fakeClock) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
}

func (f *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	f.mu.Lock()
	f.sleeps = append(f.sleeps, d)
	f.now = f.now.Add(d)
	n := len(f.sleeps)
	hook := f.onSleep
	f.mu.Unlock()
	if hook != nil {
		hook(n)
	}
	return ctx.Err()
}

func newClock() *fakeClock { return &fakeClock{now: time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)} }

// scriptSource answers each connection from a script. events gets the connection number (from 1).
type scriptSource struct {
	mu      sync.Mutex
	items   func(n int) ([]openhab.Item, error)
	events  func(n int, ctx context.Context, opened func(), fn func(openhab.StateEvent)) error
	nItems  int
	nEvents int
}

func (s *scriptSource) Items(ctx context.Context) ([]openhab.Item, error) {
	s.mu.Lock()
	s.nItems++
	n := s.nItems
	s.mu.Unlock()
	return s.items(n)
}

func (s *scriptSource) Events(ctx context.Context, opened func(), fn func(openhab.StateEvent)) error {
	s.mu.Lock()
	s.nEvents++
	n := s.nEvents
	s.mu.Unlock()
	return s.events(n, ctx, opened, fn)
}

// waitConnected polls until the store says the stream is up (it is set after the sync).
func waitConnected(t *testing.T, s *Store) {
	t.Helper()
	for i := 0; i < 2000; i++ {
		if ok, _ := s.Connected(); ok {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Error("never connected")
}

func TestWatchResyncsAfterDrop(t *testing.T) {
	clk := newClock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewStore([]string{"A", "B"})
	src := &scriptSource{}
	src.items = func(n int) ([]openhab.Item, error) {
		if n == 1 {
			return []openhab.Item{{Name: "A", State: "OFF"}, {Name: "B", State: "1"}}, nil
		}
		defer cancel()
		// B changed while the stream was down and exists only here
		return []openhab.Item{{Name: "A", State: "OFF"}, {Name: "B", State: "2"}}, nil
	}
	src.events = func(n int, ctx context.Context, opened func(), fn func(openhab.StateEvent)) error {
		opened()
		if n == 1 {
			waitConnected(t, s)
			return errors.New("connection lost")
		}
		<-ctx.Done()
		return ctx.Err()
	}
	err := watch(ctx, src, s, clk)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("watch = %v", err)
	}
	if v, _ := s.Get("B"); v != "2" {
		t.Errorf("after reconnect B = %q, want 2 (resync)", v)
	}
	if src.nItems != 2 {
		t.Errorf("states read %d times, want 2", src.nItems)
	}
}

func TestWatchKeepsChangeBetweenSnapshotAndSubscription(t *testing.T) {
	clk := newClock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewStore([]string{"A", "B"})
	src := &scriptSource{}
	src.items = func(int) ([]openhab.Item, error) {
		time.Sleep(30 * time.Millisecond) // the events below arrive while this is "reading"
		return []openhab.Item{{Name: "A", State: "OLD"}, {Name: "B", State: "OLD"}}, nil
	}
	src.events = func(n int, ctx context.Context, opened func(), fn func(openhab.StateEvent)) error {
		opened()
		fn(openhab.StateEvent{Item: "A", State: "MID"})
		fn(openhab.StateEvent{Item: "A", State: "NEW"}) // last one wins
		waitConnected(t, s)
		fn(openhab.StateEvent{Item: "B", State: "LIVE"}) // after the sync: straight through
		<-ctx.Done()
		return ctx.Err()
	}
	go func() {
		waitConnected(t, s)
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	_ = watch(ctx, src, s, clk)
	if v, _ := s.Get("A"); v != "NEW" {
		t.Errorf("A = %q, want NEW (buffer replayed over the snapshot)", v)
	}
	if v, _ := s.Get("B"); v != "LIVE" {
		t.Errorf("B = %q, want LIVE", v)
	}
}

func TestWatchBackoff(t *testing.T) {
	clk := newClock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewStore(nil)
	src := &scriptSource{}
	src.items = func(int) ([]openhab.Item, error) { return nil, nil }
	src.events = func(int, context.Context, func(), func(openhab.StateEvent)) error { return errors.New("down") }
	clk.onSleep = func(n int) {
		if n == 9 {
			cancel()
		}
	}
	if err := watch(ctx, src, s, clk); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	sec := time.Second
	want := []time.Duration{1 * sec, 2 * sec, 4 * sec, 8 * sec, 16 * sec, 30 * sec, 30 * sec, 30 * sec, 30 * sec}
	if !reflect.DeepEqual(clk.sleeps, want) {
		t.Errorf("waits %v, want %v", clk.sleeps, want)
	}
}

// A stream openHAB ended for being idle (a quiet house) is reopened without a warning; a real
// failure is still warned about.
func TestWatchIdleIsNoFailure(t *testing.T) {
	var buf safeLog
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	defer slog.SetDefault(old)

	for _, c := range []struct {
		err  error
		warn bool
	}{{openhab.ErrEventsIdle, false}, {errors.New("down"), true}} {
		buf.reset()
		clk := newClock()
		ctx, cancel := context.WithCancel(context.Background())
		src := &scriptSource{}
		src.items = func(int) ([]openhab.Item, error) { return nil, nil }
		src.events = func(int, context.Context, func(), func(openhab.StateEvent)) error { return c.err }
		clk.onSleep = func(n int) {
			if n == 2 {
				cancel()
			}
		}
		_ = watch(ctx, src, NewStore(nil), clk)
		cancel()
		if got := strings.Contains(buf.String(), "not followed"); got != c.warn {
			t.Errorf("%v: warned %v, want %v (log %q)", c.err, got, c.warn, buf.String())
		}
	}
}

// safeLog is a log buffer for slog's handler.
type safeLog struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *safeLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *safeLog) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func (l *safeLog) reset() { l.mu.Lock(); l.b.Reset(); l.mu.Unlock() }

func TestWatchBackoffResetsAfterStableConnection(t *testing.T) {
	clk := newClock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewStore(nil)
	src := &scriptSource{}
	src.items = func(int) ([]openhab.Item, error) { return nil, nil }
	src.events = func(n int, _ context.Context, opened func(), _ func(openhab.StateEvent)) error {
		opened()
		waitConnected(t, s)
		if n == 4 {
			clk.advance(61 * time.Second) // this connection stood for over a minute
		} else {
			clk.advance(time.Second)
		}
		return errors.New("down")
	}
	clk.onSleep = func(n int) {
		if n == 5 {
			cancel()
		}
	}
	_ = watch(ctx, src, s, clk)
	sec := time.Second
	if want := []time.Duration{1 * sec, 2 * sec, 4 * sec, 1 * sec, 2 * sec}; !reflect.DeepEqual(clk.sleeps, want) {
		t.Errorf("waits %v, want %v", clk.sleeps, want)
	}
}

func TestConnectedFlag(t *testing.T) {
	clk := newClock()
	start := clk.Now()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewStore([]string{"A"})
	src := &scriptSource{}
	src.items = func(int) ([]openhab.Item, error) { return []openhab.Item{{Name: "A", State: "1"}}, nil }
	src.events = func(n int, _ context.Context, opened func(), _ func(openhab.StateEvent)) error {
		opened()
		waitConnected(t, s)
		if ok, since := s.Connected(); !ok || !since.Equal(start) {
			t.Errorf("during stream: %v %v", ok, since)
		}
		clk.advance(5 * time.Second)
		return errors.New("down")
	}
	clk.onSleep = func(int) { cancel() }
	_ = watch(ctx, src, s, clk)
	ok, since := s.Connected()
	if ok {
		t.Error("still connected after the drop")
	}
	if want := start.Add(5 * time.Second); !since.Equal(want) {
		t.Errorf("since %v, want the drop at %v", since, want)
	}
}

// Items answer, the stream fails at once, again and again: never connected, and the time of the
// first drop stays, so the "openHAB getrennt" pill can appear after 30 s.
func TestConnectedStaysDownWhenStreamFailsAtOnce(t *testing.T) {
	clk := newClock()
	first := clk.Now()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewStore([]string{"A"})
	src := &scriptSource{}
	src.items = func(int) ([]openhab.Item, error) { return []openhab.Item{{Name: "A", State: "1"}}, nil }
	src.events = func(int, context.Context, func(), func(openhab.StateEvent)) error { return errors.New("refused") }
	var sinces []time.Time
	clk.onSleep = func(n int) {
		ok, since := s.Connected()
		if ok {
			t.Errorf("connected after retry %d", n)
		}
		sinces = append(sinces, since)
		if n == 5 {
			cancel()
		}
	}
	_ = watch(ctx, src, s, clk)
	for i, since := range sinces {
		if !since.Equal(first) {
			t.Errorf("retry %d: since %v, want the first drop %v", i+1, since, first)
		}
	}
	if src.nItems != 0 {
		t.Errorf("states read %d times before any stream opened", src.nItems)
	}
	if _, ok := s.Get("A"); ok {
		t.Error("state applied without a stream")
	}
}

func TestWatchItemsFailAfterOpenKeepsDown(t *testing.T) {
	clk := newClock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewStore([]string{"A"})
	src := &scriptSource{}
	src.items = func(int) ([]openhab.Item, error) { return nil, openhab.ErrUnreachable }
	src.events = func(_ int, ctx context.Context, opened func(), _ func(openhab.StateEvent)) error {
		opened()
		<-ctx.Done()
		return ctx.Err()
	}
	clk.onSleep = func(n int) {
		if ok, _ := s.Connected(); ok {
			t.Error("connected although the states could not be read")
		}
		if n == 2 {
			cancel()
		}
	}
	_ = watch(ctx, src, s, clk)
}

func TestWatchReturnsOnlyOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s := NewStore(nil)
	src := &scriptSource{}
	src.items = func(int) ([]openhab.Item, error) { return nil, errors.New("x") }
	src.events = func(int, context.Context, func(), func(openhab.StateEvent)) error { return errors.New("x") }
	done := make(chan error, 1)
	go func() { done <- Watch(ctx, src, s) }()
	select {
	case err := <-done:
		t.Fatalf("returned early: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("did not return after cancel")
	}
}

func TestErrKindHasNoText(t *testing.T) {
	for err, want := range map[error]string{
		fmt.Errorf("%w: dial tcp 192.0.2.1:8080", openhab.ErrUnreachable): "unreachable",
		openhab.ErrUnauthorized:          "unauthorized",
		errors.New("http://host/secret"): "error",
	} {
		if got := errKind(err); got != want {
			t.Errorf("errKind(%v) = %q, want %q", err, got, want)
		}
	}
}

func TestFormatRoundsDecimalsHalfUp(t *testing.T) {
	for raw, want := range map[string]string{
		"21.45 °C": "21,5 °C", "1.15 °C": "1,2 °C", "-1.15 °C": "−1,2 °C", "2.675": "2,7", "9.95 °C": "10 °C",
		"0.05": "0,1", "-0.04": "0", "99.96": "100",
	} {
		if got := Format(KindNumber, raw); got != want {
			t.Errorf("Format(%q) = %q, want %q", raw, got, want)
		}
	}
	if got := FormatPower("1.15 kW"); got != "1,2 kW" {
		t.Errorf("1.15 kW = %q", got)
	}
	if got := FormatPower("0.5 W"); got != "1 W" {
		t.Errorf("0.5 W = %q", got)
	}
}

func TestResolveGroupKind(t *testing.T) {
	items := []openhab.Item{
		{Name: "G1", Type: "Group", GroupType: "Switch", Tags: []string{"Lighting"}},
		{Name: "G2", Type: "Group", GroupType: "Dimmer"},
		{Name: "G3", Type: "Group", GroupType: "Number:Temperature"},
		{Name: "G4", Type: "Group"},
	}
	tiles, _ := Resolve(config.Panel{Tiles: []config.PanelTile{{Item: "G1"}, {Item: "G2"}, {Item: "G3"}, {Item: "G4"}}}, items)
	want := []Kind{KindSwitch, KindDimmer, KindNumber, KindString}
	for i, k := range want {
		if tiles[i].Kind != k {
			t.Errorf("tile %d kind %s, want %s", i, tiles[i].Kind, k)
		}
	}
	if tiles[0].Icon != "lightbulb" {
		t.Errorf("icon %q", tiles[0].Icon)
	}
	for i, tl := range tiles {
		if !tl.ReadOnly {
			t.Errorf("group tile %d not read-only", i)
		}
	}
}

func TestPendingExpirySendsNoSignal(t *testing.T) {
	s := NewStore([]string{"A"})
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	s.MarkPending("A", t0.Add(3*time.Second))
	<-s.Changed() // the mark itself signals
	if s.Pending("A", t0.Add(4*time.Second)) {
		t.Fatal("still pending")
	}
	select {
	case <-s.Changed():
		t.Error("expiry signalled")
	default:
	}
}

func f64(v float64) *float64 { return &v }

func forecast(cond string, temp, hi, lo float64) ForecastFunc {
	return func(context.Context, float64, float64) (openmeteo.Now, []openmeteo.Day, error) {
		return openmeteo.Now{Condition: cond, Temp: temp}, []openmeteo.Day{{High: hi, Low: lo}, {High: 1, Low: 0}}, nil
	}
}

func TestWeatherKeepsLastValue3h(t *testing.T) {
	clk := newClock()
	fail := false
	var gotLat, gotLon float64
	fetch := func(ctx context.Context, lat, lon float64) (openmeteo.Now, []openmeteo.Day, error) {
		gotLat, gotLon = lat, lon
		if fail {
			return openmeteo.Now{}, nil, errors.New("offline")
		}
		return forecast("sunny", 12.5, 15, 4)(ctx, lat, lon)
	}
	w := newWeather(config.WeatherCfg{Latitude: f64(50), Longitude: f64(8)}, NewStore(nil), fetch, clk)
	if w.Now().OK {
		t.Fatal("OK before the first fetch")
	}
	if err := w.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if gotLat != 50 || gotLon != 8 {
		t.Errorf("fetched %v %v", gotLat, gotLon)
	}
	want := Weather{Icon: "weather-sunny", Temp: 12.5, High: 15, Low: 4, OK: true, HaveHighLow: true}
	if got := w.Now(); got != want {
		t.Errorf("Now = %+v, want %+v", got, want)
	}
	fail = true
	clk.advance(2*time.Hour + 59*time.Minute)
	if err := w.refresh(context.Background()); err == nil {
		t.Error("failed fetch reported no error")
	}
	if got := w.Now(); got != want {
		t.Errorf("after 2h59 of failures Now = %+v, want the last value", got)
	}
	clk.advance(2 * time.Minute)
	if got := w.Now(); got.OK {
		t.Errorf("after 3h01 Now = %+v, want OK=false", got)
	}
	fail = false
	if err := w.refresh(context.Background()); err != nil || !w.Now().OK {
		t.Errorf("no recovery: %v %+v", err, w.Now())
	}
}

func TestWeatherRunInterval(t *testing.T) {
	clk := newClock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	fetch := func(context.Context, float64, float64) (openmeteo.Now, []openmeteo.Day, error) {
		calls++
		if calls == 1 {
			return openmeteo.Now{}, nil, errors.New("no network yet")
		}
		return openmeteo.Now{Condition: "rainy", Temp: 3}, nil, nil
	}
	clk.onSleep = func(n int) {
		if n == 3 {
			cancel()
		}
	}
	w := newWeather(config.WeatherCfg{Latitude: f64(1), Longitude: f64(2)}, NewStore(nil), fetch, clk)
	if err := w.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if want := []time.Duration{time.Minute, 15 * time.Minute, 15 * time.Minute}; !reflect.DeepEqual(clk.sleeps, want) {
		t.Errorf("waits %v, want %v", clk.sleeps, want)
	}
	select {
	case <-w.Changed():
	default:
		t.Error("no change signal")
	}
}

func TestWeatherItemsWin(t *testing.T) {
	clk := newClock()
	s := NewStore([]string{"T", "H", "L"})
	cfg := config.WeatherCfg{Latitude: f64(1), Longitude: f64(2), TempItem: "T", HighItem: "H", LowItem: "L"}
	w := newWeather(cfg, s, forecast("rainy", 10, 12, 6), clk)
	_ = w.refresh(context.Background())
	if got := w.Now(); got.Icon != "weather-rainy" || got.Temp != 10 {
		t.Errorf("without items: %+v", got)
	}
	s.Set("T", "21.5 °C")
	s.Set("H", "25 °C")
	s.Set("L", "NULL")
	got := w.Now()
	want := Weather{Icon: "thermometer", Temp: 21.5, High: 25, Low: 6, OK: true, HaveHighLow: true}
	if got != want {
		t.Errorf("Now = %+v, want %+v (item temp and high win, low falls back)", got, want)
	}
	// items alone, no coordinates
	w2 := newWeather(config.WeatherCfg{TempItem: "T"}, s, nil, clk)
	if got := w2.Now(); !got.OK || got.Temp != 21.5 || got.Icon != "thermometer" {
		t.Errorf("items only: %+v", got)
	}
	if w2.Now().HaveHighLow {
		t.Error("high/low claimed with only a temperature item")
	}
	s.Set("T", "UNDEF")
	if w2.Now().OK {
		t.Error("UNDEF temperature still OK")
	}
}

func TestWeatherIconMap(t *testing.T) {
	for cond, want := range map[string]string{
		"sunny": "weather-sunny", "clear-night": "weather-night", "partlycloudy": "weather-partly-cloudy",
		"cloudy": "weather-cloudy", "fog": "weather-fog", "rainy": "weather-rainy", "pouring": "weather-pouring",
		"snowy": "weather-snowy", "snowy-rainy": "weather-snowy-rainy", "lightning": "weather-lightning",
		"lightning-rainy": "weather-lightning-rainy", "hail": "weather-hail", "windy": "weather-windy",
		"exceptional": "weather-cloudy", "": "weather-cloudy",
	} {
		if got := WeatherIcon(cond); got != want {
			t.Errorf("WeatherIcon(%q) = %q, want %q", cond, got, want)
		}
	}
}

func TestWeatherIconsAreInTheFont(t *testing.T) {
	// every icon the panel can pick must exist in the bundled font
	for _, name := range []string{"thermometer", "power", "lightbulb", "window-shutter", "thermostat", "gauge", "window-closed-variant", "window-open-variant", "text", "palette"} {
		if !iconKnown(name) {
			t.Errorf("icon %q is not in the font", name)
		}
	}
	for cond := range weatherIcons {
		if !iconKnown(WeatherIcon(cond)) {
			t.Errorf("icon for %q is not in the font", cond)
		}
	}
}

// The store remembers, per item, the last level above 0 a state update carried: it ignores 0, OFF,
// ON (no level) and unreadable states, and keeps it through them.
func TestStoreLastLevel(t *testing.T) {
	s := NewStore([]string{"D"})
	if got := s.LastLevel("D"); got != 0 {
		t.Fatalf("LastLevel before any state = %d", got)
	}
	for _, c := range []struct {
		raw  string
		want int
	}{
		{"40", 40},
		{"0", 40},
		{"OFF", 40},
		{"ON", 40},
		{"NULL", 40},
		{"UNDEF", 40},
		{"75.4", 75},
		{"100", 100},
		{"0.2", 1},
		{"250", 100},
		{"-5", 100},
		{"60 %", 60},
		{"OFF", 60},
	} {
		s.Set("D", c.raw)
		if got := s.LastLevel("D"); got != c.want {
			t.Errorf("after %q: LastLevel = %d, want %d", c.raw, got, c.want)
		}
	}
	s.Set("X", "50") // not observed
	if got := s.LastLevel("X"); got != 0 {
		t.Errorf("unobserved item remembered %d", got)
	}
}
