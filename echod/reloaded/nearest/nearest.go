// Package nearest lets only one of several devices answer a wake word that more than one heard: each
// tells the others how well it heard it, and the best one answers. A device stands down only if another
// one says so in time; with the others off, unreachable or silent it answers after Window at the latest.
//
// The devices find each other in the home network (discover.go); more can be entered by address
// (nearest.peers). They talk over their HTTP server (POST Path) and take claims only from devices that
// were found or entered. Nothing but the numbers of a Claim is sent.
//
// Herkunft: the idea and the comparison (Better) are TECHO5's internal/feature/nearest, which itself
// depends on Home Assistant and features reloaded does not have.
package nearest

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

const (
	// Path is where claims arrive.
	Path = "/nearest"
	// Window is how long a device waits for the others at most: they notice the word a little later,
	// and the claim crosses the Wi-Fi.
	Window = 300 * time.Millisecond
	// Heard is how far back the loudness is read at a wake word: the word, which has just ended.
	Heard = 1200 * time.Millisecond
	// same is how far apart two devices hear one and the same word at most.
	same = 1200 * time.Millisecond

	bodyMax      = 1 << 10
	resolveEvery = 5 * time.Minute
	resolveAgain = 20 * time.Second // after a name that was not found: at boot the network comes late
)

// Ranks: what a device is doing outweighs how well it heard.
const (
	RankIdle    = 0
	RankTalking = 1 // a voice round runs here: the word most likely interrupts it
	RankRinging = 2 // a timer rings here: the word stops it
)

// Claim is how well a device heard the wake word. Score and Mean are dB over its own room's noise, so
// a more sensitive microphone does not win by itself.
type Claim struct {
	From  string  `json:"from"`
	Word  string  `json:"word"`
	Rank  int     `json:"rank"`
	Score float64 `json:"score"`
	Mean  float64 `json:"mean"`
}

// reply answers a claim: Taken if this device already answers the word, else its own claim, if any.
// Speaking says that this device speaks and did not hear the word itself: what the other one heard was
// most likely this device's voice.
type reply struct {
	Taken    bool   `json:"taken,omitempty"`
	Claim    *Claim `json:"claim,omitempty"`
	Speaking bool   `json:"speaking,omitempty"`
}

// Better reports whether a heard the word better than b. It is a total order for different senders, so
// two devices never both stand down.
func Better(a, b Claim) bool {
	if a.Rank != b.Rank {
		return a.Rank > b.Rank
	}
	if x, y := math.Round(a.Score), math.Round(b.Score); x != y {
		return x > y
	}
	if a.Mean != b.Mean {
		return a.Mean > b.Mean
	}
	if a.Score != b.Score {
		return a.Score > b.Score
	}
	return a.From < b.From
}

// Decision is the end of a contest.
type Decision struct {
	Won  bool
	Why  string
	Mine Claim
	Best *Claim // the best claim of another device, if one came
	Took time.Duration
}

type contest struct {
	mine    Claim
	at      time.Time
	open    bool
	won     bool
	best    *Claim
	waiting map[netip.Addr]bool // peers not heard from yet
	done    chan Decision
}

type arrived struct {
	Claim
	at time.Time
}

// Group is this device among the others.
type Group struct {
	id     string
	name   string
	peers  []string
	auto   bool
	port   string
	offset float64
	speaks func() bool // this device speaks now; nil: never
	client *http.Client

	net   mdns
	after func(time.Duration) <-chan time.Time
	poke  chan struct{}            // an unknown device sent a claim: look for it
	hello func(netip.Addr, string) // greet, or a test's

	mu    sync.Mutex
	fixed map[netip.Addr]string // the configured peers' addresses, with the port to reach them on
	found map[netip.Addr]found  // the devices that were found (discover.go)
	addrs map[netip.Addr]string // both, made by merge
	last  *contest
	heard map[netip.Addr]arrived
}

// Options says who the others are.
type Options struct {
	// Peers are host names or addresses of other devices, each with or without a port.
	Peers []string
	// Discover finds the others in the home network and lets them find this one, by Name.
	Discover bool
	Name     string
	// Listen is this device's own listen address: the devices in Peers are taken to use the same port.
	Listen string
	// Offset is added to this device's score.
	Offset float64
	// Speaking reports that this device speaks, or did a moment ago. Called from any goroutine.
	Speaking func() bool
}

