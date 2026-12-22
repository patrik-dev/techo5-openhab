package display

import "time"

// CueKind is what a scene stands for on a device without a screen.
type CueKind int

const (
	CueNone      CueKind = iota // nothing to show without a screen
	CueListening                // a voice round hears the question
	CueThinking                 // it thinks or answers
	CueRinging                  // a timer rings
	CueBanner                   // an announcement
	CueVolume                   // the volume was changed (Level)
)

// Cue is a scene boiled down to what a ring of lights can say.
type Cue struct {
	Kind  CueKind
	Level int       // CueVolume: 0 to 10
	Until time.Time // zero: until the scene is closed
}

// CueOf is the cue for s.
func CueOf(s Scene) Cue {
	switch s := s.(type) {
	case *voice:
		if s.st == VoiceListening {
			return Cue{Kind: CueListening}
		}
		return Cue{Kind: CueThinking}
	case *ringing:
		return Cue{Kind: CueRinging}
	case *banner:
		return Cue{Kind: CueBanner, Until: s.until}
	case *volumeScene:
		return Cue{Kind: CueVolume, Level: s.level, Until: s.until}
	}
	return Cue{}
}
