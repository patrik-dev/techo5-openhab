package radio

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/radiobrowser"
)

// testClock is a settable clock for the logo cache.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *testClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// newTestLogos is a cache in a fresh folder under the loopback test policy.
func newTestLogos(t *testing.T, clk *testClock) (*Logos, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "logos")
	var seen []string
	var mu sync.Mutex
	pol := testPolicy(&seen, &mu)
	if clk == nil {
		clk = &testClock{t: time.Now()}
	}
	l, err := newLogos(dir, logoOptions{client: newClient(pol), pol: pol, now: clk.now, timeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return l, dir
}

func encodePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 0x80
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func encodeJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 300, 100))
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func encodeGIF(t *testing.T) []byte {
	t.Helper()
	pal := color.Palette{color.Black, color.White}
	g := &gif.GIF{
		Image: []*image.Paletted{image.NewPaletted(image.Rect(0, 0, 64, 64), pal), image.NewPaletted(image.Rect(0, 0, 64, 64), pal)},
		Delay: []int{10, 10},
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, g); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// serveBytes answers every request with body and counts the requests.
func serveBytes(t *testing.T, body []byte, count *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func countFiles(t *testing.T, dir, ext string) int {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(dir, "*"+ext))
	if err != nil {
		t.Fatal(err)
	}
	return len(m)
}

func TestLogoFormats(t *testing.T) {
	for name, body := range map[string][]byte{"png": encodePNG(t, 64, 32), "jpeg": encodeJPEG(t), "gif": encodeGIF(t)} {
		t.Run(name, func(t *testing.T) {
			l, dir := newTestLogos(t, nil)
			var n atomic.Int32
			srv := serveBytes(t, body, &n)
			b, ok := l.PNG(context.Background(), srv.URL+"/l")
			if !ok {
				t.Fatal("PNG = false")
			}
			cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
			if err != nil || format != "png" || cfg.Width != LogoSize || cfg.Height != LogoSize {
				t.Fatalf("result = %v %q %v, want png %dx%d", cfg, format, err, LogoSize, LogoSize)
			}
			file := filepath.Join(dir, logoKey(srv.URL+"/l")+".png")
			fi, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			if runtime.GOOS != "windows" {
				if p := fi.Mode().Perm(); p != 0o600 {
					t.Errorf("file mode = %o, want 600", p)
				}
				di, _ := os.Stat(dir)
				if p := di.Mode().Perm(); p != 0o700 {
					t.Errorf("dir mode = %o, want 700", p)
				}
			}
		})
	}
}

func TestLogoRefusesOddFormats(t *testing.T) {
	ico := append([]byte{0, 0, 1, 0, 1, 0, 16, 16}, make([]byte, 64)...)
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"></svg>`)
	webp := append([]byte("RIFF\x24\x00\x00\x00WEBPVP8 "), make([]byte, 32)...)
	broken := encodePNG(t, 64, 64)
	broken = broken[:len(broken)/2]
	for name, body := range map[string][]byte{"ico": ico, "svg": svg, "webp": webp, "broken": broken} {
		t.Run(name, func(t *testing.T) {
			l, dir := newTestLogos(t, nil)
			var n atomic.Int32
			srv := serveBytes(t, body, &n)
			if _, ok := l.PNG(context.Background(), srv.URL+"/l"); ok {
				t.Fatal("PNG = true")
			}
			if countFiles(t, dir, ".miss") != 1 || countFiles(t, dir, ".png") != 0 {
				t.Fatalf("want one .miss and no .png in %s", dir)
			}
		})
	}
}

func TestLogoTooBig(t *testing.T) {
	l, _ := newTestLogos(t, nil)
	body := append(encodePNG(t, 8, 8), make([]byte, logoMaxBytes+1)...)[:logoMaxBytes+1]
	var n atomic.Int32
	srv := serveBytes(t, body, &n)
	if _, ok := l.PNG(context.Background(), srv.URL+"/l"); ok {
		t.Fatal("PNG = true for an answer over 256 KB")
	}
}

func TestLogoBombRefusedBeforeDecode(t *testing.T) {
	for _, sz := range [][2]int{{2049, 1}, {1, 4096}, {logoMaxSide + 1, 1}, {1, logoMaxSide + 1}} {
		t.Run(fmt.Sprintf("%dx%d", sz[0], sz[1]), func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "logos")
			var seen []string
			var mu sync.Mutex
			pol := testPolicy(&seen, &mu)
			var decodes atomic.Int32
			l, err := newLogos(dir, logoOptions{client: newClient(pol), pol: pol, decodeHook: func() { decodes.Add(1) }})
			if err != nil {
				t.Fatal(err)
			}
			var n atomic.Int32
			srv := serveBytes(t, encodePNG(t, sz[0], sz[1]), &n)
			if _, ok := l.PNG(context.Background(), srv.URL+"/l"); ok {
				t.Fatal("PNG = true")
			}
			if decodes.Load() != 0 {
				t.Fatalf("decoded %d times", decodes.Load())
			}
		})
	}
	// The largest allowed size is decoded.
	dir := filepath.Join(t.TempDir(), "logos")
	var seen []string
	var mu sync.Mutex
	pol := testPolicy(&seen, &mu)
	var decodes atomic.Int32
	l, _ := newLogos(dir, logoOptions{client: newClient(pol), pol: pol, decodeHook: func() { decodes.Add(1) }})
	var n atomic.Int32
	srv := serveBytes(t, encodePNG(t, logoMaxSide, 1), &n)
	if _, ok := l.PNG(context.Background(), srv.URL+"/l"); !ok || decodes.Load() != 1 {
		t.Fatalf("%dx1: ok=%v decodes=%d", logoMaxSide, ok, decodes.Load())
	}
}

