package nearest

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

// The devices of a test share 127.0.0.1, so each group knows exactly one peer.
func pair(t *testing.T) (a, b *Group) {
	t.Helper()
	a, b = New(Options{Peers: []string{"x"}, Listen: ":1"}), New(Options{Peers: []string{"x"}, Listen: ":1"})
	sa, sb := httptest.NewServer(a), httptest.NewServer(b)
	t.Cleanup(sa.Close)
	t.Cleanup(sb.Close)
	link(a, sb)
	link(b, sa)
	return a, b
}

func link(g *Group, to *httptest.Server) {
	ap := netip.MustParseAddrPort(strings.TrimPrefix(to.URL, "http://"))
	g.mu.Lock()
	g.addrs = map[netip.Addr]string{ap.Addr(): itoa(ap.Port())}
	g.mu.Unlock()
}

func itoa(p uint16) string { return netip.AddrPortFrom(netip.IPv4Unspecified(), p).String()[8:] }

func get(t *testing.T, c <-chan Decision) Decision {
	t.Helper()
	select {
	case d := <-c:
		return d
	case <-time.After(3 * time.Second):
		t.Fatal("no decision")
		panic("")
	}
}

func TestBestAnswersWhateverTheOrderAndDelay(t *testing.T) {
	for _, delay := range []time.Duration{0, 20 * time.Millisecond, 120 * time.Millisecond} {
		for _, aFirst := range []bool{true, false} {
			a, b := pair(t)
			var ca, cb <-chan Decision
			if aFirst {
				ca = a.Claim("alexa", 0, 30, 20)
				time.Sleep(delay)
				cb = b.Claim("alexa", 0, 18, 10)
			} else {
				cb = b.Claim("alexa", 0, 18, 10)
				time.Sleep(delay)
				ca = a.Claim("alexa", 0, 30, 20)
			}
			if da, db := get(t, ca), get(t, cb); !da.Won || db.Won {
				t.Errorf("delay %s, a first %v: a %+v, b %+v", delay, aFirst, da, db)
			}
		}
	}
}

func TestNeverBothNorNone(t *testing.T) {
	for i := range 40 {
		a, b := pair(t)
		ca, cb := a.Claim("alexa", 0, 20, 10), b.Claim("alexa", 0, 20, 10)
		if da, db := get(t, ca), get(t, cb); da.Won == db.Won {
			t.Fatalf("round %d: a %+v, b %+v", i, da, db)
		}
	}
}

// Too late for the window, the better one stands down: the other one answers already.
func TestLateClaimStandsDown(t *testing.T) {
	a, b := pair(t)
	if d := get(t, a.Claim("alexa", 0, 10, 5)); !d.Won || d.Took < Window/2 {
		t.Fatalf("alone: %+v", d)
	}
	if d := get(t, b.Claim("alexa", 0, 40, 30)); d.Won || d.Why != "already answered" {
		t.Errorf("late: %+v", d)
	}
}

func TestAnotherWordIsAnotherContest(t *testing.T) {
	a, b := pair(t)
	ca, cb := a.Claim("alexa", 0, 10, 5), b.Claim("computer", 0, 40, 30)
	if da, db := get(t, ca), get(t, cb); !da.Won || !db.Won {
		t.Errorf("a %+v, b %+v", da, db)
	}
}

// The word said again while a device already listens is that device's, however well the other hears it.
func TestListeningDeviceKeepsTheWord(t *testing.T) {
	a, b := pair(t)
	a.Take("alexa", RankTalking)
	if d := get(t, b.Claim("alexa", RankIdle, 40, 30)); d.Won {
		t.Errorf("%+v", d)
	}
}

func TestRingingDeviceTakesTheWord(t *testing.T) {
	a, b := pair(t)
	cb := b.Claim("alexa", 0, 40, 30)
	a.Take("alexa", RankRinging)
	if d := get(t, cb); d.Won {
		t.Errorf("%+v", d)
	}
}

func TestUnreachablePeerCostsNoMoreThanTheWindow(t *testing.T) {
	a, _ := pair(t)
	dead := httptest.NewServer(http.NotFoundHandler())
	link(a, dead)
	dead.Close()
	if d := get(t, a.Claim("alexa", 0, 10, 5)); !d.Won || d.Took > Window+100*time.Millisecond {
		t.Errorf("%+v", d)
	}
	hang := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { time.Sleep(time.Second) }))
	defer hang.Close()
	link(a, hang)
	if d := get(t, a.Claim("alexa", 0, 10, 5)); !d.Won || d.Took > Window+150*time.Millisecond {
		t.Errorf("%+v", d)
	}
}

func TestStrangersAreRefused(t *testing.T) {
	g := New(Options{Peers: []string{"192.0.2.9"}, Listen: ":8181"})
	g.resolve(t.Context())
	for remote, want := range map[string]int{"192.0.2.1:5": 403, "192.0.2.9:5": 200, "[::ffff:192.0.2.9]:5": 200} {
		r := httptest.NewRequest("POST", Path, strings.NewReader(`{"from":"x","word":"alexa","score":99}`))
		r.RemoteAddr = remote
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%s: %d, want %d", remote, w.Code, want)
		}
	}
}

func TestBetter(t *testing.T) {
	c := func(from string, rank int, score, mean float64) Claim {
		return Claim{From: from, Rank: rank, Score: score, Mean: mean}
	}
	for i, p := range [][2]Claim{
		{c("b", 1, 5, 5), c("a", 0, 50, 50)},
		{c("b", 0, 22, 1), c("a", 0, 20, 9)},
		{c("b", 0, 20.1, 9), c("a", 0, 20.4, 8)},
		{c("a", 0, 20, 9), c("b", 0, 20, 9)},
	} {
		if !Better(p[0], p[1]) || Better(p[1], p[0]) {
			t.Errorf("case %d", i)
		}
	}
	if New(Options{Listen: ":8181"}) != nil {
		t.Error("a group without peers")
	}
}

// A device that speaks and did not hear the word itself was most likely what the other one heard.
func TestAnotherOnesVoiceIsNoWakeWord(t *testing.T) {
	a, b := pair(t)
	speaking := true
	b.speaks = func() bool { return speaking }
	if d := get(t, a.Claim("alexa", RankIdle, 23, 13)); d.Won || d.Why != "another one is speaking" {
		t.Errorf("idle: %+v", d)
	}
	if d := get(t, a.Claim("alexa", RankTalking, 23, 13)); !d.Won {
		t.Errorf("it speaks itself, the word interrupts it: %+v", d)
	}
	speaking = false
	if d := get(t, a.Claim("alexa", RankIdle, 23, 13)); !d.Won {
		t.Errorf("the other one is quiet: %+v", d)
	}
}

// Someone interrupts the device that speaks: it hears the word itself and keeps it.
func TestSpeakingDeviceIsInterrupted(t *testing.T) {
	a, b := pair(t)
	b.speaks = func() bool { return true }
	ca, cb := a.Claim("alexa", RankIdle, 30, 20), b.Claim("alexa", RankTalking, 5, 2)
	if da, db := get(t, ca), get(t, cb); da.Won || !db.Won {
		t.Errorf("a %+v, b %+v", da, db)
	}
}
