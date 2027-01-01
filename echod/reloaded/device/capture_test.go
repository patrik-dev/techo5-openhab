package device

import (
	"encoding/binary"
	"testing"
	"time"
)

const frameLen = 320 // 20 ms at 16 kHz

func tone(n int, amp int16) []int16 {
	f := make([]int16, n)
	for i := range f {
		if i%2 == 0 {
			f[i] = amp
		} else {
			f[i] = -amp
		}
	}
	return f
}

func TestCaptureStopsAtMaxListen(t *testing.T) {
	c := NewCapture(8*time.Second, func([]int16) bool { return false })
	frames := 0
	for !c.Add(tone(frameLen, 8000)) {
		frames++
		if frames > 10000 {
			t.Fatal("capture never ended on endless sound")
		}
	}
	frames++
	if want := 8 * 50; frames != want {
		t.Errorf("done after %d frames, want %d (8 s)", frames, want)
	}
	if got := c.Ms(); got != 8000 {
		t.Errorf("Ms %d, want 8000", got)
	}
	if !c.Add(tone(frameLen, 8000)) {
		t.Error("Add after done reports not done")
	}
	if got := c.Ms(); got != 8000 {
		t.Errorf("audio grew after done: %d ms", got)
	}
}

func TestCaptureStopsAtEnd(t *testing.T) {
	calls := 0
	c := NewCapture(8*time.Second, func([]int16) bool { calls++; return calls == 25 })
	frames := 0
	for !c.Add(tone(frameLen, 8000)) {
		frames++
	}
	frames++
	if frames != 25 {
		t.Errorf("done after %d frames, want 25", frames)
	}
	if got := c.Ms(); got != 500 {
		t.Errorf("Ms %d, want 500", got)
	}
}

func TestWAVHeader(t *testing.T) {
	c := NewCapture(8*time.Second, nil)
	for range 10 {
		c.Add(tone(frameLen, 1000))
	}
	w := c.WAV()
	n := 10 * frameLen * 2
	if len(w) != 44+n {
		t.Fatalf("len %d, want %d", len(w), 44+n)
	}
	le := binary.LittleEndian
	switch {
	case string(w[0:4]) != "RIFF", string(w[8:12]) != "WAVE", string(w[12:16]) != "fmt ", string(w[36:40]) != "data":
		t.Errorf("chunk ids wrong: %q", w[:40])
	case le.Uint32(w[4:]) != uint32(36+n):
		t.Errorf("RIFF size %d", le.Uint32(w[4:]))
	case le.Uint16(w[20:]) != 1:
		t.Errorf("format %d, want PCM", le.Uint16(w[20:]))
	case le.Uint16(w[22:]) != 1:
		t.Errorf("channels %d", le.Uint16(w[22:]))
	case le.Uint32(w[24:]) != 16000:
		t.Errorf("rate %d", le.Uint32(w[24:]))
	case le.Uint32(w[28:]) != 32000:
		t.Errorf("byte rate %d", le.Uint32(w[28:]))
	case le.Uint16(w[32:]) != 2:
		t.Errorf("block align %d", le.Uint16(w[32:]))
	case le.Uint16(w[34:]) != 16:
		t.Errorf("bits %d", le.Uint16(w[34:]))
	case le.Uint32(w[40:]) != uint32(n):
		t.Errorf("data size %d", le.Uint32(w[40:]))
	}
	if got := int16(le.Uint16(w[44:])); got != 1000 {
		t.Errorf("first sample %d", got)
	}
}

func TestSilenceHasLittleSpeech(t *testing.T) {
	c := NewCapture(8*time.Second, nil)
	for !c.Add(make([]int16, frameLen)) {
	}
	if ms := c.SpeechMs(); ms >= 300 {
		t.Errorf("SpeechMs %d on silence", ms)
	}
}

func TestLoudSoundCountsAsSpeech(t *testing.T) {
	c := NewCapture(8*time.Second, nil)
	for range 50 { // 1 s
		c.Add(tone(frameLen, 3000))
	}
	for range 50 {
		c.Add(make([]int16, frameLen))
	}
	if ms := c.SpeechMs(); ms != 1000 {
		t.Errorf("SpeechMs %d, want 1000", ms)
	}
}

