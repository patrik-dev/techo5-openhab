package device

import (
	"slices"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/hook"
)

func TestKeepFromEarlierListeners(t *testing.T) {
	var h hook.Hook[string]
	var theirs, ours []string
	h.Listen(func(e string) { theirs = append(theirs, e) })
	keepFrom(&h, func(e string) bool { return e == "volume" })
	h.Listen(func(e string) { ours = append(ours, e) })
	for _, e := range []string{"volume", "mute", "action"} {
		h.Emit(e)
	}
	if !slices.Equal(theirs, []string{"mute", "action"}) || !slices.Equal(ours, []string{"volume", "mute", "action"}) {
		t.Errorf("theirs %v, ours %v", theirs, ours)
	}
}

func TestLastSpoke(t *testing.T) {
	var l lastSpoke
	now := time.Now()
	if l.within(now, spokeFor) {
		t.Error("never spoke")
	}
	l.mark(now)
	if !l.within(now.Add(spokeFor/2), spokeFor) || l.within(now.Add(2*spokeFor), spokeFor) {
		t.Error("the moment after speaking")
	}
}
