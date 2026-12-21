package device

import "math"

// The room rule: a second way for a turn to end, next to the endpoint detector's relative one.
//
// The relative rule (internal/lib/endpoint) ends a turn once the level has fallen well below the
// speaker's own loudest window, which keeps a television or people talking in the room from holding
// the turn open. It has a blind spot: a speaker who is quiet because they are far away, or says one
// short word ("weiter", "Pause"), sets a low peak, and the room's own noise then sits above 0.3 of it.
// The owner's turns of that kind all ran to max_listen.
//
// So the level of the room is measured while nobody talks to the Show and nothing plays on it
// (roomMeter), and a turn also ends once the speaker, clearly heard above that level, has been back
// near it for roomQuiet windows. Near also counts relative to the speaker, far below them
// (roomNearPeak): with music ducked during the turn, what is left of it sits above 1.4 times the
// turn's floor long after a short word ("Stopp" ran to 4.2 s). Someone who speaks with the chime,
// in the part the end detector is deaf for, arms the rule from there ("Pause" ran to max_listen);
// as the chime's echo can be as loud, a turn armed only that way waits roomQuietDeaf, so whoever
// waits for the chime and pauses before speaking is not cut off. Without a usable measurement (fresh boot, music before the wake
// word) the quietest window of the turn itself stands in for it. The rule only applies in a quiet
// room (at most roomMax): in a loud one (television, radio) it stays out, and the turn ends exactly
// as before. Whichever rule fires first ends the turn; the room rule
// only adds an end, it never holds a turn open.

const (
	// noRoom is a room level that is not known (fresh boot, or the history holds only the Show's own
	// sound): the room rule stays out.
	noRoom = -1

	// roomWindows is how much history the meter keeps, in speech windows (4.5 s).
	roomWindows = 45
	// roomSkipWake is how many of the newest windows a wake word's estimate leaves out: they hold
	// "Alexa" itself.
	roomSkipWake = 15
	// roomMinWindows is how many usable windows an estimate needs.
	roomMinWindows = 10
	// roomTail is how many windows after the Show's voice lane played are still not the room (the
	// speaker's queue empties before the last of it has sounded).
	roomTail = 3

	// roomMax is the loudest room the rule applies in: a room that itself reaches speechFloor is no
	// quiet room.
	roomMax = speechFloor
	// roomLoud is how many times the room level a window has to reach to count as the speaker
	// (and at least speechFloor, the level that counts as speech for the silence check).
	roomLoud = 1.7
	// roomNear is how many times the room level a window may reach and still count as the room.
	roomNear = 1.4
	// roomNearMin is the least that counts as near the room: with a near-silent microphone 1.6 times
	// the room would ask for less than a breath.
	roomNearMin = 100
	// roomSpeech is how many windows of the speaker have to have been heard before the rule can end
	// the turn: a click or a short cough is not a request (as endpoint.Default.Speech).
	roomSpeech = 3
	// roomNearPeak is how many times the speaker's loudest window (after the deaf part) a window may
	// reach and still count as the room: 0.1 is 20 dB below the speaker, well under the tail of a
	// sentence (about 12 dB down, 0.25) and under the relative rule's own 0.3, so it ends no turn
	// the relative rule would hold open for the speaker, only the ones it misses because a word
	// reached its 0.5 too seldom (a short "Stopp" over ducked music: 76 to 180 against 2223).
	roomNearPeak = 0.1
	// roomQuiet is how many windows in a row near the room end the turn: longer than a pause between
	// words (about 400 ms), and a little longer than the relative rule's 600 ms.
	roomQuiet = 7
	// roomQuietDeaf is how many such windows end a turn the deaf part alone armed: the chime's echo
	// may be what armed it, so someone who waits for the chime and pauses up to 1.5 s before
	// speaking is still heard.
	roomQuietDeaf = 15
)

// How the room rule was armed, for the log.
const (
	armedNone   = "none"   // not (yet): no speaker heard above the room
	armedSpeech = "speech" // by windows after the deaf part
	armedDeaf   = "deaf"   // only with windows of the deaf part (said with the chime, or its echo)
)

// roomMeter keeps the level of the room from the microphone while no capture runs. It costs a
// multiply-add per sample and a slot per 100 ms; nothing is allocated.
type roomMeter struct {
	sum   float64
	n     int
	loud  bool // the Show's voice lane sounded in the window being filled
	tail  int  // windows still to leave out after it did
	hist  [roomWindows]int32
	next  int // slot the next window goes into
	count int // windows in hist (up to roomWindows)
}

// feed takes a frame of the microphone; sounding reports that the Show plays something (a reply, a
// chime, music): such windows are the Show, not the room. Music above all: it is ducked during the
// turn, so a room measured with it would be far louder than the turn's.
func (m *roomMeter) feed(frame []int16, sounding bool) {
	m.loud = m.loud || sounding
	for _, v := range frame {
		m.sum += float64(v) * float64(v)
		m.n++
		if m.n < speechWindow {
			continue
		}
		rms := int32(math.Sqrt(m.sum / speechWindow))
		m.sum, m.n = 0, 0
		skip := m.loud
		if skip {
			m.tail = roomTail
		} else if m.tail > 0 {
			m.tail--
			skip = true
		}
		if skip {
			rms = -1 // not usable
		}
		m.loud = false
		m.hist[m.next] = rms
		m.next = (m.next + 1) % roomWindows
		m.count = min(m.count+1, roomWindows)
	}
}