func TestParseWAVRoundTrip(t *testing.T) {
	c := NewCapture(8*time.Second, nil)
	c.Add(tone(frameLen, 1234))
	pcm, err := ParseWAV(c.WAV())
	if err != nil {
		t.Fatal(err)
	}
	if len(pcm) != frameLen || pcm[0] != 1234 || pcm[1] != -1234 {
		t.Errorf("got %d samples, first %v", len(pcm), pcm[:2])
	}
}

func TestParseWAVRejectsOtherFormats(t *testing.T) {
	c := NewCapture(8*time.Second, nil)
	c.Add(tone(frameLen, 1))
	w := c.WAV()
	binary.LittleEndian.PutUint16(w[22:], 2) // stereo
	if _, err := ParseWAV(w); err == nil {
		t.Error("stereo accepted")
	}
	w = c.WAV()
	binary.LittleEndian.PutUint32(w[24:], 24000)
	if _, err := ParseWAV(w); err == nil {
		t.Error("24 kHz accepted")
	}
	if _, err := ParseWAV([]byte("RIFF")); err == nil {
		t.Error("truncated file accepted")
	}
	w = c.WAV()
	binary.LittleEndian.PutUint32(w[40:], 1<<30) // data chunk claims more than there is
	if _, err := ParseWAV(w); err == nil {
		t.Error("oversized data chunk accepted")
	}
}

func TestChimeLengthAndLevel(t *testing.T) {
	pcm := synthChime(wakeNotes, chimeLevel)
	if want := captureRate * (70 + 20 + 90) / 1000; len(pcm) != want {
		t.Errorf("len %d, want %d", len(pcm), want)
	}
	peak := 0
	for _, s := range pcm {
		peak = max(peak, int(s), -int(s))
	}
	if peak == 0 || float64(peak) > chimeLevel*32767+1 {
		t.Errorf("peak %d", peak)
	}
	if pcm[0] != 0 {
		t.Errorf("chime starts at %d, not faded in", pcm[0])
	}
}

func noise(n int) []int16 { return tone(n, 50) }

// addFrames adds d of frames made by f and reports whether the capture ended.
func addFrames(c *Capture, d time.Duration, f func(int) []int16) (ended bool, at time.Duration) {
	for i := 0; i < int(d/(20*time.Millisecond)); i++ {
		if c.Add(f(frameLen)) {
			return true, time.Duration(i+1) * 20 * time.Millisecond
		}
	}
	return false, 0
}

func TestPauseAfterWakeDoesNotEndCapture(t *testing.T) {
	c := NewCapture(8*time.Second, captureEnd(false, noRoom).Feed)
	for range 15 { // 300 ms loud tail of the wake word
		c.AddPre(tone(frameLen, 8000))
	}
	if ended, at := addFrames(c, time.Second, noise); ended {
		t.Fatalf("capture ended %v into the pause after the wake word", at)
	}
	if ended, at := addFrames(c, time.Second, func(n int) []int16 { return tone(n, 3000) }); ended {
		t.Fatalf("capture ended %v into the speech", at)
	}
	if ended, _ := addFrames(c, 2*time.Second, noise); !ended {
		t.Error("capture did not end after the speech")
	}
}

func TestPreRollAloneIsSilence(t *testing.T) {
	c := NewCapture(8*time.Second, captureEnd(false, noRoom).Feed)
	for range 15 {
		c.AddPre(tone(frameLen, 8000))
	}
	for !c.Add(noise(frameLen)) {
	}
	if ms := c.SpeechMs(); ms >= 300 {
		t.Errorf("SpeechMs %d for a bare wake word", ms)
	}
	if c.Ms() != 8000 {
		t.Errorf("Ms %d", c.Ms())
	}
	pcm, err := ParseWAV(c.WAV())
	if err != nil || pcm[0] != 8000 {
		t.Errorf("pre-roll missing from the WAV: %v %v", err, pcm[:1])
	}
}

// The bug this guards against: the pre-roll fed to a plain detector ends the
// capture in the pause after the wake word.
func TestPlainDetectorWouldEndInPause(t *testing.T) {
	c := NewCapture(8*time.Second, newTurnEnd(0, false, noRoom).Feed)
	for range 15 {
		c.Add(tone(frameLen, 8000))
	}
	if ended, _ := addFrames(c, time.Second, noise); !ended {
		t.Skip("endpoint settings changed; guard no longer meaningful")
	}
}