// New makes the group; nil with neither peers nor discovery.
func New(o Options) *Group {
	host, port := "", "8181"
	if h, p, err := net.SplitHostPort(o.Listen); err == nil && p != "" {
		host, port = h, p
	}
	if ip, err := netip.ParseAddr(host); err == nil && ip.IsLoopback() || host == "localhost" {
		o.Discover = false // nobody could reach it
	}
	if len(o.Peers) == 0 && !o.Discover {
		return nil
	}
	id := make([]byte, 8)
	_, _ = rand.Read(id)
	g := &Group{
		id: hex.EncodeToString(id), name: o.Name, peers: o.Peers, auto: o.Discover, port: port, offset: o.Offset, speaks: o.Speaking,
		net: realMDNS{}, after: time.After, poke: make(chan struct{}, 1),
		fixed: map[netip.Addr]string{}, found: map[netip.Addr]found{},
		client: &http.Client{Timeout: Window, Transport: &http.Transport{MaxIdleConnsPerHost: 2, IdleConnTimeout: 10 * time.Minute}},
		addrs:  map[netip.Addr]string{}, heard: map[netip.Addr]arrived{},
	}
	g.hello = g.greet
	return g
}

// greet sends a claim without a word to a device just found. One that does not know this device yet refuses
// it as any stranger's and looks for it at once (lookSoon), instead of half a minute later: until then it
// would refuse the real claims, and both would answer.
func (g *Group) greet(ip netip.Addr, port string) {
	body, err := json.Marshal(Claim{From: g.id})
	if err != nil {
		return
	}
	safego.Go("nearest greeting", func() {
		resp, err := g.client.Post("http://"+net.JoinHostPort(ip.String(), port)+Path, "application/json", bytes.NewReader(body))
		if err == nil {
			_ = resp.Body.Close()
		}
	})
}

