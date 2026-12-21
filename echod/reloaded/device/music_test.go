package device

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
)

// fakeLanes is the speaker's lanes: the voice queue (replies, chimes, announcements), the music's
// bed, the media step and the voice lane's offset. Sounding counts both, as speaker.Player's does.
type fakeLanes struct {
	mu       sync.Mutex
	voice    int // frames queued in the voice lane
	bed      []int16
	step     int
	off      int
	setCalls int // SetVolume calls (the media step)
}

func (f *fakeLanes) Queued() int { f.mu.Lock(); defer f.mu.Unlock(); return f.voice }
func (f *fakeLanes) Sounding() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.voice > 0 || len(f.bed) > 0
}
func (f *fakeLanes) Step() int { f.mu.Lock(); defer f.mu.Unlock(); return f.step }
func (f *fakeLanes) SetVoiceOffset(off int) {
	f.mu.Lock()
	f.off = off
	f.mu.Unlock()
}
func (f *fakeLanes) SetVolume(step int) {
	f.mu.Lock()
	f.step = step
	f.setCalls++
	f.mu.Unlock()
}
func (f *fakeLanes) offset() int { f.mu.Lock(); defer f.mu.Unlock(); return f.off }
func (f *fakeLanes) say(frames int) {
	f.mu.Lock()
	f.voice = frames
	f.mu.Unlock()
}

// The bed lane of fakeLanes (speaker.Bed).
func (f *fakeLanes) Play(s []int16) { f.mu.Lock(); f.bed = append(f.bed, s...); f.mu.Unlock() }
func (f *fakeLanes) Adjust(rw func([]int16)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rw(f.bed)
}
func (f *fakeLanes) Take() []int16 {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := f.bed
	f.bed = nil
	return b
}
func (f *fakeLanes) Drain() { f.mu.Lock(); f.bed = nil; f.mu.Unlock() }
func (f *fakeLanes) bedFrames() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.bed) / musicChannels
}

// play takes n frames off the front of the bed, as the speaker does.
func (f *fakeLanes) play(n int) {
	f.mu.Lock()
	n = min(n*musicChannels, len(f.bed))
	f.bed = f.bed[n:]
	f.mu.Unlock()
}

func (f *fakeLanes) bedCopy() []int16 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int16(nil), f.bed...)
}

// bedOnly hides the fake's voice-lane Queued, so musicOut sees the bed's.
type bedOnly struct{ f *fakeLanes }

func (b bedOnly) Play(s []int16)          { b.f.Play(s) }
func (b bedOnly) Queued() int             { return b.f.bedFrames() }
func (b bedOnly) Adjust(rw func([]int16)) { b.f.Adjust(rw) }
func (b bedOnly) Take() []int16           { return b.f.Take() }
func (b bedOnly) Drain()                  { b.f.Drain() }

type fakeArbiter struct {
	mu   sync.Mutex
	log  []string
	prod *bedProducer
}

func (a *fakeArbiter) Took(o *musicOut) {
	a.mu.Lock()
	a.log = append(a.log, "took")
	a.prod = o.prod
	a.mu.Unlock()
}
func (a *fakeArbiter) Gave(*musicOut) { a.mu.Lock(); a.log = append(a.log, "gave"); a.mu.Unlock() }
func (a *fakeArbiter) got() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.log...)
}

func newTestOut(f *fakeLanes, arb backgrounds, ahead int) *musicOut {
	return newMusicOutWith(bedOnly{f}, f, arb, ahead, 2*time.Millisecond)
}

func block(frames int, v int16) []int16 {
	s := make([]int16, frames*musicChannels)
	for i := range s {
		s[i] = v
	}
	return s
}

// A write queues while the bed holds less than ahead, then waits until the speaker has played some.
func TestMusicOutPacesAhead(t *testing.T) {
	f := &fakeLanes{}
	o := newTestOut(f, nil, 100)
	if err := o.WritePCM(block(120, 1)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- o.WritePCM(block(10, 1)) }()
	select {
	case <-done:
		t.Fatal("write did not wait with the bed full")
	case <-time.After(30 * time.Millisecond):
	}
	f.play(50)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("write did not go on once the bed had room")
	}
	if got := f.bedFrames(); got != 80 {
		t.Fatalf("bed holds %d frames, want 80", got)
	}
}