func TestLogoSlowServer(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logos")
	var seen []string
	var mu sync.Mutex
	pol := testPolicy(&seen, &mu)
	l, err := newLogos(dir, logoOptions{client: newClient(pol), pol: pol, timeout: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	head := encodePNG(t, 8, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		for i := 0; ; i++ {
			w.Write(head[i%len(head) : i%len(head)+1])
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(200 * time.Millisecond):
			}
		}
	}))
	defer srv.Close()
	start := time.Now()
	if _, ok := l.PNG(context.Background(), srv.URL+"/l"); ok {
		t.Fatal("PNG = true")
	}
	if d := time.Since(start); d >= time.Second {
		t.Fatalf("PNG took %v", d)
	}
}

func TestLogoNeverDialsLAN(t *testing.T) {
	var dialed []string
	var mu sync.Mutex
	recordAddr := func(a netip.Addr) bool {
		mu.Lock()
		dialed = append(dialed, a.String())
		mu.Unlock()
		return a == netip.MustParseAddr("127.0.0.1") || radiobrowser.PublicAddr(a)
	}
	check := func(t *testing.T) {
		mu.Lock()
		defer mu.Unlock()
		for _, a := range dialed {
			if p := netip.MustParseAddr(a); p.IsPrivate() {
				t.Fatalf("dialed %s", a)
			}
		}
	}
	t.Run("direct", func(t *testing.T) {
		pol := policy{url: radiobrowser.Public, addr: recordAddr}
		l, err := newLogos(filepath.Join(t.TempDir(), "logos"), logoOptions{client: newClient(pol), pol: pol})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := l.PNG(context.Background(), "http://192.168.1.5/l.png"); ok {
			t.Fatal("PNG = true")
		}
		check(t)
		mu.Lock()
		if len(dialed) != 0 {
			t.Errorf("dialed %v, want nothing", dialed)
		}
		mu.Unlock()
	})
	t.Run("redirect", func(t *testing.T) {
		// The first address is the loopback test server (let through for the test); the redirect
		// into the LAN is held to radiobrowser.Public.
		pol := policy{url: func(raw string) bool {
			if strings.HasPrefix(raw, "http://127.0.0.1:") {
				return true
			}
			return radiobrowser.Public(raw)
		}, addr: recordAddr}
		l, err := newLogos(filepath.Join(t.TempDir(), "logos"), logoOptions{client: newClient(pol), pol: pol})
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://10.1.2.3/l.png", http.StatusFound)
		}))
		defer srv.Close()
		if _, ok := l.PNG(context.Background(), srv.URL+"/l"); ok {
			t.Fatal("PNG = true")
		}
		check(t)
	})
}