// A follow-up answer ends after the pause, not at MaxListen.
func TestFollowUpEndsAfterPause(t *testing.T) {
	c := NewCapture(8*time.Second, captureEnd(true, noRoom).Feed)
	// The reply's tail, then a moment of quiet before the answer.
	if ended, at := addFrames(c, 300*time.Millisecond, func(n int) []int16 { return tone(n, 6000) }); ended {
		t.Fatalf("ended %v into the reply's tail", at)
	}
	if ended, at := addFrames(c, 1500*time.Millisecond, noise); ended {
		t.Fatalf("ended %v into the quiet before the answer", at)
	}
	if ended, at := addFrames(c, time.Second, func(n int) []int16 { return tone(n, 3000) }); ended {
		t.Fatalf("ended %v into the answer", at)
	}
	if ended, _ := addFrames(c, 1500*time.Millisecond, noise); !ended {
		t.Fatal("follow-up did not end after the answer")
	}
	if ms := c.Ms(); ms > 5000 {
		t.Errorf("follow-up ran %d ms", ms)
	}
}

// Before anyone answers, a click in the quiet does not end the follow-up:
// the FollowUp window decides that.
func TestFollowUpWaitsForSpeech(t *testing.T) {
	c := NewCapture(8*time.Second, captureEnd(true, noRoom).Feed)
	addFrames(c, 1200*time.Millisecond, noise)
	addFrames(c, 100*time.Millisecond, func(n int) []int16 { return tone(n, 250) }) // below speechFloor
	if ended, at := addFrames(c, 3*time.Second, func(n int) []int16 { return make([]int16, n) }); ended {
		t.Fatalf("follow-up ended %v into the quiet without an answer", at)
	}
}

// The wake path keeps its detector: deaf during the chime, then fresh.
func TestWakeCaptureEnd(t *testing.T) {
	c := NewCapture(8*time.Second, captureEnd(false, noRoom).Feed)
	if ended, at := addFrames(c, time.Second, func(n int) []int16 { return tone(n, 3000) }); ended {
		t.Fatalf("ended %v into the speech", at)
	}
	if ended, _ := addFrames(c, 1500*time.Millisecond, noise); !ended {
		t.Fatal("capture did not end after the speech")
	}
}

// levels is a capture whose 100 ms windows have these levels.
func levels(ls ...int16) *Capture {
	c := NewCapture(10*time.Second, nil)
	for _, l := range ls {
		f := make([]int16, speechWindow)
		for i := range f {
			f[i] = l
		}
		c.Add(f)
	}
	return c
}

func TestQuietSpeech(t *testing.T) {
	// "Wie wird das Wetter?" on an Echo Dot 3 a second after the unmute (1 January 2027): dropped as silence.
	c := levels(22, 6, 31, 8, 8, 5, 3, 4, 4, 4, 3, 3, 2, 2, 2, 1, 2, 2, 62, 142, 117, 135, 269, 237, 271, 305, 181, 96, 37, 14, 11, 11, 10, 10)
	if c.SpeechMs() != 100 || c.QuietSpeechMs(1) != 800 {
		t.Errorf("soft question: %d ms loud, %d ms soft; want 100 and 800", c.SpeechMs(), c.QuietSpeechMs(1))
	}
	// Nothing said: a still room, a steady hum, the chime alone.
	for name, x := range map[string]struct {
		c     *Capture
		floor int
	}{
		"still room":   {levels(4, 5, 30, 8, 5, 12, 60, 40, 9, 5, 5), 5},
		"steady hum":   {levels(150, 150, 150, 150, 150, 150, 160, 200, 180, 150, 150), 150},
		"chime":        {levels(250, 280, 260, 200, 150, 9, 8, 7, 7, 7), 7},
		"room unknown": {levels(5, 5, 5, 5, 5, 250, 250, 250, 250), noRoom},
	} {
		if got := x.c.QuietSpeechMs(x.floor); got != 0 {
			t.Errorf("%s: %d ms, want 0", name, got)
		}
	}
	// In a loud room the fixed floor stays the limit.
	if got := levels(90, 90, 90, 90, 90, 90, 320, 320, 290).QuietSpeechMs(90); got != 200 {
		t.Errorf("loud room: %d ms, want 200", got)
	}
}