// level is the room's level in RMS from the history, leaving out the newest skip windows, or noRoom.
// It is a low percentile (the 20th) of the usable windows: a word said in the room or a door does
// not raise it.
func (m *roomMeter) level(skip int) int {
	var v [roomWindows]int32
	k := 0
	for i := 0; i < m.count-skip; i++ {
		x := m.hist[(m.next-m.count+i+2*roomWindows)%roomWindows]
		if x < 0 {
			continue
		}
		j := k // insertion sort: at most 45 values, once per capture
		for ; j > 0 && v[j-1] > x; j-- {
			v[j] = v[j-1]
		}
		v[j] = x
		k++
	}
	if k < roomMinWindows {
		return noRoom
	}
	return int(v[k/5])
}

// roomRule is the room rule for one turn (see the top of this file). Its level is the room's
// estimate from before the turn when there is a usable one (0 to roomMax); otherwise (fresh boot,
// music playing before the wake word, a loud room) it is the floor of the turn itself: the quietest
// window after the deaf part, by then with the music ducked. With either, a level above roomMax
// leaves the rule out.
type roomRule struct {
	room  int     // the estimate it started with, or noRoom
	fixed bool    // room is the level; otherwise floor is
	floor float64 // quietest window so far, -1 before the first

	// The level can fall while the turn runs (floor), and with it both thresholds, so the rule keeps
	// what it needs to judge again: the three loudest windows, those of the deaf part, and the last
	// roomQuietDeaf windows.
	top   [roomSpeech]float64    // loudest windows after the deaf part, descending
	deaf  [roomSpeech]float64    // loudest windows of the deaf part, descending
	last  [roomQuietDeaf]float64 // the newest windows, a ring
	n     int                    // windows seen after the deaf part
	armed string                 // armedNone, armedSpeech or armedDeaf, as last judged
}

func newRoomRule(room int) roomRule {
	return roomRule{room: room, fixed: room >= 0 && room <= roomMax, floor: -1, armed: armedNone}
}

// Armed is how the rule was armed when it last judged (armedNone, armedSpeech, armedDeaf).
func (r *roomRule) Armed() string { return r.armed }

// insertTop puts v into a descending top list.
func insertTop(top *[roomSpeech]float64, v float64) {
	for i := range top {
		if v > top[i] {
			copy(top[i+1:], top[i:len(top)-1])
			top[i] = v
			return
		}
	}
}

// deafWindow takes one speech window's RMS from the deaf part: it is not the room, nor the speaker's
// peak, but may count as the speaker heard (see the top of this file).
func (r *roomRule) deafWindow(rms float64) { insertTop(&r.deaf, rms) }

// Level is the room level the rule judges by now, or noRoom while it is out.
func (r *roomRule) Level() int {
	l := r.floor
	if r.fixed {
		l = float64(r.room)
	}
	if l < 0 || l > roomMax {
		return noRoom
	}
	return int(l)
}

// Floor is the quietest window of the turn so far, or noRoom.
func (r *roomRule) Floor() int {
	if r.floor < 0 {
		return noRoom
	}
	return int(r.floor)
}

// window takes one speech window's RMS (after the deaf part) and reports whether the turn is over
// by the room rule: the speaker heard in at least roomSpeech windows, and the last roomQuiet windows
// all back near the room.
func (r *roomRule) window(rms float64) bool {
	if r.floor < 0 || rms < r.floor {
		r.floor = rms
	}
	insertTop(&r.top, rms)
	r.last[r.n%roomQuietDeaf] = rms
	r.n++
	l := r.Level()
	if l == noRoom {
		r.armed = armedNone
		return false
	}
	loud := max(roomLoud*float64(l), speechFloor)
	quiet := roomQuiet
	switch {
	case r.top[roomSpeech-1] >= loud:
		r.armed = armedSpeech
	case r.loud(loud) >= roomSpeech:
		r.armed, quiet = armedDeaf, roomQuietDeaf
	default:
		r.armed = armedNone
		return false
	}
	if r.n < quiet {
		return false
	}
	// The speaker's peak is the loudest window, unless it stands more than twice above the next one:
	// then it is a bang (a door, a cup, a cough), and a soft speaker after it is not the room.
	peak := r.top[0]
	if peak > 2*r.top[1] {
		peak = r.top[1]
	}
	near := max(roomNear*float64(l), roomNearMin, roomNearPeak*peak)
	for i := 1; i <= quiet; i++ {
		if r.last[(r.n-i)%roomQuietDeaf] > near {
			return false
		}
	}
	return true
}

// loud is how many of the loudest windows, after the deaf part and in it, reach loud (at most
// 2*roomSpeech).
func (r *roomRule) loud(loud float64) int {
	n := 0
	for i := range roomSpeech {
		if r.top[i] >= loud {
			n++
		}
		if r.deaf[i] >= loud {
			n++
		}
	}
	return n
}
