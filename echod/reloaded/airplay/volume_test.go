package airplay

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

// The slider, -30 to 0 dB, is spread evenly over the levels 0–10; mute (-144) and anything under the
// bottom is 0; data that is not a number is passed over (P6-R4).
func TestStepRange(t *testing.T) {
	for _, c := range []struct {
		data  string
		level int
		ok    bool
	}{
		{"0.00,0.00,-30.00,0.00", 10, true},
		{"-30.00,-30.00,-30.00,0.00", 0, true},
		{"-15.00,-15.00,-30.00,0.00", 5, true},
		{"-10.00,-10.00,-30.00,0.00", 7, true}, // 6.67
		{"-13.50,0,0,0", 6, true},              // 5.5 rounds up
		{"-144.00,-144.00,-30.00,0.00", 0, true},
		{"-31.5,0,0,0", 0, true},
		{"3.0,0,0,0", 10, true},
		{" -20 ", 3, true},
		{"", 0, false},
		{"loud,1,2,3", 0, false},
		{"NaN,0,0,0", 0, false},
		{"-Inf,0,0,0", 0, false},
		{"Inf", 0, false},
	} {
		if level, ok := step(c.data); level != c.level || ok != c.ok {
			t.Errorf("step(%q) = %d, %v; want %d, %v", c.data, level, ok, c.level, c.ok)
		}
	}
}

// fakeClock is the receiver's clock in tests that set the time.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) set(t time.Time) {
	c.mu.Lock()
	c.t = t
	c.mu.Unlock()
}

func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// volumeReceiver is a receiver on a fake clock that writes down the levels the sender sets.
func volumeReceiver(t *testing.T) (*Receiver, *fakeClock, func() []int) {
	var mu sync.Mutex
	var set []int
	r := newTestReceiver(t, Options{SetVolume: func(l int) { mu.Lock(); set = append(set, l); mu.Unlock() }})
	c := &fakeClock{t: time.Date(2026, 12, 20, 16, 30, 0, 0, time.UTC)}
	r.now = c.now
	return r, c, func() []int { mu.Lock(); defer mu.Unlock(); return append([]int(nil), set...) }
}

// pvolAt is when each pvol of the recorded Music Assistant session (testdata/meta-ma-session.xml,
// Task 11) came, from the first: the stale level as the session began, MA's own level 20 ms later, the
// same again about 2 s on, then a move of MA's slider.
var pvolAt = []time.Duration{0, 20 * time.Millisecond, 2 * time.Second, 40 * time.Second}

// clocked is the receiver as the metadata's handler, the clock set as each pvol comes to when it came.
type clocked struct {
	*Receiver
	c    *fakeClock
	from time.Time
	n    int
}

func (h *clocked) volume(data string) {
	if h.n < len(pvolAt) {
		h.c.set(h.from.Add(pvolAt[h.n]))
	}
	h.n++
	h.Receiver.volume(data)
}

// playRecorded feeds the recorded Music Assistant session to r.
func playRecorded(t *testing.T, r *Receiver, c *fakeClock) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "meta-ma-session.xml"))
	if err != nil {
		t.Fatal(err)
	}
	follow(bytes.NewReader(b), &clocked{Receiver: r, c: c, from: c.now()})
}

// A new Music Assistant connection does not change the Show's volume: what MA sends as the session
// opens (its stale level, then its own, then its own again) is passed over; the move of its slider
// after is taken (P6-R4, Task 11 finding A).
func TestMASessionOpeningKeepsVolume(t *testing.T) {
	r, c, set := volumeReceiver(t)
	playRecorded(t, r, c)
	if got := set(); !reflect.DeepEqual(got, []int{2}) {
		t.Errorf("volume set to %v, want [2] (only the slider move to -24 dB)", got)
	}
}

