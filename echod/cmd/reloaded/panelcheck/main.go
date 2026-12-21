// Command panelcheck measures the control panel's live state on the device beside the running
// TECHO5: it reads openHAB (GET only, it never sends a command), follows the event stream and
// prints numbers and formatted values: tiles found and missing, the time until every state is
// there, events per minute, the power pills and the weather line. It shows nothing on the screen
// and prints no item name, address, token or coordinate.
//
//	/data/local/tmp/panelcheck -items A,B,C -power X,Y -seconds 120
//
// Without -items and -power it uses the panel section of the configuration.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/panel"
)

func main() {
	cfgPath := flag.String("config", config.DefaultPath, "configuration with the openHAB access")
	items := flag.String("items", "", "comma separated item names to use as tiles instead of the configured ones")
	power := flag.String("power", "", "comma separated item names to use as power pills instead of the configured ones")
	seconds := flag.Int("seconds", 120, "how long to follow the event stream")
	auto := flag.Bool("auto", false, "pick up to 6 existing items of different types and up to 2 power items by itself (nothing is printed about which)")
	flag.Parse()

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fail("config: cannot load") // the error could quote the file
	}
	pc := cfg.Panel
	if *items != "" {
		pc.Tiles = nil
		for _, n := range split(*items) {
			pc.Tiles = append(pc.Tiles, config.PanelTile{Item: n})
		}
	}
	if *power != "" {
		pc.Power = nil
		for _, n := range split(*power) {
			pc.Power = append(pc.Power, config.PowerItem{Item: n})
		}
	}

	client := openhab.New(cfg.OpenHAB.URL, cfg.OpenHAB.Token)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	start := time.Now()
	all, err := client.Items(ctx)
	if err != nil {
		fail("openhab: cannot read the items") // never print the error: it could name the host
	}
	if *auto && *items == "" && *power == "" {
		pc.Tiles, pc.Power = pick(all)
	}
	if len(pc.Tiles)+len(pc.Power) == 0 {
		fail("nothing to check: give -items/-power or -auto, or configure panel.tiles")
	}
	tiles, missing := panel.Resolve(pc, all)
	fmt.Printf("openHAB: %d items in %.2f s\n", len(all), time.Since(start).Seconds())
	fmt.Printf("tiles: %d found, %d missing\n", len(tiles), len(missing))

	have := map[string]bool{}
	for _, it := range all {
		have[it.Name] = true
	}
	var names, powerNames []string
	for _, t := range tiles {
		names = append(names, t.Item)
	}
	powerFound := 0
	for _, p := range pc.Power {
		if have[p.Item] {
			powerFound++
			names = append(names, p.Item)
			powerNames = append(powerNames, p.Item)
		}
	}
	fmt.Printf("power pills: %d found, %d missing\n", powerFound, len(pc.Power)-powerFound)
	if w := pc.Weather; w.TempItem != "" || w.HighItem != "" || w.LowItem != "" {
		for _, n := range []string{w.TempItem, w.HighItem, w.LowItem} {
			if have[n] { // only items that exist: a missing one would keep "all there" false
				names = append(names, n)
			}
		}
	}

	store := panel.NewStore(names)
	src := &counting{c: client, perItem: map[string]int{}}
	watchDone := make(chan struct{})
	watchStart := time.Now()
	go func() { defer close(watchDone); _ = panel.Watch(ctx, src, store) }()

	// time until every state is there
	allThere := func() bool {
		for _, n := range names {
			if n == "" {
				continue
			}
			if _, ok := store.Get(n); !ok {
				return false
			}
		}
		return true
	}
	var ready time.Duration
	for deadline := time.Now().Add(15 * time.Second); ; {
		if allThere() {
			ready = time.Since(watchStart)
			fmt.Printf("states: all %d there after %.2f s\n", len(names), ready.Seconds())
			break
		}
		if time.Now().After(deadline) {
			fmt.Println("states: not all there after 15 s")
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	// weather
	wsrc := panel.NewWeather(pc.Weather, store, panel.OpenMeteoForecast)
	go func() { _ = wsrc.Run(ctx) }()

	// follow the stream; count the redraws the store would ask for
	var changes int
	var mu sync.Mutex
	go func() {
		for {
			select {
			case <-store.Changed():
				mu.Lock()
				changes++
				mu.Unlock()
			case <-ctx.Done():
				return
			}
		}
	}()
	select { // the first fill and the weather's first answer are not draw requests of the quiet stream
	case <-store.Changed():
	default:
	}
	startFollow := time.Now()
	src.reset()
	mu.Lock()
	changes = 0
	mu.Unlock()
	time.Sleep(time.Duration(*seconds) * time.Second)
	span := time.Since(startFollow)
	perMin := func(n int) float64 { return float64(n) / span.Minutes() }
	mu.Lock()
	ch := changes
	mu.Unlock()
	total, per := src.snapshot()
	fmt.Printf("events: %d in %.0f s = %.1f per minute (all items of the stream: %d, %.1f per minute)\n",
		sum(per, names), span.Seconds(), perMin(sum(per, names)), total, perMin(total))
	for i, n := range powerNames {
		fmt.Printf("power pill %d: %d events = %.1f per minute\n", i+1, per[n], perMin(per[n]))
	}
	fmt.Printf("store changes (draw requests): %d = %.1f per minute\n", ch, perMin(ch))
	if ok, _ := store.Connected(); ok {
		fmt.Println("event stream: connected")
	} else {
		fmt.Println("event stream: NOT connected")
	}

	for i, t := range tiles {
		raw, _ := store.Get(t.Item)
		fmt.Printf("tile %d (%s, icon %s): %s\n", i+1, t.Kind, t.IconFor(raw), panel.Format(t.Kind, raw))
	}
	for i, n := range powerNames {
		raw, _ := store.Get(n)
		fmt.Printf("power pill %d: %s\n", i+1, panel.FormatPower(raw))
	}
	if wx := wsrc.Now(); wx.OK {
		fmt.Printf("weather: %s, %.1f °C, high %.1f, low %.1f\n", wx.Icon, wx.Temp, wx.High, wx.Low)
	} else {
		fmt.Println("weather: nothing to show")
	}
	cancel()
	<-watchDone
}

// counting wraps the client and counts the events of the stream, per item. It forwards only the
// two read calls the watch needs; nothing here can send a command.
type counting struct {
	c       *openhab.Client
	mu      sync.Mutex
	total   int
	perItem map[string]int
}

func (s *counting) Items(ctx context.Context) ([]openhab.Item, error) { return s.c.Items(ctx) }

func (s *counting) Events(ctx context.Context, opened func(), fn func(openhab.StateEvent)) error {
	return s.c.Events(ctx, opened, func(e openhab.StateEvent) {
		s.mu.Lock()
		s.total++
		s.perItem[e.Item]++
		s.mu.Unlock()
		fn(e)
	})
}

func (s *counting) reset() {
	s.mu.Lock()
	s.total, s.perItem = 0, map[string]int{}
	s.mu.Unlock()
}

func (s *counting) snapshot() (int, map[string]int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := make(map[string]int, len(s.perItem))
	for k, v := range s.perItem {
		m[k] = v
	}
	return s.total, m
}

func sum(per map[string]int, names []string) int {
	seen := map[string]bool{}
	n := 0
	for _, name := range names {
		if name != "" && !seen[name] {
			seen[name] = true
			n += per[name]
		}
	}
	return n
}

// pick chooses up to 6 tiles, one per item type first, and up to 2 power items (a number whose
// state is a power in W or kW). Names are never printed.
func pick(all []openhab.Item) ([]config.PanelTile, []config.PowerItem) {
	var tiles []config.PanelTile
	var pw []config.PowerItem
	isPower := func(it openhab.Item) bool {
		return strings.HasPrefix(it.Type, "Number") && (strings.HasSuffix(it.State, " W") || strings.HasSuffix(it.State, " kW"))
	}
	for _, it := range all {
		if isPower(it) && len(pw) < 2 {
			pw = append(pw, config.PowerItem{Item: it.Name})
		}
	}
	seen := map[string]bool{}
	for _, it := range all {
		t := it.Type
		if i := strings.IndexByte(t, ':'); i >= 0 {
			t = t[:i]
		}
		switch t {
		case "Switch", "Dimmer", "Rollershutter", "Contact", "Number", "String":
		default:
			continue
		}
		if seen[t] || isPower(it) || len(tiles) >= 6 || !validName(it.Name) {
			continue
		}
		seen[t] = true
		tiles = append(tiles, config.PanelTile{Item: it.Name})
	}
	// fill up with further plain items
	for _, it := range all {
		if len(tiles) >= 6 {
			break
		}
		if (it.Type == "Switch" || it.Type == "Dimmer") && validName(it.Name) {
			dup := false
			for _, t := range tiles {
				dup = dup || t.Item == it.Name
			}
			if !dup {
				tiles = append(tiles, config.PanelTile{Item: it.Name})
			}
		}
	}
	return tiles, pw
}

func validName(n string) bool {
	if n == "" || (n[0] >= '0' && n[0] <= '9') {
		return false
	}
	for _, r := range n {
		if !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

func split(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "panelcheck:", msg)
	os.Exit(1)
}
