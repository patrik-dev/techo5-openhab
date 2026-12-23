package device

import (
	"reflect"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/hook"
)

// keepFrom keeps the events ours picks from everyone who listens to h so far; the others reach them as
// before. It is for the volume buttons: TECHO5's media player is linked in with its decoders and listens
// from its package's init on. It counts a volume of its own, from 0, and puts the speaker at it, and as
// listeners are not ordered, one press of "quieter" could leave the speaker silent. Call it before
// anything is sent through h.
func keepFrom[T any](h *hook.Hook[T], ours func(T) bool) {
	before := new(hook.Hook[T])
	// The hook offers no way to take listeners out; nothing uses it yet, so it may be moved whole.
	reflect.ValueOf(before).Elem().Set(reflect.ValueOf(h).Elem())
	reflect.ValueOf(h).Elem().SetZero()
	h.Listen(func(e T) {
		if !ours(e) {
			before.Emit(e)
		}
	})
}
