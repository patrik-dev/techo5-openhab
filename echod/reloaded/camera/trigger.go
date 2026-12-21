package camera

import (
	"errors"
	"log/slog"
	"sort"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// Trigger item problems (CheckTrigger).
var (
	ErrTriggerMissing   = errors.New("camera: trigger item not in openHAB")
	ErrTriggerNotSwitch = errors.New("camera: trigger item is not a Switch")
)

// switchType is the only item type a trigger may have.
const switchType = "Switch"

// CheckTrigger reports whether the item named name, among openHAB's items, can be a camera's
// trigger: nil, ErrTriggerMissing or ErrTriggerNotSwitch (a Switch only, not a group of switches).
func CheckTrigger(name string, items []openhab.Item) error {
	for _, it := range items {
		if it.Name != name {
			continue
		}
		if it.Type != switchType {
			return ErrTriggerNotSwitch
		}
		return nil
	}
	return ErrTriggerMissing
}

// CheckTriggers checks the trigger item of every camera in cams that has one (CheckTrigger) and
// answers the problems by camera name; empty when there are none.
func CheckTriggers(cams map[string]config.Camera, items []openhab.Item) map[string]error {
	out := map[string]error{}
	for name, c := range cams {
		if c.TriggerItem == "" {
			continue
		}
		if err := CheckTrigger(c.TriggerItem, items); err != nil {
			out[name] = err
		}
	}
	return out
}

// Triggers shows a camera when its trigger item switches on (cameras.<name>.trigger_item, W-R6):
// a state change to ON from anything but ON opens the camera as POST /api/camera does, with its
// view_seconds. It only reads the event stream: the item is never sent a command. The states read
// at start or after a reconnect are no change and never open a camera; only the stream's change
// events do, and each names the state before it.
type Triggers struct {
	byItem map[string][]string // trigger item → camera names, sorted
	open   func(name string) error
}

// NewTriggers follows the trigger items of cams; open shows a camera (Viewer.Open with the camera's
// own duration). Cameras without a trigger item are left out.
func NewTriggers(cams map[string]config.Camera, open func(name string) error) *Triggers {
	t := &Triggers{byItem: map[string][]string{}, open: open}
	for name, c := range cams {
		if c.TriggerItem != "" {
			t.byItem[c.TriggerItem] = append(t.byItem[c.TriggerItem], name)
		}
	}
	for _, names := range t.byItem {
		sort.Strings(names)
	}
	return t
}

// Len is the number of trigger items followed.
func (t *Triggers) Len() int {
	if t == nil {
		return 0
	}
	return len(t.byItem)
}

// Items are the trigger items followed, in no particular order.
func (t *Triggers) Items() []string {
	if t == nil {
		return nil
	}
	out := make([]string, 0, len(t.byItem))
	for it := range t.byItem {
		out = append(out, it)
	}
	return out
}

// Changed takes one change event of the openHAB stream. It does not wait for the camera: it is
// called on the stream's reader, and opening a camera may take up to ~2 s.
func (t *Triggers) Changed(e openhab.StateEvent) {
	if t == nil || e.State != "ON" || e.Old == "ON" {
		return
	}
	names := t.byItem[e.Item]
	if len(names) == 0 || t.open == nil {
		return
	}
	safego.Go("camera trigger", func() {
		for _, name := range names {
			// Item names are house data: the log names the camera only.
			if err := t.open(name); err != nil {
				slog.Warn("camera: trigger item switched on, camera not shown", "camera", name, "err", err)
				continue
			}
			slog.Info("camera: shown by its trigger item", "camera", name)
		}
	})
}
