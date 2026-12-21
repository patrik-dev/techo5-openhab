package config

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// Errors of the Music Assistant address. None of them carries the address.
var (
	errMAScheme = errors.New("music assistant address must be http or https")
	errMAParts  = errors.New("music assistant address must be scheme, host and optional port only")
	errMAHost   = errors.New("music assistant address must point into the local network")
	errMAPort   = errors.New("music assistant address has an invalid port")
	errMARefuse = errors.New("music assistant address does not resolve to a local network address")
)

// localSuffixes are the name endings that stand for the local network.
var localSuffixes = []string{".local", ".lan", ".home.arpa"}

// ValidMAURL checks the address of the Music Assistant (P6-R8): http or https, a host and an optional
// port, no user name, path, query or fragment. The host is a private IP literal (RFC 1918 or IPv6
// ULA; loopback, link-local and multicast do not count) or a name without a dot or ending in .local,
// .lan or .home.arpa; whether such a name resolves privately is checked on connecting
// (PrivateDialer). The error never contains the address.
func ValidMAURL(s string) error {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil {
		return errMAParts
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errMAScheme
	}
	if u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" ||
		(u.Path != "" && u.Path != "/") || strings.Contains(u.Host, "@") {
		return errMAParts
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return errMAPort
		}
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return errMAParts
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Zone() != "" || !privateIP(ip) {
			return errMAHost
		}
		return nil
	}
	if !localName(host) {
		return errMAHost
	}
	return nil
}

// localName reports whether a host name stands for the local network by its form.
func localName(host string) bool {
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".") || strings.HasPrefix(host, ".") || strings.Contains(host, "..") {
		return false
	}
	if !strings.Contains(host, ".") {
		return true
	}
	for _, suf := range localSuffixes {
		if strings.HasSuffix(host, suf) && len(host) > len(suf) {
			return true
		}
	}
	return false
}

// privateIP reports whether ip is a private address: RFC 1918 or IPv6 unique local. Loopback,
// link-local, multicast, unspecified and public addresses are not.
func privateIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsValid() && ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.IsMulticast() && !ip.IsUnspecified()
}

// resolver looks up the addresses of a host name.
type resolver func(ctx context.Context, host string) ([]netip.Addr, error)

func systemResolver(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// PrivateDialer returns a dial function (for http.Transport.DialContext) that connects only to
// private addresses: a host name is resolved first, and every address it resolves to must be
// private, otherwise the connection is refused (a name that also points outside is not trusted).
// It connects to the address it checked, not to the name, so the answer cannot change in between.
// base supplies timeouts; nil means a zero net.Dialer. Errors never name the address.
func PrivateDialer(base *net.Dialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return privateDialer(base, systemResolver)
}

func privateDialer(base *net.Dialer, resolve resolver) func(ctx context.Context, network, addr string) (net.Conn, error) {
	if base == nil {
		base = &net.Dialer{}
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, errMAParts
		}
		var ips []netip.Addr
		if ip, err := netip.ParseAddr(host); err == nil {
			ips = []netip.Addr{ip}
		} else {
			ips, err = resolve(ctx, strings.ToLower(host))
			if err != nil {
				return nil, errMARefuse
			}
		}
		if len(ips) == 0 {
			return nil, errMARefuse
		}
		for _, ip := range ips {
			if ip.Zone() != "" || !privateIP(ip) {
				return nil, errMARefuse
			}
		}
		for _, ip := range ips {
			c, err := base.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
			if err == nil {
				return c, nil
			}
			if ctx.Err() != nil {
				break
			}
		}
		// The dial error names the address; say only that it failed.
		return nil, errors.New("music assistant not reachable")
	}
}
