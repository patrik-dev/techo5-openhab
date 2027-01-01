package nearest

import (
	"context"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/libp2p/zeroconf/v2"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// The devices find each other over mDNS: each announces itself as service and looks for the others
// every lookEvery. Nothing is remembered over a restart, and one that is switched off is forgotten.
// A record only says where a device is; whoever is in the network can send one, and the worst it can do
// is to keep this device from answering (see Claim).
const (
	service = "_techo-reloaded._tcp"
	domain  = "local."
	// version is the form of the claims; a device with another one is not one of the others.
	version = "1"

	lookFor     = 3 * time.Second
	lookEvery   = 30 * time.Second
	lookAgain   = 3 * time.Second // the first looks, and while there is no network
	firstLooks  = 3
	pokeGap     = 5 * time.Second // between a look and one asked for by an unknown device's claim
	forgetAfter = 3 * time.Minute // several looks: missing one is ordinary on Wi-Fi

	maxFound   = 16
	maxRecords = 64 // answers of one look
	maxName    = 40 // runes, as the AirPlay name
	recordTTL  = 120
)

// Peer is another device that was found.
type Peer struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

type found struct {
	id, name, port string
	seen           time.Time
}

// record is what a device says of itself.
type record struct {
	id, name string
	port     int
	addrs    []netip.Addr
}

// lan is the home network: the interfaces with a private IPv4 address, and those addresses with their
// networks.
type lan struct {
	ifaces []net.Interface
	nets   []netip.Prefix
}

func (l lan) key() string {
	var b strings.Builder
	for _, n := range l.nets {
		b.WriteString(n.String() + " ")
	}
	return b.String()
}

// reaches reports whether ip is another device of the network.
func (l lan) reaches(ip netip.Addr) bool {
	return ip.IsPrivate() && slices.ContainsFunc(l.nets, func(n netip.Prefix) bool { return n.Contains(ip) }) &&
		!slices.ContainsFunc(l.nets, func(n netip.Prefix) bool { return n.Addr() == ip })
}

// mdns is the network as discover needs it; a test has its own.
type mdns interface {
	lan() lan
	announce(l lan, me record) (stop func(), err error)
	look(ctx context.Context, l lan) ([]record, error)
}

// discover announces this device and keeps the list of the others until ctx ends.
func (g *Group) discover(ctx context.Context) {
	var stop func()
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	announced, seenLAN, warned, looks := "", "", false, 0
	for {
		l := g.net.lan()
		k := l.key()
		if k != seenLAN {
			seenLAN, looks = k, 0
		}
		if k != announced { // also after an announcement that failed
			if stop != nil {
				stop()
				stop, announced = nil, ""
			}
			if k != "" {
				s, err := g.net.announce(l, record{id: g.id, name: g.name, port: g.ownPort()})
				if err == nil {
					stop, announced = s, k
				} else if !warned {
					warned = true
					slog.Warn("nearest: this device could not be announced, trying again", "err", err)
				}
			}
		}
		wait := lookAgain
		if k != "" {
			rs, err := g.net.look(ctx, l)
			if err != nil && ctx.Err() == nil && !warned {
				warned = true
				slog.Warn("nearest: looking for the other devices failed, trying again", "err", err)
			}
			for ip, port := range g.learn(l, rs, time.Now()) {
				g.hello(ip, port)
			}
			if looks++; looks >= firstLooks {
				wait = lookEvery
			}
		}
		looked := time.Now()
		select {
		case <-ctx.Done():
			return
		case <-g.after(wait):
		case <-g.poke:
			select {
			case <-ctx.Done():
				return
			case <-g.after(max(0, pokeGap-time.Since(looked))):
			}
		}
	}
}

// learn takes what a look heard, and forgets who was not heard for long. It returns who is new.
func (g *Group) learn(l lan, rs []record, now time.Time) map[netip.Addr]string {
	g.mu.Lock()
	defer g.mu.Unlock()
	changed, fresh := false, map[netip.Addr]string{}
	for _, r := range rs {
		if r.id == g.id || r.id == "" || r.port < 1 || r.port > 65535 {
			continue
		}
		i := slices.IndexFunc(r.addrs, l.reaches)
		if i < 0 {
			continue
		}
		ip := r.addrs[i]
		_, known := g.found[ip]
		if !known {
			for at, f := range g.found { // the router gave it another address
				if f.id == r.id {
					delete(g.found, at)
				}
			}
			if len(g.found) >= maxFound {
				continue
			}
			changed = true
			fresh[ip] = strconv.Itoa(r.port)
		}
		g.found[ip] = found{id: r.id, name: cleanName(r.name), port: strconv.Itoa(r.port), seen: now}
	}
	for ip, f := range g.found {
		if now.Sub(f.seen) > forgetAfter {
			delete(g.found, ip)
			changed = true
		}
	}
	g.merge()
	if changed {
		names := []string{}
		for _, p := range g.peersFound() {
			names = append(names, p.Name+" ("+p.Address+")")
		}
		slog.Info("nearest: other devices found", "devices", names)
	}
	return fresh
}

// Found is the other devices that were found, by name.
func (g *Group) Found() []Peer {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.peersFound()
}

// Addrs is where the other devices are reached, host:port.
func (g *Group) Addrs() []string {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]string, 0, len(g.addrs))
	for ip, port := range g.addrs {
		out = append(out, net.JoinHostPort(ip.String(), port))
	}
	slices.Sort(out)
	return out
}

