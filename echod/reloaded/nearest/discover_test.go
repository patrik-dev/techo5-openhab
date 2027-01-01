package nearest

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/libp2p/zeroconf/v2"
)

// house is a home network for tests: what is announced is heard by every look.
type house struct {
	mu      sync.Mutex
	records map[string]record
	looks   int
	failing int // announcements that fail first
}

// seat is one device's place in the house.
type seat struct {
	h  *house
	mu sync.Mutex
	ip string // "" without a network
}

func (s *seat) move(ip string) { s.mu.Lock(); s.ip = ip; s.mu.Unlock() }

func (s *seat) lan() lan {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ip == "" {
		return lan{}
	}
	return lan{nets: []netip.Prefix{netip.MustParsePrefix(s.ip + "/24")}}
}

func (s *seat) announce(l lan, me record) (func(), error) {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	if s.h.failing > 0 {
		s.h.failing--
		return nil, errors.New("no")
	}
	me.addrs = []netip.Addr{l.nets[0].Addr()}
	s.h.records[me.id] = me
	return func() { s.h.mu.Lock(); delete(s.h.records, me.id); s.h.mu.Unlock() }, nil
}

func (s *seat) look(context.Context, lan) ([]record, error) {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	s.h.looks++
	var rs []record
	for _, r := range s.h.records {
		rs = append(rs, r)
	}
	return rs, nil
}

// join puts a device into the house; every wait takes a millisecond.
func (h *house) join(t *testing.T, name, ip string) (*Group, *seat, context.CancelFunc) {
	t.Helper()
	g := New(Options{Discover: true, Name: name, Listen: ":8181"})
	s := &seat{h: h, ip: ip}
	g.net = s
	g.hello = func(netip.Addr, string) {}
	g.after = func(time.Duration) <-chan time.Time { return time.After(time.Millisecond) }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = g.Run(ctx) }()
	stop := func() { cancel(); <-done }
	t.Cleanup(stop)
	return g, s, stop
}

func until(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !f(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("never: %s", what)
		}
	}
}

func finds(g *Group, want ...string) func() bool {
	return func() bool {
		var got []string
		for _, p := range g.Found() {
			got = append(got, p.Name+" "+p.Address)
		}
		return slices.Equal(got, want)
	}
}

func TestDevicesFindEachOther(t *testing.T) {
	h := &house{records: map[string]record{}, failing: 1}
	a, _, _ := h.join(t, "Flur", "192.168.1.10")
	b, sb, _ := h.join(t, "Küche", "") // its Wi-Fi comes later
	until(t, "Flur announced", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.records) == 1 })
	sb.move("192.168.1.11")
	until(t, "Flur finds Küche", finds(a, "Küche 192.168.1.11"))
	until(t, "Küche finds Flur", finds(b, "Flur 192.168.1.10"))

	sb.move("192.168.1.99") // the router gives it another address
	until(t, "the new address alone", finds(a, "Küche 192.168.1.99"))
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.addrs) != 1 || a.addrs[netip.MustParseAddr("192.168.1.99")] != "8181" {
		t.Errorf("claims go to %v", a.addrs)
	}
}

// A device that just started tells the others, which then look for it at once.
func TestNewDeviceGreets(t *testing.T) {
	old := New(Options{Discover: true})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = "192.168.1.11:5"
		old.ServeHTTP(w, r)
	}))
	defer srv.Close()
	to := netip.MustParseAddrPort(srv.Listener.Addr().String())
	g := New(Options{Discover: true})
	l := lan{nets: []netip.Prefix{netip.MustParsePrefix("192.168.1.11/24")}}
	rs := []record{{id: "old", port: 8181, addrs: []netip.Addr{netip.MustParseAddr("192.168.1.10")}}}
	if fresh := g.learn(l, rs, time.Now()); len(fresh) != 1 {
		t.Fatalf("new: %v", fresh)
	}
	if fresh := g.learn(l, rs, time.Now()); len(fresh) != 0 {
		t.Errorf("known, yet new: %v", fresh)
	}
	g.greet(to.Addr(), strconv.Itoa(int(to.Port())))
	until(t, "the other one looks", func() bool { return len(old.poke) == 1 })

	// Known, a greeting is no claim: it can not end a contest.
	old.learn(lan{nets: []netip.Prefix{netip.MustParsePrefix("192.168.1.10/24")}},
		[]record{{id: "new", port: 8181, addrs: []netip.Addr{netip.MustParseAddr("192.168.1.11")}}}, time.Now())
	r := httptest.NewRequest("POST", Path, strings.NewReader(`{"from":"new"}`))
	r.RemoteAddr = "192.168.1.11:5"
	w := httptest.NewRecorder()
	if old.ServeHTTP(w, r); w.Code != 204 || len(old.heard) != 0 {
		t.Errorf("greeting: %d, heard %v", w.Code, old.heard)
	}
}

func TestStopTakesTheAnnouncementBack(t *testing.T) {
	h := &house{records: map[string]record{}}
	_, _, stop := h.join(t, "Flur", "192.168.1.10")
	until(t, "announced", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.records) == 1 })
	stop()
	if h.mu.Lock(); len(h.records) != 0 {
		t.Error("still announced")
	}
	h.mu.Unlock()
}