// The source's buffer is its own again after the write: the lane keeps a copy.
func TestMusicOutCopies(t *testing.T) {
	f := &fakeLanes{}
	o := newTestOut(f, nil, 100)
	b := block(4, 7)
	_ = o.WritePCM(b)
	b[0] = 99
	if f.bedCopy()[0] != 7 {
		t.Fatal("the lane kept the caller's slice")
	}
}

// Flush drops the bed and lets a waiting write return at once without queuing (music.Sink contract).
func TestMusicOutFlushUnblocksWrite(t *testing.T) {
	f := &fakeLanes{}
	o := newTestOut(f, nil, 10)
	_ = o.WritePCM(block(20, 1))
	done := make(chan error, 1)
	go func() { done <- o.WritePCM(block(5, 2)) }()
	time.Sleep(20 * time.Millisecond)
	o.Flush()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Flush did not unblock the write")
	}
	if n := f.bedFrames(); n != 0 {
		t.Fatalf("%d frames left after Flush", n)
	}
	o.Close()
	if err := o.WritePCM(block(1, 1)); err == nil {
		t.Fatal("write after Close succeeded")
	}
}

// The arbiter's duck rescales what is queued with a 60 ms ramp and scales what comes after; coming
// back up ramps the new music to full.
func TestMusicOutDuckRamps(t *testing.T) {
	f := &fakeLanes{}
	o := newTestOut(f, nil, musicRate*2)
	full := int16(10000)
	_ = o.WritePCM(block(musicRate/2, full)) // half a second queued at full
	o.prod.Duck(-15)
	q := f.bedCopy()
	want := int16(float64(full) * 0.1778) // -15 dB
	if q[0] < full-10 {
		t.Fatalf("first queued sample jumped to %d, want a ramp from %d", q[0], full)
	}
	if got := q[rampSamples+10]; got < want-5 || got > want+5 {
		t.Fatalf("after the ramp %d, want %d", got, want)
	}
	if mid := q[rampSamples/2]; mid <= want || mid >= full {
		t.Fatalf("mid-ramp %d not between %d and %d", mid, want, full)
	}
	f.Drain()
	_ = o.WritePCM(block(10, full))
	if got := f.bedCopy()[0]; got < want-5 || got > want+5 {
		t.Fatalf("new music while ducked %d, want %d", got, want)
	}
	o.prod.Duck(0)
	if o.level() != 1 {
		t.Fatalf("level %v after the last reason, want 1", o.level())
	}
	f.Drain()
	_ = o.WritePCM(block(rampSamples, full))
	b := f.bedCopy()
	if b[0] > want+50 || b[len(b)-1] < full-5 {
		t.Fatalf("not ramped back up: first %d last %d", b[0], b[len(b)-1])
	}
}

// The lane joins the speaker's backgrounds with its first audio and leaves when flushed or closed; the
// arbiter's own duck and stand-down work on it.
func TestMusicOutArbiter(t *testing.T) {
	f := &fakeLanes{}
	arb := &fakeArbiter{}
	o := newTestOut(f, arb, 100)
	_ = o.WritePCM(block(10, 1000))
	_ = o.WritePCM(block(10, 1000))
	if got := arb.got(); len(got) != 1 || got[0] != "took" {
		t.Fatalf("arbiter saw %v", got)
	}
	p := arb.prod
	p.Duck(-20)
	if o.level() == 1 {
		t.Fatal("arbiter's duck ignored")
	}
	p.Duck(0)
	p.Suspend()
	if f.bedFrames() != 0 {
		t.Fatal("bed not emptied on Suspend")
	}
	done := make(chan error, 1)
	go func() { done <- o.WritePCM(block(10, 1000)) }()
	select {
	case <-done:
		t.Fatal("write went on while stood down")
	case <-time.After(20 * time.Millisecond):
	}
	p.Resume()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if n := f.bedFrames(); n != 30 {
		t.Fatalf("%d frames after Resume, want 30: the kept 20 and the waiting write's 10", n)
	}
	o.Flush()
	if got := arb.got(); got[len(got)-1] != "gave" {
		t.Fatalf("arbiter saw %v after Flush", got)
	}
	_ = o.WritePCM(block(1, 1))
	o.Close()
	if got := arb.got(); len(got) != 4 || got[2] != "took" || got[3] != "gave" {
		t.Fatalf("arbiter saw %v", got)
	}
}

