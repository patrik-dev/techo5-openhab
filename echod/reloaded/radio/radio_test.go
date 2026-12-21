package radio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/radiobrowser"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
)

// fakeClock records the pauses between reconnects and returns at once. With step, every Now is
// step later than the one before.
type fakeClock struct {
	mu     sync.Mutex
	sleeps []time.Duration
	step   time.Duration
	now    time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.now.IsZero() {
		c.now = time.Unix(1000, 0)
	}
	c.now = c.now.Add(c.step)
	return c.now
}
func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	c.sleeps = append(c.sleeps, d)
	c.mu.Unlock()
	return ctx.Err()
}

// fakeProc is a decoder process: it copies stdin to stdout (as "PCM") or, without stdin, writes
// silence until it is stopped.
type fakeProc struct {
	args       []string
	ignoreTerm bool
	// politeTerm: like ffmpeg, TERM is noticed only between writes, so a decoder blocked on a full
	// pipe that nobody reads does not end.
	politeTerm bool
	termReq    atomic.Bool
	terms      atomic.Int32
	kills      atomic.Int32
	exited     chan struct{}
	once       sync.Once
	outW       *io.PipeWriter
	inR        *io.PipeReader
}

func (p *fakeProc) exit() {
	p.once.Do(func() {
		_ = p.outW.Close()
		if p.inR != nil {
			_ = p.inR.CloseWithError(io.ErrClosedPipe)
		}
		close(p.exited)
	})
}

func (p *fakeProc) Terminate() error {
	p.terms.Add(1)
	p.termReq.Store(true)
	if !p.ignoreTerm && !p.politeTerm {
		p.exit()
	}
	return nil
}
func (p *fakeProc) Kill() error             { p.kills.Add(1); p.exit(); return nil }
func (p *fakeProc) Exited() <-chan struct{} { return p.exited }

type fakeStarter struct {
	mu         sync.Mutex
	procs      []*fakeProc
	ignoreTerm bool
	politeTerm bool
}

// start fakes ffmpeg: it copies stdin to stdout as "PCM". It ends when its input ends, after its
// last write went through (a stuck one, ignoreTerm, does not); a polite one notices TERM only after
// a write went through, as ffmpeg blocked on a full pipe does.
func (f *fakeStarter) start(args []string) (*decoder, error) {
	outR, outW := io.Pipe()
	inR, inW := io.Pipe()
	p := &fakeProc{args: args, ignoreTerm: f.ignoreTerm, politeTerm: f.politeTerm, exited: make(chan struct{}), outW: outW, inR: inR}
	d := &decoder{stdin: inW, stdout: outR, p: p, errs: func() string { return "" }}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := inR.Read(buf)
			if n > 0 {
				if _, werr := outW.Write(buf[:n]); werr != nil {
					return
				}
				if p.politeTerm && p.termReq.Load() {
					p.exit()
					return
				}
			}
			if err != nil {
				if !p.ignoreTerm {
					p.exit()
				}
				return
			}
		}
	}()
	f.mu.Lock()
	f.procs = append(f.procs, p)
	f.mu.Unlock()
	return d, nil
}

func (f *fakeStarter) all() []*fakeProc {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*fakeProc(nil), f.procs...)
}

// pcmSink counts samples.
type pcmSink struct {
	samples atomic.Int64
	flushes atomic.Int32
}

func (s *pcmSink) WritePCM(p []int16) error { s.samples.Add(int64(len(p))); return nil }
func (s *pcmSink) Flush()                   { s.flushes.Add(1) }

// testPolicy lets the test server on 127.0.0.1 through and holds everything else to the real rule.
// seen records every address a connection was attempted to.
func testPolicy(seen *[]string, mu *sync.Mutex) policy {
	return policy{
		url: func(raw string) bool {
			u, err := url.Parse(raw)
			if err == nil && u.Hostname() == "127.0.0.1" {
				return true
			}
			return radiobrowser.Public(raw)
		},
		addr: func(a netip.Addr) bool {
			mu.Lock()
			*seen = append(*seen, a.String())
			mu.Unlock()
			return a == netip.MustParseAddr("127.0.0.1") || radiobrowser.PublicAddr(a)
		},
	}
}