// Run keeps the peers' addresses up to date until ctx ends.
func (g *Group) Run(ctx context.Context) error {
	if g.auto {
		done := make(chan struct{})
		safego.Go("nearest discover", func() {
			defer close(done)
			g.discover(ctx)
		})
		defer func() { <-done }() // it takes this device's announcement back
	}
	for {
		wait := resolveEvery
		if !g.resolve(ctx) {
			wait = resolveAgain
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
	}
}

// resolve looks the peers up; false if one was not found.
func (g *Group) resolve(ctx context.Context) bool {
	addrs := map[netip.Addr]string{}
	failed := false
	for _, p := range g.peers {
		host, port, err := net.SplitHostPort(p)
		if err != nil {
			host, port = p, g.port
		}
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		ips, err := net.DefaultResolver.LookupNetIP(rctx, "ip4", host)
		cancel()
		if err != nil {
			failed = true
			slog.Warn("nearest: a device's name was not found", "device", host)
			continue
		}
		for _, ip := range ips {
			addrs[ip.Unmap()] = port
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if failed { // keep what was known: a router that restarts must not split the group
		for ip, port := range g.fixed {
			if _, ok := addrs[ip]; !ok {
				addrs[ip] = port
			}
		}
	}
	g.fixed = addrs
	g.merge()
	return !failed
}

// Claim enters the wake word heard now into a contest. The channel gets one Decision, within Window.
func (g *Group) Claim(word string, rank int, score, mean float64) <-chan Decision {
	mine := Claim{From: g.id, Word: word, Rank: rank, Score: finite(score + g.offset), Mean: finite(mean + g.offset)}
	c := &contest{mine: mine, at: time.Now(), open: true, waiting: map[netip.Addr]bool{}, done: make(chan Decision, 1)}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.last != nil {
		g.settle(g.last, false, "a newer wake word")
	}
	g.last = c
	for ip := range g.addrs {
		c.waiting[ip] = true
	}
	if len(c.waiting) == 0 {
		g.settle(c, true, "nobody else")
	}
	// A claim that came before this device heard the word can end the contest only as lost: whether the
	// other one still waits or already answers is known once it has replied to this device's claim.
	for _, a := range g.heard {
		if c.at.Sub(a.at) < same && a.Word == word && Better(a.Claim, mine) {
			o := a.Claim
			c.best = &o
			g.settle(c, false, "another one heard it better")
			break
		}
	}
	g.tell(c) // also when lost: the other one need not wait any longer
	if c.open {
		time.AfterFunc(Window, func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			g.settle(c, true, "best or only one in time")
		})
	}
	return c.done
}

// Take says that this device answers the wake word whatever the others heard (a ringing timer).
func (g *Group) Take(word string, rank int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.last != nil {
		g.settle(g.last, false, "a newer wake word")
	}
	c := &contest{mine: Claim{From: g.id, Word: word, Rank: rank}, at: time.Now(), open: true, done: make(chan Decision, 1)}
	g.last = c
	g.settle(c, true, "taken")
	g.tell(c)
}

// tell sends c's claim to every peer; under mu.
func (g *Group) tell(c *contest) {
	body, err := json.Marshal(c.mine)
	if err != nil {
		return
	}
	for ip, port := range g.addrs {
		safego.Go("nearest claim", func() {
			r, err := g.post(ip, port, body)
			g.mu.Lock()
			defer g.mu.Unlock()
			switch {
			case err != nil: // off or gone: not waited for
				delete(c.waiting, ip)
				if len(c.waiting) == 0 {
					g.settle(c, true, "the others are not reachable")
				}
			case r.Taken:
				g.settle(c, false, "already answered")
			case r.Claim != nil && r.Claim.Word == c.mine.Word:
				g.weigh(c, ip, *r.Claim)
			case r.Speaking && c.mine.Rank == RankIdle: // while both speak the word still interrupts this one
				g.settle(c, false, "another one is speaking")
			}
		})
	}
}

func (g *Group) post(ip netip.Addr, port string, body []byte) (reply, error) {
	var r reply
	resp, err := g.client.Post("http://"+net.JoinHostPort(ip.String(), port)+Path, "application/json", bytes.NewReader(body))
	if err != nil {
		return r, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, bodyMax))
	if err != nil {
		return r, err
	}
	if resp.StatusCode != http.StatusOK {
		slog.Warn("nearest: a device refused the claim; is this one in its list?", "device", ip.String(), "status", resp.StatusCode)
		return r, io.ErrUnexpectedEOF
	}
	return r, json.Unmarshal(b, &r)
}

// weigh takes the claim o of the peer at ip into c; under mu.
func (g *Group) weigh(c *contest, ip netip.Addr, o Claim) {
	if !c.open || o.Word != c.mine.Word {
		return
	}
	if c.best == nil || Better(o, *c.best) {
		c.best = &o
	}
	delete(c.waiting, ip)
	if Better(o, c.mine) {
		g.settle(c, false, "another one heard it better")
	} else if len(c.waiting) == 0 {
		g.settle(c, true, "heard it best")
	}
}

// settle ends c once; under mu.
func (g *Group) settle(c *contest, won bool, why string) {
	if !c.open {
		return
	}
	c.open, c.won = false, won
	c.done <- Decision{Won: won, Why: why, Mine: c.mine, Best: c.best, Took: time.Since(c.at)}
}

// ServeHTTP takes a peer's claim. Any other address is refused.
func (g *Group) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	ip := ap.Addr().Unmap()
	g.mu.Lock()
	_, known := g.addrs[ip]
	g.mu.Unlock()
	if err != nil || !known {
		g.lookSoon()
		http.Error(w, "unknown device", http.StatusForbidden)
		return
	}
	var c Claim
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, bodyMax)).Decode(&c); err != nil || c.From == "" {
		http.Error(w, "claim", http.StatusBadRequest)
		return
	}
	if c.Word == "" { // a greeting (greet), and this device knows the other one already
		w.WriteHeader(http.StatusNoContent)
		return
	}
	b, _ := json.Marshal(g.took(ip, c))
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}

func (g *Group) took(ip netip.Addr, c Claim) reply {
	g.mu.Lock()
	defer g.mu.Unlock()
	if c.From == g.id {
		return reply{} // this device is in its own list
	}
	now := time.Now()
	g.heard[ip] = arrived{c, now}
	m := g.last
	if m == nil || m.mine.Word != c.Word || now.Sub(m.at) >= same {
		return reply{Speaking: g.speaks != nil && g.speaks()}
	}
	g.weigh(m, ip, c)
	if !m.open && m.won {
		return reply{Taken: true}
	}
	mine := m.mine
	return reply{Claim: &mine}
}

// finite is v, or 0 for what JSON cannot carry (a mean that was not measured).
func finite(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}