// Music playing, the voice lane empty: nothing that waits for quiet waits for the music.
func TestQuietIgnoresMusic(t *testing.T) {
	f := &fakeLanes{}
	f.Play(block(musicRate, 1000)) // a second of music in the bed
	if !f.Sounding() {
		t.Fatal("fake: music should sound")
	}
	busy := voiceBusy(f)

	// floor.waitQuiet (announcements)
	fl := newFloor(nil, busy, nil)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	start := time.Now()
	if err := fl.waitQuiet(ctx); err != nil || time.Since(start) > 100*time.Millisecond {
		t.Fatalf("waitQuiet = %v after %v", err, time.Since(start))
	}
	// the ring loop
	start = time.Now()
	if err := waitVoiceQuiet(ctx, busy, 100*time.Millisecond); err != nil || time.Since(start) > 50*time.Millisecond {
		t.Fatalf("ring wait = %v after %v", err, time.Since(start))
	}
	// the follow-up window opens after followSettle
	var s settle
	now := time.Now()
	if s.done(now, busy()) || s.done(now.Add(followSettle/2), busy()) {
		t.Fatal("follow-up window opened before the settle time")
	}
	if !s.done(now.Add(followSettle), busy()) {
		t.Fatal("follow-up window does not open while music plays")
	}

	// A reply in the voice lane is still waited for.
	f.say(100)
	s.reset()
	if s.done(now, busy()) || s.done(now.Add(time.Second), busy()) {
		t.Fatal("follow-up window opened while the reply plays")
	}
	short, cancel2 := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel2()
	if err := waitVoiceQuiet(short, busy, 10*time.Millisecond); err == nil {
		t.Fatal("ring wait returned while the reply plays")
	}
}

// An announcement at volume 8 with music at 4: the music stays at step 12, the announcement plays at
// step 24 through the voice lane's offset, and afterwards the offset is gone.
func TestAnnouncementVolumeDoesNotChangeMusic(t *testing.T) {
	f := &fakeLanes{}
	o := newTestOut(f, nil, 100)
	p := music.NewPlayer(o, 4, 1)
	defer p.Close()
	if f.Step() != 12 {
		t.Fatalf("music step %d, want 12", f.Step())
	}
	o.announce(8)
	if f.Step() != 12 || f.offset() != 12 || o.level() != 1 {
		t.Fatalf("music step %d offset %d level %v, want 12, +12 (step 24), 1", f.Step(), f.offset(), o.level())
	}
	o.endAnnounce()
	if f.offset() != 0 || f.Step() != 12 {
		t.Fatalf("after the announcement offset %d step %d", f.offset(), f.Step())
	}
}

// The base is the music's step at the time, and a volume change during an announcement does not
// move the announcement's level.
func TestVolumeChangeKeepsAnnounceBaseLive(t *testing.T) {
	f := &fakeLanes{}
	o := newTestOut(f, nil, 100)
	p := music.NewPlayer(o, 4, 1)
	defer p.Close()
	o.announce(8)
	o.endAnnounce()
	p.SetVolume(7) // step 21
	o.announce(8)
	if f.Step()+f.offset() != 24 || f.offset() != 3 {
		t.Fatalf("step %d offset %d after the music went to 7, want 21 +3", f.Step(), f.offset())
	}
	p.SetVolume(10) // during the announcement
	if f.Step() != 30 || f.Step()+f.offset() != 24 {
		t.Fatalf("step %d offset %d: the announcement moved with the music", f.Step(), f.offset())
	}
	o.endAnnounce()
	o.announce(2) // quieter than the music
	if f.offset() != -24 {
		t.Fatalf("voice offset %d, want -24", f.offset())
	}
}