func newTestSource(st Station, f *fakeStarter, clk *fakeClock, seen *[]string, mu *sync.Mutex) *source {
	pol := testPolicy(seen, mu)
	return newSource(st, options{client: newClient(pol), pol: pol, start: f.start, clk: clk,
		termWait: 200 * time.Millisecond, stall: 5 * time.Second, reload: 10 * time.Millisecond})
}

func TestRejectsLANRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://192.168.1.5/", http.StatusFound)
	}))
	defer srv.Close()
	var seen []string
	var mu sync.Mutex
	f := &fakeStarter{}
	clk := &fakeClock{}
	src := newTestSource(Station{Name: "X", URL: srv.URL + "/live"}, f, clk, &seen, &mu)
	err := src.Run(context.Background(), &pcmSink{}, func(music.Track) {})
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("err = %v, want ErrUnreachable", err)
	}
	if strings.Contains(err.Error(), "192.168") || strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("error names an address: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, a := range seen {
		if a == "192.168.1.5" {
			t.Fatal("the LAN target was dialed")
		}
	}
	if len(f.all()) != 0 || len(clk.sleeps) != 0 {
		t.Fatalf("decoder started %d times, %d retries; want none", len(f.all()), len(clk.sleeps))
	}
}

func TestDialRejectsPrivateAddress(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("server reached")
	}))
	defer srv.Close()
	// The address rule alone, with any URL allowed: 127.0.0.1 must not be dialed.
	c := newClient(policy{url: func(string) bool { return true }, addr: radiobrowser.PublicAddr})
	_, err := c.Get(srv.URL)
	if !errors.Is(err, errNotPublic) {
		t.Fatalf("err = %v, want errNotPublic", err)
	}
}

func TestHTMLIsNotAudio(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<html><body>Login</body></html>")
	}))
	defer srv.Close()
	var seen []string
	var mu sync.Mutex
	f := &fakeStarter{}
	clk := &fakeClock{}
	src := newTestSource(Station{Name: "X", URL: srv.URL}, f, clk, &seen, &mu)
	err := src.Run(context.Background(), &pcmSink{}, func(music.Track) {})
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("err = %v, want ErrUnreachable", err)
	}
	if len(f.all()) != 0 || len(clk.sleeps) != 0 {
		t.Fatalf("decoder started %d times, %d retries; want none", len(f.all()), len(clk.sleeps))
	}
}

func TestReconnectBounded(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("Icy-MetaData") != "1" || !strings.HasPrefix(r.Header.Get("User-Agent"), "techo-reloaded/") {
			t.Errorf("headers: %v", r.Header)
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Header().Set("icy-metaint", "16")
		_, _ = w.Write([]byte("0123456789abcdef"))
		_, _ = w.Write(metaBlock("StreamTitle='Band - Lied';"))
		_, _ = w.Write(make([]byte, 4000))
		// and then the stream breaks off
	}))
	defer srv.Close()
	var seen []string
	var mu sync.Mutex
	f := &fakeStarter{}
	clk := &fakeClock{}
	sink := &pcmSink{}
	var tracks []music.Track
	var tmu sync.Mutex
	src := newTestSource(Station{Name: "Testfunk", URL: srv.URL}, f, clk, &seen, &mu)
	err := src.Run(context.Background(), sink, func(tr music.Track) { tmu.Lock(); tracks = append(tracks, tr); tmu.Unlock() })
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("err = %v, want ErrUnreachable", err)
	}
	if n := hits.Load(); n != 4 {
		t.Fatalf("%d connections, want 4 (1 + 3 reconnects)", n)
	}
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}
	if fmt.Sprint(clk.sleeps) != fmt.Sprint(want) {
		t.Fatalf("pauses %v, want %v", clk.sleeps, want)
	}
	if sink.samples.Load() == 0 {
		t.Fatal("no audio reached the sink")
	}
	for _, p := range f.all() {
		select {
		case <-p.exited:
		default:
			t.Fatal("a decoder is still running")
		}
		if len(p.args) == 0 || !strings.Contains(strings.Join(p.args, " "), "-protocol_whitelist pipe -i pipe:0") {
			t.Fatalf("args %q", p.args)
		}
	}
	tmu.Lock()
	defer tmu.Unlock()
	if len(tracks) < 2 || tracks[0] != (music.Track{Source: "radio", Station: "Testfunk"}) {
		t.Fatalf("tracks %+v", tracks)
	}
	if tracks[1] != (music.Track{Source: "radio", Station: "Testfunk", Artist: "Band", Title: "Lied"}) {
		t.Fatalf("title track %+v", tracks[1])
	}
}