// What a session sends as it opens is its old position, not a move: the first pvol and any within
// volumeOpening of it are passed over, and after that the opening's last level again, until the sender
// sends another. From then on every pvol is taken, the opening's level too. A new session opens again;
// so does a pbeg after the opening without a pend.
func TestSessionOpeningVolumeIgnored(t *testing.T) {
	r, c, set := volumeReceiver(t)
	r.volume("-20.00,-20.00,-30.00,0.00") // before pbeg (a phone): the opening starts here
	r.begin()
	c.add(100 * time.Millisecond)
	r.volume("-15.00,-15.00,-30.00,0.00") // within the opening: its level is now 5
	c.add(volumeOpening)
	r.volume("junk")
	r.volume("-15.00,-15.00,-30.00,0.00") // the opening's level again: passed over
	r.volume("-10.00,-10.00,-30.00,0.00") // a move: 7
	r.volume("-15.00,-15.00,-30.00,0.00") // back: 5
	r.volume("-144.00,-144.00,-30.00,0.00")
	r.end()
	r.volume("-5.00,-5.00,-30.00,0.00") // a new session's first
	r.begin()
	c.add(time.Minute)
	r.volume("0.00,0.00,-30.00,0.00") // 10
	r.begin()                         // a new session without a pend
	r.volume("-30.00,-30.00,-30.00,0.00")
	c.add(volumeOpening)
	r.volume("-15.00,-15.00,-30.00,0.00") // 5
	if got := set(); !reflect.DeepEqual(got, []int{7, 5, 0, 10, 5}) {
		t.Errorf("volume set to %v, want [7 5 0 10 5]", got)
	}
}

// senderAtEnd is the receiver as the metadata's handler, writing down the session's sender as each
// session ends.
type senderAtEnd struct {
	*Receiver
	got []string
}

func (h *senderAtEnd) end() {
	if s := h.Session(); s.Active {
		h.got = append(h.got, s.Sender)
	}
	h.Receiver.end()
}

// Music Assistant names itself (snam) after pbeg: the name is the session's playing, not the next one's
// (Task 11, finding B).
func TestMASenderNamesItsSession(t *testing.T) {
	r, _, _ := volumeReceiver(t)
	b, err := os.ReadFile(filepath.Join("testdata", "meta-ma-session.xml"))
	if err != nil {
		t.Fatal(err)
	}
	h := &senderAtEnd{Receiver: r}
	follow(bytes.NewReader(append(b, b...)), h) // two sessions in a row, as MA plays them
	if !reflect.DeepEqual(h.got, []string{"Testplayer", "Testplayer"}) {
		t.Errorf("senders of the sessions %q, want [Testplayer Testplayer]", h.got)
	}
	r.mu.Lock()
	next := r.nextSender
	r.mu.Unlock()
	if next != "" {
		t.Errorf("the next session is named %q before it names itself", next)
	}
}

// A sender's name labels the session it comes in when that session has none yet or has just begun, and
// the player shows it; otherwise (a phone names itself as it sets up, before pbeg) the next session.
func TestSenderNameLateOrEarly(t *testing.T) {
	r, c, _ := volumeReceiver(t)
	ctx := context.Background()
	r.begin()
	r.deliver(ctx, tone(50*time.Millisecond))
	waitFor(t, "AirPlay to play", func() bool { return playing(r.player) == "airplay" })
	c.add(time.Minute)
	r.sender("Echo Show") // late, but the session has no name
	if s := r.Session(); s.Sender != "Echo Show" {
		t.Errorf("session sender %q, want Echo Show", s.Sender)
	}
	waitFor(t, "the player to show the sender", func() bool { tr, _ := r.player.Now(); return tr.Sender == "Echo Show" })
	r.sender("Telefon") // a named session going on: the next one's
	if s := r.Session(); s.Sender != "Echo Show" {
		t.Errorf("a name for the next session relabelled this one: %q", s.Sender)
	}
	r.end()
	r.begin()
	if s := r.Session(); s.Sender != "Telefon" {
		t.Errorf("next session's sender %q, want Telefon", s.Sender)
	}
	r.end()
	r.sender("Alt") // a stale name from a setup that never played
	r.begin()
	c.add(100 * time.Millisecond)
	r.sender("Neu") // just begun: its own name wins over the stale one
	if s := r.Session(); s.Sender != "Neu" {
		t.Errorf("session sender %q, want Neu", s.Sender)
	}
	r.end()
	r.begin()
	if s := r.Session(); s.Sender != "" {
		t.Errorf("a session's late name labelled the next: %q", s.Sender)
	}
}
