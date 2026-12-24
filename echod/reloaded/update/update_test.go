package update

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"v0.13.0", "v0.12.9", true}, {"v0.12.10", "v0.12.9", true}, {"v1.0.0", "v0.99.99", true}, {"v0.12.1", "v0.12.1", false},
		{"v0.12.0", "v0.12.1", false}, {"v0.13.0", "dev", false}, {"", "v0.1.0", false}, {"v0.13.0-rc1", "v0.12.0", false},
		{"v0.14.0", "v0.14.0-dev", true}, {"v0.14.1", "v0.14.0-dev", true}, {"v0.13.1", "v0.14.0-dev", false}} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %t", c.a, c.b, got)
		}
	}
}

func TestCheckAsksSeldom(t *testing.T) {
	asked, code, tag := 0, 200, "v0.13.0"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if r.Header.Get("User-Agent") != "techo-reloaded" || r.URL.RawQuery != "" {
			t.Errorf("request %v", r.Header)
		}
		w.WriteHeader(code)
		fmt.Fprintf(w, `{"tag_name":%q}`, tag)
	}))
	defer s.Close()
	now := time.Now()
	c := New("v0.12.0")
	c.url, c.now = s.URL, func() time.Time { return now }
	ctx := context.Background()
	if i := c.Check(ctx, false); asked != 0 || i.Newer || i.Current != "v0.12.0" {
		t.Errorf("switched off: %d %+v", asked, i)
	}
	for range 3 {
		if i := c.Check(ctx, true); !i.Newer || i.Latest != "v0.13.0" {
			t.Errorf("%+v", i)
		}
	}
	if asked != 1 {
		t.Errorf("asked %d times", asked)
	}
	now, code = now.Add(keep+time.Second), 500
	if i := c.Check(ctx, true); i.Latest != "v0.13.0" || asked != 2 {
		t.Errorf("a failure lost the answer: %+v %d", i, asked)
	}
	c.Check(ctx, true)
	if asked != 2 {
		t.Error("asked again at once after a failure")
	}
	now, code, tag = now.Add(again+time.Second), 200, "<b>x"
	if i := c.Check(ctx, true); i.Latest != "v0.13.0" {
		t.Errorf("%+v", i)
	}
}

func TestFits(t *testing.T) {
	for _, c := range []struct {
		latest, current string
		want            bool
	}{{"v0.14.0", "v0.13.1", true}, {"v0.14.0", "dev", true}, {"v0.14.0", "v0.14.0-dev", true}, {"v0.13.1", "v0.14.0-dev", false},
		{"v0.14.0", "v0.14.0", false}, {"", "dev", false}} {
		if got := Fits(c.latest, c.current); got != c.want {
			t.Errorf("Fits(%q, %q) = %t", c.latest, c.current, got)
		}
	}
}
