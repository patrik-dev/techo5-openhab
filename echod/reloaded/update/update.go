// Package update looks whether a newer version of reloaded has been published. It only tells: nothing is
// downloaded or installed.
package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"time"
)

const (
	// Page is where the versions are; the address asked names nothing of this device.
	Page   = "https://github.com/patrik-dev/techo5-openhab/releases/latest"
	latest = "https://api.github.com/repos/patrik-dev/techo5-openhab/releases/latest"

	keep    = 12 * time.Hour
	again   = 30 * time.Minute // after a failure
	timeout = 5 * time.Second
)

// Info is the version running and the newest one ("" if it is not known).
type Info struct {
	Current string `json:"current"`
	Latest  string `json:"latest"`
	Newer   bool   `json:"newer"`
	URL     string `json:"url"`
}

// Checker asks GitHub, at most twice a day and only when Check is called.
type Checker struct {
	current string
	url     string
	client  *http.Client
	now     func() time.Time

	mu     sync.Mutex
	latest string
	next   time.Time
}

func New(current string) *Checker {
	return &Checker{current: current, url: latest, client: &http.Client{Timeout: timeout}, now: time.Now}
}

// Check is the newest version, asked for when ask is set and the last answer is old.
func (c *Checker) Check(ctx context.Context, ask bool) Info {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ask && !c.now().Before(c.next) {
		if v, err := c.fetch(ctx); err == nil {
			c.latest, c.next = v, c.now().Add(keep)
		} else {
			c.next = c.now().Add(again)
		}
	}
	return Info{Current: c.current, Latest: c.latest, Newer: Newer(c.latest, c.current), URL: Page}
}

func (c *Checker) fetch(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "techo-reloaded")
	resp, err := c.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", nil // nothing published yet
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("update: status %d", resp.StatusCode)
	}
	var r struct {
		Tag string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&r); err != nil {
		return "", err
	}
	if !version.MatchString(r.Tag) {
		return "", fmt.Errorf("update: no version")
	}
	return r.Tag, nil
}

var version = regexp.MustCompile(`^v?(\d{1,6})\.(\d{1,6})\.(\d{1,6})$`)

// Newer reports whether version a comes after b. A version that is none ("dev") is never older or newer.
func Newer(a, b string) bool {
	x, y := version.FindStringSubmatch(a), version.FindStringSubmatch(b)
	if x == nil || y == nil {
		return false
	}
	for i := 1; i < 4; i++ {
		p, _ := strconv.Atoi(x[i])
		q, _ := strconv.Atoi(y[i])
		if p != q {
			return p > q
		}
	}
	return false
}