// liveServer streams audio until the client goes away; done is closed when the handler returned.
func liveServer(t *testing.T) (*httptest.Server, chan struct{}) {
	done := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer once.Do(func() { close(done) })
		w.Header().Set("Content-Type", "audio/aac")
		buf := make([]byte, 1000)
		for {
			if _, err := w.Write(buf); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv, done
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func runUntilAudio(t *testing.T, src *source, sink *pcmSink) (cancel func(), done chan error) {
	ctx, cancel := context.WithCancel(context.Background())
	done = make(chan error, 1)
	go func() { done <- src.Run(ctx, sink, func(music.Track) {}) }()
	waitFor(t, "audio", func() bool { return sink.samples.Load() > 0 })
	return cancel, done
}

func TestDecoderKilledOnStop(t *testing.T) {
	for _, ignore := range []bool{false, true} {
		srv, handlerDone := liveServer(t)
		var seen []string
		var mu sync.Mutex
		f := &fakeStarter{ignoreTerm: ignore}
		src := newTestSource(Station{Name: "X", URL: srv.URL}, f, &fakeClock{}, &seen, &mu)
		sink := &pcmSink{}
		cancel, done := runUntilAudio(t, src, sink)
		start := time.Now()
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("Run after cancel: %v, want nil", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Run did not return after cancel")
		}
		if ignore && time.Since(start) < 200*time.Millisecond {
			t.Fatal("killed before the TERM wait was up")
		}
		ps := f.all()
		if len(ps) != 1 {
			t.Fatalf("%d decoders started, want 1", len(ps))
		}
		p := ps[0]
		if p.terms.Load() != 1 {
			t.Fatalf("TERM sent %d times, want 1", p.terms.Load())
		}
		if ignore != (p.kills.Load() == 1) {
			t.Fatalf("ignoreTerm=%v: KILL sent %d times", ignore, p.kills.Load())
		}
		select {
		case <-p.exited:
		default:
			t.Fatal("decoder not waited for")
		}
		select {
		case <-handlerDone:
		case <-time.After(2 * time.Second):
			t.Fatal("the station connection was left open")
		}
	}
}

// ctxSink fails once its context ends, as the player's guard does, and is slow (real-time pace).
type ctxSink struct {
	ctx context.Context
	pcmSink
}

func (s *ctxSink) WritePCM(p []int16) error {
	time.Sleep(20 * time.Millisecond)
	if err := s.ctx.Err(); err != nil {
		return err
	}
	return s.pcmSink.WritePCM(p)
}

func TestStopDrainsDecoder(t *testing.T) {
	var seen []string
	var mu sync.Mutex
	srv, _ := liveServer(t)
	f := &fakeStarter{politeTerm: true}
	src := newTestSource(Station{Name: "X", URL: srv.URL}, f, &fakeClock{}, &seen, &mu)
	src.termWait = 2 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	sink := &ctxSink{ctx: ctx}
	done := make(chan error, 1)
	go func() { done <- src.Run(ctx, sink, func(music.Track) {}) }()
	waitFor(t, "audio", func() bool { return sink.samples.Load() > 0 })
	time.Sleep(100 * time.Millisecond) // the decoder's pipe fills up
	start := time.Now()
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if el := time.Since(start); el > time.Second {
		t.Fatalf("Run took %v after cancel: the decoder was not drained", el)
	}
	if k := f.all()[0].kills.Load(); k != 0 {
		t.Fatalf("killed %d times; TERM should have sufficed", k)
	}
}

func TestPauseResume(t *testing.T) {
	srv, _ := liveServer(t)
	var seen []string
	var mu sync.Mutex
	f := &fakeStarter{}
	clk := &fakeClock{}
	src := newTestSource(Station{Name: "X", URL: srv.URL}, f, clk, &seen, &mu)
	sink := &pcmSink{}
	cancel, done := runUntilAudio(t, src, sink)
	defer cancel()
	if err := src.Pause(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "decoder stopped", func() bool {
		select {
		case <-f.all()[0].exited:
			return true
		default:
			return false
		}
	})
	waitFor(t, "flush on pause", func() bool { return sink.flushes.Load() > 0 })
	if err := src.Next(); !errors.Is(err, music.ErrUnsupported) {
		t.Fatalf("Next = %v", err)
	}
	before := sink.samples.Load()
	if err := src.Resume(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "audio again", func() bool { return sink.samples.Load() > before && len(f.all()) == 2 })
	if len(clk.sleeps) != 0 {
		t.Fatalf("pause counted as a failure: %v", clk.sleeps)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// hlsServer serves fixed files and a live playlist that moves on with every load; it counts hits.
type hlsServer struct {
	*httptest.Server
	mu    sync.Mutex
	files map[string]string // path -> body (segments are their own path's name)
	live  []string          // successive loads of /live.m3u8 (the last one repeats)
	loads int
	hits  map[string]int
}

func newHLSServer(t *testing.T, files map[string]string, live []string) *hlsServer {
	h := &hlsServer{files: files, live: live, hits: map[string]int{}}
	h.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.hits[r.URL.Path]++
		if r.Header.Get("Icy-MetaData") != "" && strings.HasSuffix(r.URL.Path, ".ts") {
			t.Errorf("segment asked with Icy-MetaData")
		}
		switch {
		case r.URL.Path == "/live.m3u8":
			i := min(h.loads, len(h.live)-1)
			h.loads++
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, h.live[i])
		case r.URL.Path == "/redirect.ts":
			http.Redirect(w, r, "http://192.168.1.5/seg.ts", http.StatusFound)
		default:
			body, ok := h.files[r.URL.Path]
			if !ok {
				if strings.HasSuffix(r.URL.Path, ".ts") {
					body = r.URL.Path
				} else {
					http.NotFound(w, r)
					return
				}
			}
			if strings.Contains(r.URL.Path, "m3u8") || strings.HasPrefix(body, "#EXTM3U") {
				w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			} else {
				w.Header().Set("Content-Type", "video/mp2t")
			}
			fmt.Fprint(w, body)
		}
	}))
	t.Cleanup(h.Close)
	return h
}

