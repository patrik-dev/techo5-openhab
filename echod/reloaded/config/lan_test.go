package config

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestMAURLValid(t *testing.T) {
	ok := []string{
		"http://10.20.30.40:8095", "https://10.0.0.5", "http://192.168.1.2:8095/", "http://172.16.0.9:8095",
		"http://[fd12:3456::1]:8095", "https://ma.local:8095", "http://ma.lan:8095", "http://ma.home.arpa",
		"http://ma:8095", "http://MA.Local:8095",
	}
	for _, s := range ok {
		if err := ValidMAURL(s); err != nil {
			t.Errorf("ValidMAURL(%q) = %v, want ok", s, err)
		}
	}
	bad := []string{
		"", "http://", "8.8.8.8", "http://8.8.8.8:8095", "http://127.0.0.1:8095", "http://localhost:8095", "http://[::1]:8095",
		"http://169.254.1.1", "http://[fe80::1]", "http://224.0.0.1", "http://0.0.0.0", "http://172.32.0.1",
		"http://[2001:db8::1]:8095", "ftp://10.0.0.1", "ws://10.0.0.1", "http://user@10.0.0.1:8095", "http://user:pw@ma:8095",
		"http://10.0.0.1/api", "http://10.0.0.1:8095/x/", "http://10.0.0.1?a=b", "http://10.0.0.1?", "http://10.0.0.1#f",
		"http://example.com", "https://example.com:8095", "http://ma.example.com", "http://.local", "http://ma.", "http://10.0.0.1:0",
		"http://10.0.0.1:99999", "http://10.0.0.1:abc", "mailto:a@b", "http://[::ffff:8.8.8.8]", "http://100.64.0.1",
	}
	for _, s := range bad {
		err := ValidMAURL(s)
		if err == nil {
			t.Errorf("ValidMAURL(%q) = nil, want error", s)
			continue
		}
		if host := strings.TrimPrefix(strings.TrimPrefix(s, "http://"), "https://"); len(host) > 3 && strings.Contains(strings.ToLower(err.Error()), strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(s, "http://"), "https://"))) {
			t.Errorf("error for %q contains the address: %v", s, err)
		}
	}
}

func TestMAURLErrorHasNoAddress(t *testing.T) {
	for _, s := range []string{"http://secret-host.example.com:8095", "http://user:hunter2@10.9.8.7/pfad?x=1", "ftp://10.9.8.7", "http://8.8.4.4:1234"} {
		err := ValidMAURL(s)
		if err == nil {
			t.Fatalf("%q accepted", s)
		}
		for _, frag := range []string{"secret-host", "hunter2", "10.9.8.7", "8.8.4.4", "1234", "pfad"} {
			if strings.Contains(err.Error(), frag) {
				t.Errorf("error %q contains %q", err, frag)
			}
		}
	}
	c := valid()
	c.MusicAssistant.URL = "http://secret-host.example.com:8095"
	err := c.Validate()
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Field != "music_assistant.url" {
		t.Fatalf("Validate = %v", err)
	}
	if strings.Contains(fe.Msg+fe.Text, "secret-host") {
		t.Errorf("FieldError contains the address: %+v", fe)
	}
}

func TestPrivateDialerRefusesPublic(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("no loopback listener")
	}
	defer ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())

	res := func(m map[string][]string) resolver {
		return func(_ context.Context, host string) ([]netip.Addr, error) {
			var out []netip.Addr
			for _, s := range m[host] {
				out = append(out, netip.MustParseAddr(s))
			}
			if out == nil {
				return nil, errors.New("no such host " + host)
			}
			return out, nil
		}
	}
	dial := privateDialer(&net.Dialer{Timeout: time.Second}, res(map[string][]string{
		"pub.example": {"8.8.8.8"},
		"mixed.lan":   {"10.0.0.5", "8.8.8.8"},
		"loop.lan":    {"127.0.0.1"},
		"link.lan":    {"169.254.1.1"},
		"v6pub.lan":   {"2001:db8::1"},
		"mapped.lan":  {"::ffff:8.8.8.8"},
		"empty.lan":   {},
	}))
	for _, addr := range []string{"8.8.8.8:80", "127.0.0.1:" + port, "[::1]:" + port, "169.254.1.1:80", "[fe80::1]:80", "224.0.0.1:80",
		"pub.example:80", "mixed.lan:80", "loop.lan:" + port, "link.lan:80", "v6pub.lan:80", "mapped.lan:80", "unknown.lan:80", "empty.lan:80", "noport"} {
		c, err := dial(context.Background(), "tcp", addr)
		if err == nil {
			_ = c.Close()
			t.Errorf("dial %q succeeded", addr)
			continue
		}
		for _, frag := range []string{"8.8.8.8", "127.0.0.1", "169.254", "pub.example", "mixed.lan"} {
			if strings.Contains(err.Error(), frag) {
				t.Errorf("dial %q: error %q names %q", addr, err, frag)
			}
		}
	}
}

func TestPrivateDialerConnectsPrivate(t *testing.T) {
	// A private literal and a private name are allowed through to the base dialer; a refused
	// connection (nothing listens) is an error that does not name the address.
	called := 0
	base := &net.Dialer{Timeout: 200 * time.Millisecond}
	dial := privateDialer(base, func(_ context.Context, host string) ([]netip.Addr, error) {
		called++
		return []netip.Addr{netip.MustParseAddr("10.255.255.1")}, nil
	})
	for _, addr := range []string{"10.255.255.1:9", "ma.lan:9"} {
		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		_, err := dial(ctx, "tcp", addr)
		cancel()
		if err == nil {
			t.Fatalf("dial %q unexpectedly connected", addr)
		}
		if strings.Contains(err.Error(), "10.255.255.1") {
			t.Errorf("error names the address: %v", err)
		}
		if errors.Is(err, errMARefuse) {
			t.Errorf("private target %q was refused: %v", addr, err)
		}
	}
	if called != 1 {
		t.Errorf("resolver called %d times, want 1 (a literal is not resolved)", called)
	}
	if PrivateDialer(nil) == nil {
		t.Error("PrivateDialer(nil) = nil")
	}
}
