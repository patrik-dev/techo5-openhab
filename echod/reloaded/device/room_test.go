package device

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// level is a 20 ms frame maker at a fixed RMS.
func level(amp int16) func(int) []int16 { return func(n int) []int16 { return tone(n, amp) } }

// step is a stretch of audio at one RMS.
type step struct {
	d   time.Duration
	rms int16
}

// play feeds the steps to a capture and returns how far into the capture it ended (0: not at all).
func play(c *Capture, steps ...step) time.Duration {
	var at time.Duration
	for _, s := range steps {
		ended, in := addFrames(c, s.d, level(s.rms))
		if ended {
			return at + in
		}
		at += s.d
	}
	return 0
}

// A distant, quiet "weiter" in a quiet room: 400 ms at about 400 RMS. The room's own noise sits above
// 0.3 of that peak, so the relative rule alone never ends the turn (the field turns that ran to
// max_listen); the room rule ends it within a second of the last word.
func TestQuietWordEndsSoonAfterSpeech(t *testing.T) {
	for _, room := range []int16{80, 140} {
		te := captureEnd(false, int(room))
		c := NewCapture(6*time.Second, te.Feed)
		speechEnd := afterChime + 300*time.Millisecond + 400*time.Millisecond
		at := play(c, step{afterChime, room}, step{300 * time.Millisecond, room}, step{400 * time.Millisecond, 400}, step{3 * time.Second, room})
		if at == 0 {
			t.Fatalf("room %d: quiet word never ended", room)
		}
		if at < speechEnd || at-speechEnd > time.Second {
			t.Errorf("room %d: ended %v after the word (at %v)", room, at-speechEnd, at)
		}
		if room == 140 && te.Reason() != endRoom {
			t.Errorf("room %d: ended by %q, want %q", room, te.Reason(), endRoom)
		}
	}
}

// relativeOnly is the end detector as it was before the room rule: the endpoint detector alone.
func relativeOnly() *turnEnd {
	te := captureEnd(false, noRoom)
	te.room = roomRule{room: noRoom, fixed: true, floor: -1} // a fixed unknown level: never fires
	return te
}

// Without a room estimate (fresh boot) the quietest window of the turn stands in for the room: the
// same quiet word in the 140 room ends soon, where the relative rule alone never ends it.
func TestNoRoomEstimateUsesTurnFloor(t *testing.T) {
	seq := []step{{afterChime, 140}, {300 * time.Millisecond, 140}, {400 * time.Millisecond, 400}, {3 * time.Second, 140}}
	if at := play(NewCapture(6*time.Second, relativeOnly().Feed), seq...); at != 0 {
		t.Fatalf("the relative rule alone ended at %v: the test no longer shows the blind spot", at)
	}
	te := captureEnd(false, noRoom)
	speechEnd := afterChime + 700*time.Millisecond
	if at := play(NewCapture(6*time.Second, te.Feed), seq...); at == 0 || at-speechEnd > time.Second || te.Reason() != endRoom {
		t.Errorf("ended at %v by %q", at, te.Reason())
	}
	// The plain case still ends by the relative rule.
	te = captureEnd(false, noRoom)
	if at := play(NewCapture(6*time.Second, te.Feed), step{afterChime, 50}, step{time.Second, 3000}, step{2 * time.Second, 50}); at == 0 || te.Reason() != endRelative {
		t.Errorf("ended at %v by %q", at, te.Reason())
	}
}

// Music played loud before "Alexa" and is ducked during the turn. The meter leaves the music out
// (no estimate), and the turn's own floor, with the music ducked, takes its place: a quiet "weiter"
// ends within a second. An estimate taken with the music in (900) is above roomMax and does the same.
func TestMusicRoomDuckedDuringTurn(t *testing.T) {
	var m roomMeter
	for range 225 { // 4.5 s of music
		m.feed(tone(frameLen, 900), true)
	}
	for range 75 { // "Alexa" over the music
		m.feed(tone(frameLen, 2500), true)
	}
	room := m.level(roomSkipWake)
	if room != noRoom {
		t.Fatalf("level %d with only music in the history", room)
	}
	for _, r := range []int{room, 900} {
		te := captureEnd(false, r)
		speechEnd := afterChime + 300*time.Millisecond + 400*time.Millisecond
		at := play(NewCapture(6*time.Second, te.Feed), step{afterChime, 120}, step{300 * time.Millisecond, 120}, step{400 * time.Millisecond, 400}, step{3 * time.Second, 120})
		if at == 0 || at < speechEnd || at-speechEnd > time.Second {
			t.Errorf("room %d: ended at %v by %q, %v after the word", r, at, te.Reason(), at-speechEnd)
		}
	}
}