func (h *hlsServer) hitsOf(p string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.hits[p]
}

func media(seq int, end bool, segs ...string) string {
	out := fmt.Sprintf("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:%d\n", seq)
	for _, sg := range segs {
		out += "#EXTINF:1.0,\n" + sg + "\n"
	}
	if end {
		out += "#EXT-X-ENDLIST\n"
	}
	return out
}

func TestHLSLiveReloadDedupes(t *testing.T) {
	h := newHLSServer(t, nil, []string{
		media(10, false, "a.ts", "b.ts", "c.ts", "d.ts"),
		media(11, false, "b.ts", "c.ts", "d.ts", "e.ts"),
		media(11, false, "b.ts", "c.ts", "d.ts", "e.ts"), // nothing new
		media(13, true, "d.ts", "e.ts", "f.ts"),
	})
	var seen []string
	var mu sync.Mutex
	src := newTestSource(Station{Name: "L", URL: h.URL + "/live.m3u8", HLS: true}, &fakeStarter{}, &fakeClock{}, &seen, &mu)
	in, err := src.open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(in.body)
	in.body.Close()
	if err != nil {
		t.Fatal(err)
	}
	// A live start begins 3 segments before the end: b, c, d; then e and f, each once.
	if string(got) != "/b.ts/c.ts/d.ts/e.ts/f.ts" {
		t.Fatalf("fed %q", got)
	}
	for _, p := range []string{"/b.ts", "/c.ts", "/d.ts", "/e.ts", "/f.ts"} {
		if n := h.hitsOf(p); n != 1 {
			t.Errorf("%s fetched %d times", p, n)
		}
	}
	if h.hitsOf("/a.ts") != 0 {
		t.Error("segment before the live start fetched")
	}
}