// At music volume 0 the speaker keeps every lane silent, so the announcement raises the media step
// to its own and mutes the music (silent at 0 anyway); both go back afterwards.
func TestAnnouncementAudibleAtMusicVolumeZero(t *testing.T) {
	f := &fakeLanes{}
	o := newTestOut(f, nil, musicRate)
	p := music.NewPlayer(o, 0, 1)
	defer p.Close()
	_ = o.WritePCM(block(musicRate/4, 10000))
	o.announce(6)
	if f.Step() != 18 || f.offset() != 0 {
		t.Fatalf("step %d offset %d, want 18 and 0 (announcement audible)", f.Step(), f.offset())
	}
	if o.level() != 0 {
		t.Fatalf("music level %v while the media step is raised, want 0", o.level())
	}
	q := f.bedCopy()
	if last := q[len(q)-1]; last != 0 {
		t.Fatalf("queued music not muted: %d", last)
	}
	_ = o.WritePCM(block(10, 10000))
	if b := f.bedCopy(); b[len(b)-1] != 0 {
		t.Fatal("new music not muted during the announcement")
	}
	p.SetVolume(0) // a change during it keeps the announcement where it is
	if f.Step() != 18 {
		t.Fatalf("step %d", f.Step())
	}
	o.endAnnounce()
	if f.Step() != 0 || f.offset() != 0 || o.level() != 1 {
		t.Fatalf("after: step %d offset %d level %v", f.Step(), f.offset(), o.level())
	}
	// music goes up to 4 during an announcement: offset again, music unmuted at its own step
	o.announce(6)
	p.SetVolume(4)
	if f.Step() != 12 || f.offset() != 6 || o.level() != 1 {
		t.Fatalf("step %d offset %d level %v, want 12 +6 1", f.Step(), f.offset(), o.level())
	}
	o.endAnnounce()
}

// The timer ring and the wake chime keep an audible floor (P3-R14): at music volume 0 the media step
// goes up to the floor and the music is muted; above the floor nothing changes; under it only the
// voice lane is raised. Releasing (twice is harmless) puts everything back; floors overlap.
func TestSoundFloorAudibleAtMusicVolumeZero(t *testing.T) {
	f := &fakeLanes{}
	o := newTestOut(f, nil, musicRate)
	p := music.NewPlayer(o, 0, 1)
	defer p.Close()
	if floorStep != 9 {
		t.Fatalf("floorStep %d, want 9 (level 3)", floorStep)
	}
	release := o.raiseFloor()
	if f.Step() != floorStep || f.offset() != 0 || o.level() != 0 {
		t.Fatalf("at 0: step %d offset %d music level %v, want %d, 0, muted", f.Step(), f.offset(), o.level(), floorStep)
	}
	second := o.raiseFloor()
	release()
	release()
	if f.Step() != floorStep {
		t.Fatalf("second floor lost with the first: step %d", f.Step())
	}
	second()
	if f.Step() != 0 || f.offset() != 0 || o.level() != 1 {
		t.Fatalf("after: step %d offset %d level %v", f.Step(), f.offset(), o.level())
	}

	p.SetVolume(5) // step 15, above the floor: unchanged
	release = o.raiseFloor()
	if f.Step() != 15 || f.offset() != 0 || o.level() != 1 {
		t.Fatalf("at 5: step %d offset %d level %v", f.Step(), f.offset(), o.level())
	}
	release()

	p.SetVolume(2) // step 6: the voice lane goes up to the floor, the music stays at 6
	release = o.raiseFloor()
	if f.Step() != 6 || f.offset() != 3 || o.level() != 1 {
		t.Fatalf("at 2: step %d offset %d level %v, want 6 +3 1", f.Step(), f.offset(), o.level())
	}
	// A quiet announcement under a ring: the ring's floor wins.
	o.announce(1)
	if f.Step()+f.offset() != floorStep {
		t.Fatalf("announcement under the floor: voice at %d", f.Step()+f.offset())
	}
	o.endAnnounce()
	release()
	if f.Step() != 6 || f.offset() != 0 {
		t.Fatalf("after: step %d offset %d", f.Step(), f.offset())
	}
}