func TestLearn(t *testing.T) {
	l := lan{nets: []netip.Prefix{netip.MustParsePrefix("192.168.1.10/24")}}
	rec := func(id, ip string) record {
		return record{id: id, name: id, port: 8181, addrs: []netip.Addr{netip.MustParseAddr(ip)}}
	}
	t0 := time.Now()
	g := New(Options{Discover: true, Peers: []string{"x"}})
	g.fixed = map[netip.Addr]string{netip.MustParseAddr("192.168.1.20"): "9000"}
	noPort := rec("noport", "192.168.1.30")
	noPort.port = 0
	g.learn(l, []record{
		rec(g.id, "192.168.1.31"),   // this device
		rec("self", "192.168.1.10"), // its own address
		rec("other", "192.168.2.5"), // another network
		rec("world", "8.8.8.8"), rec("lo", "127.0.0.1"), noPort,
		rec("entered", "192.168.1.20"), rec("good", "192.168.1.21"),
	}, t0)
	if !finds(g, "entered 192.168.1.20", "good 192.168.1.21")() {
		t.Errorf("found %v", g.Found())
	}
	if p := g.addrs[netip.MustParseAddr("192.168.1.20")]; p != "9000" {
		t.Errorf("the entered device's port became %q", p)
	}

	// One look without it is nothing; long without it, it is gone. What was entered stays.
	g.learn(l, nil, t0.Add(forgetAfter))
	if len(g.Found()) != 2 {
		t.Error("forgotten too early")
	}
	g.learn(l, nil, t0.Add(forgetAfter+time.Second))
	if len(g.Found()) != 0 || len(g.addrs) != 1 {
		t.Errorf("found %v, addrs %v", g.Found(), g.addrs)
	}

	for i := range 40 {
		g.learn(l, []record{rec("n"+itoa(uint16(i)), netip.AddrFrom4([4]byte{192, 168, 1, byte(100 + i)}).String())}, t0)
	}
	if n := len(g.Found()); n != maxFound {
		t.Errorf("%d found, want at most %d", n, maxFound)
	}
}

func TestFoundDeviceMayClaimAndStrangerIsLookedFor(t *testing.T) {
	g := New(Options{Discover: true})
	post := func(remote string) int {
		r := httptest.NewRequest("POST", Path, strings.NewReader(`{"from":"x","word":"alexa","score":9}`))
		r.RemoteAddr = remote
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		return w.Code
	}
	if c := post("192.168.1.21:5"); c != 403 || len(g.poke) != 1 {
		t.Errorf("stranger: %d, looks asked for %d", c, len(g.poke))
	}
	g.learn(lan{nets: []netip.Prefix{netip.MustParsePrefix("192.168.1.10/24")}},
		[]record{{id: "y", port: 8181, addrs: []netip.Addr{netip.MustParseAddr("192.168.1.21")}}}, time.Now())
	if c := post("192.168.1.21:5"); c != 200 {
		t.Errorf("found device: %d", c)
	}
}

func TestDiscoverOffOrUnreachable(t *testing.T) {
	if New(Options{}) != nil || New(Options{Discover: true, Listen: "127.0.0.1:8181"}) != nil || New(Options{Discover: true, Listen: "localhost:8181"}) != nil {
		t.Error("a group although nobody can be found or reach this device")
	}
	if g := New(Options{Discover: true, Listen: "0.0.0.0:80"}); g == nil || g.ownPort() != 80 {
		t.Error("no group, or not with the listen port")
	}
	var none *Group
	if none.Found() != nil {
		t.Error("no group finds something")
	}
	// Alone in the house it answers at once.
	if d := get(t, New(Options{Discover: true}).Claim("alexa", 0, 1, 1)); !d.Won || d.Took > 50*time.Millisecond {
		t.Errorf("alone: %+v", d)
	}
}

func TestRecord(t *testing.T) {
	me := record{id: "ab", name: "Küche = oben", port: 8181}
	e := &zeroconf.ServiceEntry{}
	e.Port, e.Text, e.AddrIPv4 = 8181, me.text(), []net.IP{net.ParseIP("192.168.1.5")}
	r, ok := parse(e)
	if !ok || r.id != me.id || r.name != me.name || r.port != 8181 || !slices.Equal(r.addrs, []netip.Addr{netip.MustParseAddr("192.168.1.5")}) {
		t.Errorf("%+v %v", r, ok)
	}
	for _, text := range [][]string{nil, {"id=ab"}, {"v=1"}, {"v=2", "id=ab"}, {"v=1", "id=" + strings.Repeat("a", 65)}} {
		e.Text = text
		if _, ok := parse(e); ok {
			t.Errorf("%q accepted", text)
		}
	}
	for in, want := range map[string]string{"": "Echo", " \x1b[31mDot\n": "[31mDot", strings.Repeat("ä", 99): strings.Repeat("ä", maxName)} {
		if got := cleanName(in); got != want {
			t.Errorf("cleanName(%q) = %q", in, got)
		}
	}
}