// peersFound is Found under mu.
func (g *Group) peersFound() []Peer {
	ps := make([]Peer, 0, len(g.found))
	for ip, f := range g.found {
		ps = append(ps, Peer{Name: f.name, Address: ip.String()})
	}
	slices.SortFunc(ps, func(a, b Peer) int { return strings.Compare(a.Name+"\x00"+a.Address, b.Name+"\x00"+b.Address) })
	return ps
}

// merge makes the addresses to talk to of the configured devices and the found ones; under mu.
func (g *Group) merge() {
	addrs := make(map[netip.Addr]string, len(g.fixed)+len(g.found))
	for ip, f := range g.found {
		addrs[ip] = f.port
	}
	for ip, port := range g.fixed { // what the owner entered wins
		addrs[ip] = port
	}
	g.addrs = addrs
}

func (g *Group) ownPort() int {
	p, _ := strconv.Atoi(g.port)
	return p
}

// lookSoon has the others looked for now rather than at the next look.
func (g *Group) lookSoon() {
	if !g.auto {
		return
	}
	select {
	case g.poke <- struct{}{}:
	default:
	}
}

// cleanName is a name from the network, fit for the log and the page.
func cleanName(s string) string {
	rs := []rune(strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, s)))
	if len(rs) == 0 {
		return "Echo"
	}
	return string(rs[:min(len(rs), maxName)])
}

// text is the TXT record of r, and parse reads one; ok is false for another version or none.
func (r record) text() []string { return []string{"v=" + version, "id=" + r.id, "name=" + r.name} }

func parse(e *zeroconf.ServiceEntry) (r record, ok bool) {
	v := ""
	for _, t := range e.Text {
		switch k, val, _ := strings.Cut(t, "="); k {
		case "v":
			v = val
		case "id":
			r.id = val
		case "name":
			r.name = val
		}
	}
	if v != version || r.id == "" || len(r.id) > 64 {
		return record{}, false
	}
	r.port = e.Port
	for _, a := range e.AddrIPv4 {
		if ip, k := netip.AddrFromSlice(a); k {
			r.addrs = append(r.addrs, ip.Unmap())
		}
	}
	return r, true
}

// realMDNS is mdns on the device's own network.
type realMDNS struct{}

func (realMDNS) lan() lan {
	var l lan
	ifs, err := net.Interfaces()
	if err != nil {
		return l
	}
	for _, ifi := range ifs {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagMulticast == 0 || ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		as, _ := ifi.Addrs()
		has := false
		for _, a := range as {
			if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() && p.Addr().IsPrivate() {
				l.nets = append(l.nets, p)
				has = true
			}
		}
		if has {
			l.ifaces = append(l.ifaces, ifi)
		}
	}
	return l
}

func (realMDNS) announce(l lan, me record) (func(), error) {
	ips := make([]string, 0, len(l.nets))
	for _, n := range l.nets {
		ips = append(ips, n.Addr().String())
	}
	label := "reloaded-" + me.id
	s, err := zeroconf.RegisterProxy(label, service, domain, me.port, label, ips, me.text(), l.ifaces, zeroconf.TTL(recordTTL))
	if err != nil {
		return nil, err
	}
	return s.Shutdown, nil
}

func (realMDNS) look(ctx context.Context, l lan) ([]record, error) {
	ctx, cancel := context.WithTimeout(ctx, lookFor)
	defer cancel()
	entries := make(chan *zeroconf.ServiceEntry, 16)
	done := make(chan []record, 1)
	safego.Go("nearest look", func() {
		var rs []record
		defer func() { done <- rs }()
		for e := range entries { // Browse closes it at the end
			if r, ok := parse(e); ok && len(rs) < maxRecords {
				rs = append(rs, r)
			}
		}
	})
	if err := zeroconf.Browse(ctx, service, domain, entries, zeroconf.SelectIfaces(l.ifaces), zeroconf.SelectIPTraffic(zeroconf.IPv4)); err != nil {
		select { // closed if it failed late, never if it did not start
		case rs := <-done:
			return rs, err
		case <-time.After(time.Second):
			return nil, err
		}
	}
	return <-done, nil
}