func TestLogoMissRetriedAfter24h(t *testing.T) {
	clk := &testClock{t: time.Now()}
	l, _ := newTestLogos(t, clk)
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		http.NotFound(w, r)
	}))
	defer srv.Close()
	u := srv.URL + "/l"
	if _, ok := l.PNG(context.Background(), u); ok || n.Load() != 1 {
		t.Fatalf("first: ok=%v requests=%d", ok, n.Load())
	}
	if _, ok := l.PNG(context.Background(), u); ok || n.Load() != 1 {
		t.Fatalf("second: ok=%v requests=%d, want no new request", ok, n.Load())
	}
	if _, ok := l.Get(u); ok || n.Load() != 1 {
		t.Fatalf("Get: ok=%v requests=%d, want no new request", ok, n.Load())
	}
	clk.add(logoRetry - time.Minute)
	if _, ok := l.PNG(context.Background(), u); ok || n.Load() != 1 {
		t.Fatalf("before a day: requests=%d", n.Load())
	}
	clk.add(time.Minute)
	if _, ok := l.PNG(context.Background(), u); ok || n.Load() != 2 {
		t.Fatalf("after a day: requests=%d, want 2", n.Load())
	}
}

func TestLogoGetDoesNotBlockAndFetchesOnce(t *testing.T) {
	l, _ := newTestLogos(t, nil)
	var n atomic.Int32
	body := encodePNG(t, 32, 32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		time.Sleep(200 * time.Millisecond)
		w.Write(body)
	}))
	defer srv.Close()
	u := srv.URL + "/l"
	var wg sync.WaitGroup
	var slow, hits atomic.Int32
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			start := time.Now()
			_, ok := l.Get(u)
			if time.Since(start) >= 50*time.Millisecond {
				slow.Add(1)
			}
			if ok {
				hits.Add(1)
			}
		}()
	}
	// PNG joins the fetch already under way.
	if _, ok := l.PNG(context.Background(), u); !ok {
		t.Fatal("PNG = false")
	}
	wg.Wait()
	if slow.Load() != 0 || hits.Load() != 0 {
		t.Fatalf("slow=%d hits=%d, want 0 and 0", slow.Load(), hits.Load())
	}
	select {
	case <-l.Ready():
	case <-time.After(2 * time.Second):
		t.Fatal("Ready not signaled")
	}
	img, ok := l.Get(u)
	if !ok || img.Bounds().Dx() != LogoSize || img.Bounds().Dy() != LogoSize {
		t.Fatalf("Get after Ready = %v", ok)
	}
	if n.Load() != 1 {
		t.Fatalf("requests = %d, want 1", n.Load())
	}
}