// An arbiter's duck soon after an unduck, with music still queued at the ducked level, lands at
// -15 dB and not below it.
func TestReduckAfterUnduckKeepsDepth(t *testing.T) {
	f := &fakeLanes{}
	o := newTestOut(f, nil, musicRate*4)
	full := int16(10000)
	want := int16(float64(full) * 0.1778)
	o.prod.Duck(-15)
	_ = o.WritePCM(block(musicRate/2, full)) // ramps down, then -15 dB
	o.prod.Duck(0)
	_ = o.WritePCM(block(musicRate/2, full)) // ramps back up to full
	o.prod.Duck(-15)                         // nothing drained
	q := f.bedCopy()
	for _, i := range []int{rampSamples + 10, musicRate / 2, musicRate/2 + rampSamples, len(q) - 2} {
		if got := q[i]; got < want-5 || got > want+5 {
			t.Fatalf("sample %d at %d, want %d (-15 dB)", i, got, want)
		}
	}
}

// Pending is the music queued and not yet heard: the bed, what a stand-down keeps aside, and the
// card's own latency.
func TestMusicOutPending(t *testing.T) {
	f := &fakeLanes{}
	o := newTestOut(f, nil, 4*musicRate)
	o.latency = 30 * time.Millisecond
	if got := o.Pending(); got != 30*time.Millisecond {
		t.Fatalf("empty: %v", got)
	}
	if err := o.WritePCM(block(musicRate/2, 1)); err != nil {
		t.Fatal(err)
	}
	if got := o.Pending(); got != 530*time.Millisecond {
		t.Fatalf("half a second queued: %v", got)
	}
	f.play(musicRate / 4)
	if got := o.Pending(); got != 280*time.Millisecond {
		t.Fatalf("a quarter played: %v", got)
	}
	o.prod.Suspend() // stood down: the bed is taken aside, still to be heard
	if got := o.Pending(); got != 280*time.Millisecond {
		t.Fatalf("stood down: %v", got)
	}
	o.prod.Resume()
	o.Flush()
	if got := o.Pending(); got != 30*time.Millisecond {
		t.Fatalf("flushed: %v", got)
	}
}

// While a duck holds (the voice turn from the wake word on, an announcement, a ringing timer) the
// music is set to the duck volume's step, not lowered by an amount: at volume 3 (step 9) with duck
// volume 1 the media step goes to 3, replies and chimes stay at the music's own step 9 through the
// voice lane's offset, and nothing is attenuated on top. When the duck ends the music is back at 9.
func TestDuckSetsMusicToDuckVolume(t *testing.T) {
	f := &fakeLanes{}
	o := newTestOut(f, nil, musicRate)
	p := music.NewPlayer(o, 3, 1)
	defer p.Close()
	p.Duck("voice", true)
	if f.Step() != 3 || f.offset() != 6 || o.level() != 1 {
		t.Fatalf("ducked: step %d offset %d level %v, want 3, +6 (voice at 9), 1", f.Step(), f.offset(), o.level())
	}
	if p.Volume() != 3 {
		t.Fatalf("the music's own volume moved to %d during the duck", p.Volume())
	}
	p.Duck("announce", true) // reasons nest
	p.Duck("voice", false)
	if f.Step() != 3 {
		t.Fatalf("music back up to step %d while the announcement still ducks", f.Step())
	}
	p.Duck("announce", false)
	if f.Step() != 9 || f.offset() != 0 || o.level() != 1 {
		t.Fatalf("after the duck: step %d offset %d level %v, want 9, 0, 1", f.Step(), f.offset(), o.level())
	}
}

// Music already at or below the duck volume is left as it is.
func TestDuckLeavesQuieterMusic(t *testing.T) {
	for _, vol := range []int{1, 0} {
		f := &fakeLanes{}
		o := newTestOut(f, nil, musicRate)
		p := music.NewPlayer(o, vol, 1)
		calls := f.setCalls
		p.Duck("voice", true)
		if f.Step() != 3*vol || f.offset() != 0 || o.level() != 1 {
			t.Errorf("volume %d ducked: step %d offset %d level %v, want %d, 0, 1", vol, f.Step(), f.offset(), o.level(), 3*vol)
		}
		p.Duck("voice", false)
		if f.Step() != 3*vol || f.offset() != 0 || o.level() != 1 {
			t.Errorf("volume %d after: step %d offset %d level %v", vol, f.Step(), f.offset(), o.level())
		}
		if f.Step() != 3*vol || f.setCalls-calls > 2 {
			t.Errorf("volume %d: %d media step changes", vol, f.setCalls-calls)
		}
		p.Close()
	}
}