func TestHLSMissingSegmentSkipped(t *testing.T) {
	h := newHLSServer(t, map[string]string{"/gone.ts": ""}, []string{
		media(0, false, "a.ts", "missing.m3u8x", "c.ts"),
		media(1, true, "missing.m3u8x", "c.ts", "d.ts"),
	})
	var seen []string
	var mu sync.Mutex
	src := newTestSource(Station{Name: "L", URL: h.URL + "/live.m3u8", HLS: true}, &fakeStarter{}, &fakeClock{}, &seen, &mu)
	in, err := src.open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(in.body)
	in.body.Close()
	if err != nil || string(got) != "/a.ts/c.ts/d.ts" {
		t.Fatalf("fed %q, %v", got, err)
	}
}

func TestHLSMasterVariantAndPlays(t *testing.T) {
	master := "#EXTM3U\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=32000,CODECS=\"mp4a.40.5\"\nlow.m3u8\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=800000,CODECS=\"avc1.4d401f,mp4a.40.2\"\nvideo.m3u8\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=128000,CODECS=\"mp4a.40.2\"\nhigh.m3u8\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=96000,CODECS=\"mp4a.40.2\"\nmid/index.m3u8\n"
	h := newHLSServer(t, map[string]string{
		"/master":         master, // HLS behind an address without .m3u8, told by its content
		"/mid/index.m3u8": media(0, true, "s1.ts", "s2.ts"),
		"/low.m3u8":       media(0, true, "x.ts"),
		"/high.m3u8":      media(0, true, "x.ts"),
		"/video.m3u8":     media(0, true, "x.ts"),
	}, nil)
	var seen []string
	var mu sync.Mutex
	f := &fakeStarter{}
	src := newTestSource(Station{Name: "M", URL: h.URL + "/master"}, f, &fakeClock{}, &seen, &mu)
	sink := &pcmSink{}
	cancel, done := runUntilAudio(t, src, sink)
	cancel()
	<-done
	if h.hitsOf("/mid/s1.ts") == 0 || h.hitsOf("/low.m3u8")+h.hitsOf("/high.m3u8")+h.hitsOf("/video.m3u8") != 0 {
		t.Fatalf("wrong variant: %v", h.hits)
	}
	args := strings.Join(f.all()[0].args, " ")
	want := "-hide_banner -nostats -loglevel error -protocol_whitelist pipe -i pipe:0 -vn -ac 2 -ar 48000 -f s16le pipe:1"
	if args != want {
		t.Fatalf("args\n%s\nwant\n%s", args, want)
	}

	if v := chooseVariant([]variant{{uri: "a", bandwidth: 32000, audio: true}, {uri: "b", bandwidth: 48000, audio: true}}); v.uri != "a" {
		t.Fatalf("none >= 64k: got %q, want the first", v.uri)
	}
}