// A speaker only 1.8 times as loud as the room is heard by the room rule, and a 400 ms pause in the
// middle of their sentence does not end the turn.
func TestSpeakerJustAboveRoom(t *testing.T) {
	te := captureEnd(false, 200)
	c := NewCapture(6*time.Second, te.Feed)
	if at := play(c, step{afterChime, 200}, step{600 * time.Millisecond, 360}, step{400 * time.Millisecond, 200}, step{600 * time.Millisecond, 360}); at != 0 {
		t.Fatalf("ended at %v, in the sentence", at)
	}
	if at := play(c, step{3 * time.Second, 200}); at == 0 || at > time.Second || te.Reason() != endRoom {
		t.Errorf("after the sentence: ended at %v by %q", at, te.Reason())
	}
}

// A room as loud as a television (600 to 800 RMS) is no quiet room: the room rule stays out and the
// turn ends exactly where the relative rule alone ends it.
func TestTVRoomEndsAsBefore(t *testing.T) {
	tv := []step{{afterChime, 700}, {200 * time.Millisecond, 650}, {1200 * time.Millisecond, 1500}, {100 * time.Millisecond, 800},
		{600 * time.Millisecond, 1500}, {300 * time.Millisecond, 700}, {200 * time.Millisecond, 400}, {3 * time.Second, 350}}
	ref := play(NewCapture(8*time.Second, relativeOnly().Feed), tv...)
	for _, room := range []int{noRoom, 600, 700, 800} {
		te := captureEnd(false, room)
		if at := play(NewCapture(8*time.Second, te.Feed), tv...); at != ref {
			t.Errorf("room %d: ended at %v, without the room rule at %v", room, at, ref)
		}
	}
}

// A pause of 400 ms between two quiet words does not end the turn; the quiet after the second does.
func TestPauseBetweenWordsDoesNotEnd(t *testing.T) {
	te := captureEnd(false, 140)
	c := NewCapture(6*time.Second, te.Feed)
	if at := play(c, step{afterChime, 140}, step{400 * time.Millisecond, 400}, step{400 * time.Millisecond, 140}, step{400 * time.Millisecond, 450}); at != 0 {
		t.Fatalf("ended at %v, in the pause or the second word", at)
	}
	if at := play(c, step{2 * time.Second, 140}); at == 0 || at > time.Second {
		t.Errorf("after the second word: ended at %v", at)
	}
}