// fillCache fetches 200 logos and dates their files a day back, the first oldest.
func fillCache(t *testing.T, l *Logos, dir, base string) {
	t.Helper()
	for i := 0; i < logoKeep; i++ {
		if _, ok := l.PNG(context.Background(), fmt.Sprintf("%s/l/%d", base, i)); !ok {
			t.Fatalf("logo %d not fetched", i)
		}
	}
	old := time.Now().Add(-24 * time.Hour)
	for i := 0; i < logoKeep; i++ {
		ts := old.Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(filepath.Join(dir, logoKey(fmt.Sprintf("%s/l/%d", base, i))+".png"), ts, ts); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLogoCacheBounded(t *testing.T) {
	l, dir := newTestLogos(t, nil)
	var n atomic.Int32
	srv := serveBytes(t, encodePNG(t, 8, 8), &n)
	fillCache(t, l, dir, srv.URL)
	if _, ok := l.PNG(context.Background(), srv.URL+"/l/new"); !ok {
		t.Fatal("logo 201 not fetched")
	}
	if c := countFiles(t, dir, ".png"); c != logoKeep {
		t.Fatalf("files = %d, want %d", c, logoKeep)
	}
	if _, err := os.Stat(filepath.Join(dir, logoKey(srv.URL+"/l/0")+".png")); !os.IsNotExist(err) {
		t.Fatalf("oldest file still there: %v", err)
	}
}

func TestLogoUseKeepsFileFresh(t *testing.T) {
	clk := &testClock{t: time.Now()}
	l, dir := newTestLogos(t, clk)
	var n atomic.Int32
	srv := serveBytes(t, encodePNG(t, 8, 8), &n)
	fillCache(t, l, dir, srv.URL)
	clk.add(2 * time.Hour)
	if _, ok := l.Get(srv.URL + "/l/0"); !ok {
		t.Fatal("Get of a cached logo = false")
	}
	if _, ok := l.PNG(context.Background(), srv.URL+"/l/new"); !ok {
		t.Fatal("logo 201 not fetched")
	}
	if _, err := os.Stat(filepath.Join(dir, logoKey(srv.URL+"/l/0")+".png")); err != nil {
		t.Fatalf("used logo evicted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, logoKey(srv.URL+"/l/1")+".png")); !os.IsNotExist(err) {
		t.Fatalf("least recently used logo still there: %v", err)
	}
}

func TestLogoSurvivesRestart(t *testing.T) {
	l, dir := newTestLogos(t, nil)
	var n atomic.Int32
	srv := serveBytes(t, encodePNG(t, 40, 40), &n)
	u := srv.URL + "/l"
	if _, ok := l.PNG(context.Background(), u); !ok {
		t.Fatal("PNG = false")
	}
	var seen []string
	var mu sync.Mutex
	pol := testPolicy(&seen, &mu)
	l2, err := newLogos(dir, logoOptions{client: newClient(pol), pol: pol})
	if err != nil {
		t.Fatal(err)
	}
	img, ok := l2.Get(u)
	if !ok || img.Bounds().Dx() != LogoSize {
		t.Fatal("Get after restart = false")
	}
	if b, ok := l2.PNG(context.Background(), u); !ok || len(b) == 0 {
		t.Fatal("PNG after restart = false")
	}
	if n.Load() != 1 {
		t.Fatalf("requests = %d, want 1", n.Load())
	}
}

func TestLogoEmptyAddress(t *testing.T) {
	l, dir := newTestLogos(t, nil)
	if _, ok := l.Get(""); ok {
		t.Fatal("Get(\"\") = true")
	}
	if _, ok := l.PNG(context.Background(), ""); ok {
		t.Fatal("PNG(\"\") = true")
	}
	if c := countFiles(t, dir, ""); c != 0 {
		t.Fatalf("files = %d, want none", c)
	}
}

// Touch marks a logo shown from a copy in memory elsewhere as used, as a Get does: page searches
// filling the folder do not trim it.
func TestLogoTouchKeepsFileFresh(t *testing.T) {
	clk := &testClock{t: time.Now()}
	l, dir := newTestLogos(t, clk)
	var n atomic.Int32
	srv := serveBytes(t, encodePNG(t, 8, 8), &n)
	fillCache(t, l, dir, srv.URL)
	clk.add(2 * time.Hour)
	l.Touch(srv.URL + "/l/0")
	l.Touch("") // nothing
	if _, ok := l.PNG(context.Background(), srv.URL+"/l/new"); !ok {
		t.Fatal("logo 201 not fetched")
	}
	if _, err := os.Stat(filepath.Join(dir, logoKey(srv.URL+"/l/0")+".png")); err != nil {
		t.Fatalf("touched logo evicted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, logoKey(srv.URL+"/l/1")+".png")); !os.IsNotExist(err) {
		t.Fatalf("least recently used logo still there: %v", err)
	}
	if got := n.Load(); got != logoKeep+1 {
		t.Errorf("requests = %d: Touch fetched", got)
	}
}