func TestHLSRefusals(t *testing.T) {
	cases := map[string]string{
		"lan segment": media(0, false, "ok.ts", "http://192.168.1.5/seg.ts"),
		"fmp4":        "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXT-X-MAP:URI=\"init.mp4\"\n#EXTINF:1,\na.m4s\n",
		"encrypted":   "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXT-X-KEY:METHOD=AES-128,URI=\"k\"\n#EXTINF:1,\na.ts\n",
		"lan variant": "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=96000\nhttp://10.1.2.3/v.m3u8\n",
	}
	for name, pl := range cases {
		h := newHLSServer(t, map[string]string{"/p.m3u8": pl}, nil)
		var seen []string
		var mu sync.Mutex
		f := &fakeStarter{}
		clk := &fakeClock{}
		src := newTestSource(Station{Name: "R", URL: h.URL + "/p.m3u8", HLS: true}, f, clk, &seen, &mu)
		err := src.Run(context.Background(), &pcmSink{}, func(music.Track) {})
		if !errors.Is(err, ErrUnreachable) {
			t.Fatalf("%s: err = %v", name, err)
		}
		if len(f.all()) != 0 || len(clk.sleeps) != 0 || h.hitsOf("/ok.ts") != 0 {
			t.Fatalf("%s: decoder %d, retries %d, fetched first segment %d", name, len(f.all()), len(clk.sleeps), h.hitsOf("/ok.ts"))
		}
		mu.Lock()
		for _, a := range seen {
			if a != "127.0.0.1" {
				t.Fatalf("%s: dialed %s", name, a)
			}
		}
		mu.Unlock()
	}
	// METHOD=NONE is no encryption.
	if _, pl, err := parsePlaylist(mustURL("http://x.example/p.m3u8"), "#EXTM3U\n#EXT-X-KEY:METHOD=NONE\n#EXTINF:1,\na.ts\n", func(string) bool { return true }); err != nil || len(pl.segs) != 1 {
		t.Fatalf("METHOD=NONE: %v", err)
	}
}

func mustURL(s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil {
		panic(err)
	}
	return u
}

func TestHLSSegmentRedirectToLAN(t *testing.T) {
	h := newHLSServer(t, map[string]string{"/p.m3u8": media(0, false, "redirect.ts")}, nil)
	var seen []string
	var mu sync.Mutex
	f := &fakeStarter{}
	clk := &fakeClock{}
	src := newTestSource(Station{Name: "R", URL: h.URL + "/p.m3u8", HLS: true}, f, clk, &seen, &mu)
	err := src.Run(context.Background(), &pcmSink{}, func(music.Track) {})
	if !errors.Is(err, ErrUnreachable) || len(clk.sleeps) != 0 {
		t.Fatalf("err = %v, retries %v; want ErrUnreachable at once", err, clk.sleeps)
	}
	if strings.Contains(err.Error(), "192.168") {
		t.Fatalf("error names the address: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, a := range seen {
		if a == "192.168.1.5" {
			t.Fatal("LAN target dialed")
		}
	}
}

func TestStableStreamResetsCount(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) > 6 {
			http.NotFound(w, r) // ends the test: a final answer
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(make([]byte, 4000))
	}))
	defer srv.Close()
	var seen []string
	var mu sync.Mutex
	clk := &fakeClock{step: 61 * time.Second} // every connection "lasts" over a minute
	src := newTestSource(Station{Name: "S", URL: srv.URL}, &fakeStarter{}, clk, &seen, &mu)
	err := src.Run(context.Background(), &pcmSink{}, func(music.Track) {})
	if !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("err = %v", err)
	}
	if len(clk.sleeps) != 6 {
		t.Fatalf("pauses %v, want 6", clk.sleeps)
	}
	for _, d := range clk.sleeps {
		if d != time.Second {
			t.Fatalf("pauses %v, want 1 s each (count reset)", clk.sleeps)
		}
	}
}