// A volume change during the duck changes the music's own volume, which is where the music comes
// back to; until the duck ends the music stays at the duck's step (or under it), and replies follow
// the new volume.
func TestVolumeChangeDuringDuck(t *testing.T) {
	f := &fakeLanes{}
	o := newTestOut(f, nil, musicRate)
	p := music.NewPlayer(o, 3, 1)
	defer p.Close()
	p.Duck("voice", true)
	if got := p.SetVolume(6); got != 6 || p.Volume() != 6 {
		t.Fatalf("SetVolume(6) during the duck: %d, volume %d", got, p.Volume())
	}
	if f.Step() != 3 || f.offset() != 15 {
		t.Fatalf("after SetVolume(6): step %d offset %d, want 3 and +15 (voice at 18)", f.Step(), f.offset())
	}
	if got := p.Step(-6); got != 0 { // down to 0 during the duck: the music is silent, nothing raised
		t.Fatalf("Step(-6) = %d", got)
	}
	if f.Step() != 0 || f.offset() != 0 {
		t.Fatalf("at 0 during the duck: step %d offset %d, want 0 and 0", f.Step(), f.offset())
	}
	p.SetVolume(8)
	p.Duck("voice", false)
	if f.Step() != 24 || f.offset() != 0 || o.level() != 1 {
		t.Fatalf("after the duck: step %d offset %d level %v, want 24, 0, 1", f.Step(), f.offset(), o.level())
	}
}

// Duck volume 0: the music is muted while the duck holds, with the 60 ms ramp over what is queued,
// and the media step stays where replies play; afterwards the music comes back at its own volume.
func TestDuckVolumeZeroMutes(t *testing.T) {
	f := &fakeLanes{}
	o := newTestOut(f, nil, musicRate*2)
	p := music.NewPlayer(o, 3, 0)
	defer p.Close()
	full := int16(10000)
	_ = o.WritePCM(block(musicRate/2, full))
	p.Duck("voice", true)
	if f.Step() != 9 || f.offset() != 0 || o.level() != 0 {
		t.Fatalf("ducked to 0: step %d offset %d level %v, want 9, 0, muted", f.Step(), f.offset(), o.level())
	}
	q := f.bedCopy()
	if q[0] < full-10 {
		t.Fatalf("queued music jumped to %d, want a ramp from %d", q[0], full)
	}
	if mid := q[rampSamples/2]; mid <= 0 || mid >= full {
		t.Fatalf("mid-ramp %d not between 0 and %d", mid, full)
	}
	if got := q[rampSamples+10]; got != 0 {
		t.Fatalf("queued music after the ramp %d, want 0", got)
	}
	p.Duck("voice", false)
	if f.Step() != 9 || f.offset() != 0 || o.level() != 1 {
		t.Fatalf("after: step %d offset %d level %v, want 9, 0, 1", f.Step(), f.offset(), o.level())
	}
}

// An announcement and a sound floor during a duck: the music stays at the duck's step, the
// announcement plays at its own volume and the floor holds the voice lane up.
func TestDuckWithAnnouncementAndFloor(t *testing.T) {
	f := &fakeLanes{}
	o := newTestOut(f, nil, musicRate)
	p := music.NewPlayer(o, 5, 1) // step 15
	defer p.Close()
	p.Duck("announce", true)
	o.announce(8)
	if f.Step() != 3 || f.Step()+f.offset() != 24 {
		t.Fatalf("announcement: step %d voice %d, want 3 and 24", f.Step(), f.Step()+f.offset())
	}
	o.endAnnounce()
	p.Duck("announce", false)
	p.SetVolume(2) // step 6, under the floor
	p.Duck("ring", true)
	release := o.raiseFloor()
	if f.Step() != 3 || f.Step()+f.offset() != floorStep {
		t.Fatalf("ring: step %d voice %d, want 3 and %d", f.Step(), f.Step()+f.offset(), floorStep)
	}
	release()
	p.Duck("ring", false)
	if f.Step() != 6 || f.offset() != 0 {
		t.Fatalf("after: step %d offset %d", f.Step(), f.offset())
	}
}