// A click or a short cough alone is not someone speaking: the room rule does not end on it. (The
// relative rule may, as before: after a second of quiet a click is the loudest thing heard.)
func TestCoughOrClickAloneDoesNotEnd(t *testing.T) {
	for _, d := range []time.Duration{100 * time.Millisecond, 200 * time.Millisecond} {
		r := newRoomRule(80)
		n := 0
		for range 10 {
			n += b2i(r.window(80))
		}
		for range int(d / (100 * time.Millisecond)) {
			n += b2i(r.window(3000))
		}
		for range 30 {
			n += b2i(r.window(80))
		}
		if n != 0 {
			t.Errorf("%v of noise: the room rule ended", d)
		}
		seq := []step{{afterChime, 80}, {time.Second, 80}, {d, 3000}, {3 * time.Second, 80}}
		te := captureEnd(false, 80)
		at := play(NewCapture(6*time.Second, te.Feed), seq...)
		if ref := play(NewCapture(6*time.Second, relativeOnly().Feed), seq...); at != ref || te.Reason() == endRoom {
			t.Errorf("%v of noise: ended at %v by %q, without the room rule at %v", d, at, te.Reason(), ref)
		}
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// The room rule respects the chime's deafness and, in a follow-up, waits like the rest for someone
// to be heard.
func TestRoomRuleDeafAndFollowUp(t *testing.T) {
	te := captureEnd(true, 80)
	c := NewCapture(6*time.Second, te.Feed)
	if at := play(c, step{300 * time.Millisecond, 6000}, step{2 * time.Second, 80}); at != 0 {
		t.Fatalf("follow-up ended at %v before an answer", at)
	}
	if at := play(c, step{500 * time.Millisecond, 400}, step{2 * time.Second, 80}); at == 0 || at > 1500*time.Millisecond {
		t.Errorf("follow-up answer ended at %v", at)
	}
}

func TestRoomMeterFreshBootHasNoEstimate(t *testing.T) {
	var m roomMeter
	for range 20 { // 400 ms: too few windows
		m.feed(tone(frameLen, 80), false)
	}
	if got := m.level(roomSkipWake); got != noRoom {
		t.Errorf("level %d after 400 ms", got)
	}
}

// The windows that hold "Alexa" are left out, a word or two said in the room before do not raise the
// estimate (a low percentile), and windows while the Show sounds (and just after) are not used.
func TestRoomMeterLevel(t *testing.T) {
	var m roomMeter
	feed := func(d time.Duration, amp int16, sounding bool) {
		for range int(d / (20 * time.Millisecond)) {
			m.feed(tone(frameLen, amp), sounding)
		}
	}
	feed(2*time.Second, 2000, true) // a reply playing: not the room
	feed(2*time.Second, 90, false)
	feed(500*time.Millisecond, 1200, false) // someone in the room
	feed(500*time.Millisecond, 90, false)
	feed(1500*time.Millisecond, 3000, false) // "Alexa"
	if got := m.level(roomSkipWake); got < 85 || got > 95 {
		t.Errorf("level %d, want about 90", got)
	}
	if got := m.level(0); got < 85 || got > 95 {
		t.Errorf("level without skip %d, want about 90 (low percentile)", got)
	}
	// Only the Show sounding in the history: no estimate.
	var s roomMeter
	for range 300 {
		s.feed(tone(frameLen, 500), true)
	}
	if got := s.level(0); got != noRoom {
		t.Errorf("level %d from the Show's own sound", got)
	}
}

func TestCaptureTrack(t *testing.T) {
	c := NewCapture(10*time.Second, nil)
	addFrames(c, 300*time.Millisecond, level(120))
	addFrames(c, 200*time.Millisecond, level(1500))
	if got := c.Track(); got != "120,120,120,1500,1500" {
		t.Errorf("track %q", got)
	}
	addFrames(c, 9*time.Second, level(7))
	if n := strings.Count(c.Track(), ",") + 1; n != trackMax {
		t.Errorf("track has %d values, want the cap %d", n, trackMax)
	}
}

// feedTrack feeds a capture one 100 ms window per value of track (RMS, from the capture's start,
// deaf part included, as the "capture done" log has it) and returns how far in it ended (0: not).
func feedTrack(c *Capture, track []int16) time.Duration {
	var at time.Duration
	for _, v := range track {
		ended, in := addFrames(c, 100*time.Millisecond, level(v))
		if ended {
			return at + in
		}
		at += 100 * time.Millisecond
	}
	return 0
}

// trackOf parses a log's rms track.
func trackOf(t *testing.T, s string) []int16 {
	t.Helper()
	var out []int16
	for _, f := range strings.Split(s, ",") {
		n, err := strconv.Atoi(f)
		if err != nil {
			t.Fatalf("track %q: %v", s, err)
		}
		out = append(out, int16(n))
	}
	return out
}

// Field turn A: "Stopp" with music playing, ducked during the turn. The log ended it by the room rule
// at 4200 ms (room_rms -1, floor_rms 53, peak_rms 2223). Speech is over at window 9; after it the
// ducked music's residual (76 to 180) sits above 1.4 times the floor, and the relative rule never
// ends (only two windows reach half of 2223). Near also counts relative to the speaker (a tenth of
// the peak), so the turn ends about 0.7 s after the word. The log's track is verbatim up to the
// "...", the rest of it (the log: "continues ~80-180") is filled in with values of that range,
// the 53 of its floor among them.
func TestFieldStoppWithDuckedMusic(t *testing.T) {
	track := trackOf(t, "227,151,277,191,1049,1183,2223,752,419,202,125,141,139,180,122,137,117,76,125,87,130,131,125,"+
		"53,96,140,118,180,82,125,131,104,160,93,121,147,88,176,110,129,99,135,154,80,117,141,102,168,90,125,138,111,150,84")
	if at := feedTrack(NewCapture(6*time.Second, relativeOnly().Feed), track); at != 0 {
		t.Fatalf("the relative rule alone ended at %v: the track no longer shows the field case", at)
	}
	te := captureEnd(false, noRoom)
	at := feedTrack(NewCapture(6*time.Second, te.Feed), track)
	if at < 1500*time.Millisecond || at > 1900*time.Millisecond || te.Reason() != endRoom || te.Armed() != armedSpeech {
		t.Errorf("ended at %v by %q armed %q, want about 1.7 s by %q armed %q", at, te.Reason(), te.Armed(), endRoom, armedSpeech)
	}
}

// Field turn B: "Pause" said with or right after the chime, inside the deaf part, then only the room
// (room_rms -1, floor 38, peak 62): the log ran to max_listen at 6000 ms. The deaf windows well above
// the room arm the rule, and a turn armed by them alone ends after 1.5 s back at the room's level.
// The track is verbatim up to the "...", then the room as it was.
func TestFieldPauseInDeafPart(t *testing.T) {
	track := trackOf(t, "449,538,305,120,67,59,53,49,60,62,58,53,62,45,42,39,43,"+
		"41,47,52,44,40,58,49,38,46,55,43,50,61,42,39,48,57,44,51,40,46,53,60,41,47,52,38,49,56,43,40,58,45,50,62,44,39,47,55,42,48,51,46,40,57")
	te := captureEnd(false, noRoom)
	at := feedTrack(NewCapture(6*time.Second, te.Feed), track)
	if at < 1900*time.Millisecond || at > 2100*time.Millisecond || te.Reason() != endRoom || te.Armed() != armedDeaf {
		t.Errorf("ended at %v by %q armed %q, want about 2.0 s by %q armed %q", at, te.Reason(), te.Armed(), endRoom, armedDeaf)
	}
}

// The chime's echo can be as loud as a word in the deaf part. Someone who waits for the chime and
// then pauses 1.2 s before speaking is not cut off: a turn armed only by the deaf part waits 1.5 s.
// Once they speak, the turn ends as usual, about 0.7 s after them.
func TestChimeEchoThenLatePauseNotCut(t *testing.T) {
	for _, room := range []int{60, noRoom} {
		te := captureEnd(false, room)
		c := NewCapture(6*time.Second, te.Feed)
		if at := play(c, step{afterChime, 600}, step{1200 * time.Millisecond, 60}, step{600 * time.Millisecond, 400}); at != 0 {
			t.Fatalf("room %d: ended at %v, before or in the speech", room, at)
		}
		if at := play(c, step{3 * time.Second, 60}); at == 0 || at > time.Second || te.Armed() != armedSpeech {
			t.Errorf("room %d: after the speech ended at %v by %q armed %q", room, at, te.Reason(), te.Armed())
		}
	}
}

// Near the room counts relative to the speaker too, but far below them: a sentence whose tail is
// 12 dB below its loudest part (a quarter) is still the speaker for the room rule, also over ducked
// music. (The relative rule's own Off, 0.3 of the peak, is 10.5 dB: it ends such a tail by itself.)
func TestSentenceTailNotCut(t *testing.T) {
	for _, room := range []int{60, noRoom} {
		r := newRoomRule(room)
		for range 5 {
			if r.window(2000) {
				t.Fatalf("room %d: ended in the sentence", room)
			}
		}
		for range 15 {
			if r.window(500) {
				t.Fatalf("room %d: ended in the sentence's tail", room)
			}
		}
		n := 0
		for n < 30 && !r.window(150) {
			n++
		}
		if n+1 != roomQuiet {
			t.Errorf("room %d: ended %d windows after the sentence, want %d", room, n+1, roomQuiet)
		}
	}
}

// A follow-up's deaf part is the tail of the Show's own reply: it never arms the room rule.
func TestFollowUpDeafPartDoesNotArm(t *testing.T) {
	te := captureEnd(true, 60)
	c := NewCapture(6*time.Second, te.Feed)
	play(c, step{afterChime, 3000}, step{2 * time.Second, 60})
	if te.Armed() != armedNone {
		t.Errorf("armed %q by the reply's tail", te.Armed())
	}
}

// A bang (a door, a cup, a cough) is no speaker's peak: near the room is not lifted by one window
// far above the rest, so a soft distant speaker after it (the "weiter" case) is not taken for the
// room and cut in their sentence; the turn ends within a second after them.
func TestBangDoesNotLiftNear(t *testing.T) {
	for _, room := range []int{60, noRoom} {
		te := captureEnd(false, room)
		c := NewCapture(6*time.Second, te.Feed)
		speech := []step{{afterChime, 60}, {100 * time.Millisecond, 5000}, {200 * time.Millisecond, 60},
			{400 * time.Millisecond, 400}, {200 * time.Millisecond, 60}, {500 * time.Millisecond, 400}, {200 * time.Millisecond, 60}, {200 * time.Millisecond, 400}}
		if at := play(c, speech...); at != 0 {
			t.Fatalf("room %d: ended at %v by %q, in the speech after the bang", room, at, te.Reason())
		}
		if at := play(c, step{3 * time.Second, 60}); at == 0 || at > time.Second {
			t.Errorf("room %d: after the speech ended at %v by %q", room, at, te.Reason())
		}
	}
}