// failSink refuses audio, as an output that broke would.
type failSink struct{ pcmSink }

func (s *failSink) WritePCM([]int16) error { return errors.New("device gone") }

func TestSinkErrorEndsRun(t *testing.T) {
	srv, _ := liveServer(t)
	var seen []string
	var mu sync.Mutex
	clk := &fakeClock{}
	f := &fakeStarter{}
	src := newTestSource(Station{Name: "X", URL: srv.URL}, f, clk, &seen, &mu)
	done := make(chan error, 1)
	go func() { done <- src.Run(context.Background(), &failSink{}, func(music.Track) {}) }()
	select {
	case err := <-done:
		if !errors.Is(err, errOutput) || errors.Is(err, ErrUnreachable) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run went on after the sink failed")
	}
	if len(clk.sleeps) != 0 || len(f.all()) != 1 {
		t.Fatalf("reconnected: %v, %d decoders", clk.sleeps, len(f.all()))
	}
}

func TestWhyHidesHosts(t *testing.T) {
	c := newClient(policy{url: func(string) bool { return true }, addr: func(netip.Addr) bool { return true }})
	_, err := c.Get("http://no-such-host.invalid/stream?token=x")
	if w := why(err); w != "name not resolved" {
		t.Errorf("dns: %q", w)
	}
	_, err = c.Get("http://127.0.0.1:1/stream")
	if w := why(err); w != "connection failed" {
		t.Errorf("refused: %q", w)
	}
	c = newClient(policy{url: func(string) bool { return true }, addr: radiobrowser.PublicAddr})
	_, err = c.Get("http://127.0.0.1:1/stream")
	if w := why(err); w != "address not on the internet" {
		t.Errorf("dial rejected: %q", w)
	}
}

func TestLastLineJoinsWrites(t *testing.T) {
	var l lastLine
	_, _ = l.Write([]byte("first line\npipe:0: Inv"))
	_, _ = l.Write([]byte("alid data found\n"))
	if got := l.last(); got != "pipe:0: Invalid data found" {
		t.Fatalf("last %q", got)
	}
	_, _ = l.Write([]byte("cut off at the e"))
	if got := l.last(); got != "cut off at the e" {
		t.Fatalf("unfinished %q", got)
	}
}

func TestPlaylistResolved(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/list.pls":
			w.Header().Set("Content-Type", "audio/x-scpls")
			fmt.Fprintf(w, "[playlist]\nNumberOfEntries=1\nFile1=%s/stream\n", srv.URL)
		case "/lan.m3u":
			w.Header().Set("Content-Type", "audio/x-mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXTINF:-1,LAN\nhttp://10.0.0.7/stream\n")
		case "/stream":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(make([]byte, 8000))
		}
	}))
	defer srv.Close()
	var seen []string
	var mu sync.Mutex
	f := &fakeStarter{}
	src := newTestSource(Station{Name: "P", URL: srv.URL + "/list.pls"}, f, &fakeClock{}, &seen, &mu)
	sink := &pcmSink{}
	cancel, done := runUntilAudio(t, src, sink)
	cancel()
	<-done

	clk := &fakeClock{}
	src = newTestSource(Station{Name: "P", URL: srv.URL + "/lan.m3u"}, &fakeStarter{}, clk, &seen, &mu)
	if err := src.Run(context.Background(), sink, func(music.Track) {}); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("err = %v", err)
	}
	if len(clk.sleeps) != 0 {
		t.Fatalf("retried a LAN playlist entry: %v", clk.sleeps)
	}
}

