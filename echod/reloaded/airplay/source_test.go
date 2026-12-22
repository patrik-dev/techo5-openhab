package airplay

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
)

// sinkRec is a Sink that counts what it is given.
type sinkRec struct {
	mu      sync.Mutex
	samples int
	writes  int
}

func (s *sinkRec) WritePCM(pcm []int16) error {
	s.mu.Lock()
	s.samples += len(pcm)
	s.writes++
	s.mu.Unlock()
	return nil
}
func (s *sinkRec) Flush() {}
func (s *sinkRec) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.samples
}

// tone is d of a 440 Hz sine as shairport-sync sends it: S16LE stereo at 44.1 kHz.
func tone(d time.Duration) []byte {
	frames := int(d.Seconds() * inRate)
	b := make([]byte, frames*frameBytes)
	for i := 0; i < frames; i++ {
		v := uint16(int16(8000 * math.Sin(2*math.Pi*440*float64(i)/inRate)))
		binary.LittleEndian.PutUint16(b[4*i:], v)
		binary.LittleEndian.PutUint16(b[4*i+2:], v)
	}
	return b
}

// feed hands b to s in chunks of n bytes, as the pump does.
func feed(t *testing.T, s *source, b []byte, n int) {
	t.Helper()
	for len(b) > 0 {
		k := min(n, len(b))
		select {
		case s.in <- getChunk(b[:k]):
		case <-time.After(5 * time.Second):
			t.Fatal("source does not take audio")
		}
		b = b[k:]
	}
}

func TestSourceResamplesTo48k(t *testing.T) {
	r := newTestReceiver(t, Options{})
	s := r.newSource()
	out := &sinkRec{}
	done := make(chan error, 1)
	go func() { done <- s.Run(context.Background(), out, func(music.Track) {}) }()
	feed(t, s, tone(time.Second), 7001) // odd sizes: frames split across chunks
	s.finish()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	frames := out.count() / channels
	if frames < 48000-400 || frames > 48000 {
		t.Errorf("1 s at 44.1 kHz became %d frames, want about 48000", frames)
	}
}

// Paused here, what the sender sends is thrown away, no faster than it would play.
func TestSourcePauseDropsAtRealTime(t *testing.T) {
	r := newTestReceiver(t, Options{})
	var mu sync.Mutex
	clock := time.Unix(1000, 0)
	var slept time.Duration
	r.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return clock }
	r.sleep = func(_ context.Context, d time.Duration) {
		mu.Lock()
		clock = clock.Add(d)
		slept += d
		mu.Unlock()
	}
	s := r.newSource()
	out := &sinkRec{}
	done := make(chan error, 1)
	go func() { done <- s.Run(context.Background(), out, func(music.Track) {}) }()
	if err := s.Pause(); err != nil {
		t.Fatal(err)
	}
	feed(t, s, tone(time.Second), inRate*frameBytes/10)
	// The last chunk handed over is thrown away once its pace was kept.
	waitFor(t, "the paused second to be thrown away", func() bool { mu.Lock(); defer mu.Unlock(); return slept >= time.Second })
	if err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	feed(t, s, tone(100*time.Millisecond), 4410)
	s.finish()
	<-done
	mu.Lock()
	defer mu.Unlock()
	if slept < 900*time.Millisecond || slept > time.Second {
		t.Errorf("paused, 1 s of audio was thrown away in %v", slept)
	}
	if n := out.count() / channels; n == 0 || n > 4800 {
		t.Errorf("after resume %d frames played, want up to 4800 and the paused second none", n)
	}
}

func TestNextUnsupported(t *testing.T) {
	r := newTestReceiver(t, Options{})
	if err := r.newSource().Next(); !errors.Is(err, music.ErrUnsupported) {
		t.Errorf("Next = %v", err)
	}
	if k := r.newSource().Kind(); k != "airplay" {
		t.Errorf("Kind = %q", k)
	}
}

// The delay file says how much is still to be heard and when that was true, as TECHO5 writes it for
// SPS_STDOUT_DELAY_FILE: two 19-digit nanosecond counts, rewritten at the front; the source writes it.
func TestPendingFileFormat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pending")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	writePending(f, 1500*time.Millisecond, time.Unix(0, 1234567890123456789))
	b, _ := os.ReadFile(path)
	if string(b) != "0000000001500000000 1234567890123456789\n" {
		t.Errorf("pending file %q", b)
	}

	r := newTestReceiver(t, Options{Pending: func() time.Duration { return 250 * time.Millisecond }})
	r.pendingOut.Store(f)
	s := r.newSource()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx, &sinkRec{}, func(music.Track) {}) }()
	re := regexp.MustCompile(`^0000000000250000000 [0-9]{19}\n$`)
	deadline := time.Now().Add(3 * time.Second)
	for {
		b, _ := os.ReadFile(path)
		if re.Match(b) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("source did not write the pending time: %q", b)
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
}

// heldSink holds each write until it is let go, as the speaker's queue does when it is full; what was
// written counts as queued.
type heldSink struct {
	let    chan struct{}
	queued atomic.Int64 // samples
}

func (h *heldSink) WritePCM(pcm []int16) error { <-h.let; h.queued.Add(int64(len(pcm))); return nil }
func (h *heldSink) Flush()                     {}

// The receiver is told of audio the moment it leaves the pipe, while it waits for the speaker's queue
// too, and not only every pendingEvery: what it is not told of it would take for played and skip.
func TestPendingCountsAudioOnItsWay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pending")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := &heldSink{let: make(chan struct{})}
	r := newTestReceiver(t, Options{Pending: func() time.Duration {
		return time.Duration(out.queued.Load()/channels) * time.Second / outRate
	}})
	r.pendingOut.Store(f)
	told := func() time.Duration {
		b, _ := os.ReadFile(path)
		var ns, at int64
		_, _ = fmt.Sscanf(string(b), "%d %d", &ns, &at)
		return time.Duration(ns)
	}
	near := func(want time.Duration) func() bool {
		return func() bool { return (told() - want).Abs() < 2*time.Millisecond }
	}

	r.tookIn(bytesPerSecond / 10) // read from the pipe, taken by nobody yet
	if got := told(); got != 100*time.Millisecond {
		t.Fatalf("told %v right after 100 ms left the pipe", got)
	}
	s := r.newSource()
	done := make(chan error, 1)
	go func() { done <- s.Run(context.Background(), out, func(music.Track) {}) }()
	feed(t, s, tone(100*time.Millisecond), bytesPerSecond/10)
	waitFor(t, "a waiting write to stay counted", near(100*time.Millisecond))
	close(out.let)
	waitFor(t, "the write to be queued", func() bool { return r.inFlight.Load() == 0 })
	waitFor(t, "queued audio to be counted once", near(100*time.Millisecond))
	s.finish()
	<-done
}