func TestICYStatusLine(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		buf := make([]byte, 4096)
		_, _ = c.Read(buf)
		_, _ = io.WriteString(c, "ICY 200 OK\r\ncontent-type: audio/mpeg\r\nicy-metaint: 8\r\n\r\n")
		_, _ = io.WriteString(c, "abcdefgh")
		_, _ = c.Write(metaBlock("StreamTitle='Old - School';"))
		_, _ = io.WriteString(c, "ijkl")
	}()
	var seen []string
	var mu sync.Mutex
	c := newClient(testPolicy(&seen, &mu))
	resp, err := c.Get("http://" + ln.Addr().String() + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("icy-metaint") != "8" {
		t.Fatalf("status %d, headers %v", resp.StatusCode, resp.Header)
	}
	var title string
	got, _ := io.ReadAll(newICYReader(resp.Body, 8, func(s string) { title = s }))
	if string(got) != "abcdefghijkl" || title != "Old - School" {
		t.Fatalf("audio %q title %q", got, title)
	}
}

func TestRedactCutsOnRune(t *testing.T) {
	out := redact(strings.Repeat("ä", 400))
	if !utf8.ValidString(out) || !strings.HasSuffix(out, "...") || len(out) > maxWhy+3 {
		t.Fatalf("cut %q", out)
	}
}

func TestRedactURLs(t *testing.T) {
	in := `pipe:0: Invalid data; https://user:pw@host.example/live?token=abc failed, see http://x.example/a`
	out := redact(in)
	if strings.Contains(out, "token") || strings.Contains(out, "pw@") || strings.Contains(out, "x.example") {
		t.Fatalf("redact left %q", out)
	}
}

// A tiny target duration is taken as a second, so the live feed does not reload in a tight loop.
func TestHLSTargetDurationFloor(t *testing.T) {
	for in, want := range map[string]time.Duration{"0.01": time.Second, "0.5": time.Second, "4": 4 * time.Second} {
		_, pl, err := parsePlaylist(mustURL("http://x.example/p.m3u8"), "#EXTM3U\n#EXT-X-TARGETDURATION:"+in+"\n#EXTINF:1,\na.ts\n", func(string) bool { return true })
		if err != nil || pl.target != want {
			t.Errorf("%s: target %v err %v, want %v", in, pl.target, err, want)
		}
	}
}

// A live playlist whose media sequence jumps back (the server restarted its numbering) is taken up
// again at its live end, instead of every segment being skipped as already played until the stall
// watch gives up (15 s of silence).
func TestHLSSequenceResetResyncs(t *testing.T) {
	h := newHLSServer(t, nil, []string{
		media(500, false, "a.ts", "b.ts", "c.ts", "d.ts"),
		media(0, false, "n0.ts", "n1.ts", "n2.ts", "n3.ts"),
		media(1, true, "n1.ts", "n2.ts", "n3.ts", "n4.ts"),
	})
	var seen []string
	var mu sync.Mutex
	src := newTestSource(Station{Name: "L", URL: h.URL + "/live.m3u8", HLS: true}, &fakeStarter{}, &fakeClock{}, &seen, &mu)
	in, err := src.open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(in.body)
	in.body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "/b.ts/c.ts/d.ts/n1.ts/n2.ts/n3.ts/n4.ts" {
		t.Fatalf("fed %q", got)
	}
}

// A playlist whose body trickles in does not hold open() until the station is stopped: its read
// has its own deadline (10 s, shortened here).
func TestSlowPlaylistBodyTimesOut(t *testing.T) {
	defer func(d time.Duration) { playlistReadLimit = d }(playlistReadLimit)
	playlistReadLimit = 50 * time.Millisecond
	release := make(chan struct{})
	defer close(release)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/x-scpls")
		fmt.Fprint(w, "[playlist]\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	var seen []string
	var mu sync.Mutex
	src := newTestSource(Station{Name: "P", URL: srv.URL + "/list.pls"}, &fakeStarter{}, &fakeClock{}, &seen, &mu)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	_, err := src.open(ctx)
	if err == nil || time.Since(start) > 2*time.Second {
		t.Fatalf("open = %v after %v", err, time.Since(start))
	}
	if why(err) != "timed out" {
		t.Errorf("why = %q", why(err))
	}
}
