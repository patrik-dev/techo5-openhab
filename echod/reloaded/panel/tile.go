// Package panel is the model behind the control panel: which tiles there are, the live openHAB
// state they show, how states read in German, and the weather line. It draws nothing and does not
// import display; texts from outside are cleaned by display.CleanText when they are drawn.
package panel

import (
	"strings"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
)

// Kind is how a tile behaves and reads.
type Kind string

// Tile kinds.
const (
	KindSwitch        Kind = config.KindSwitch
	KindDimmer        Kind = config.KindDimmer
	KindRollershutter Kind = config.KindRollershutter
	KindNumber        Kind = config.KindNumber
	KindSetpoint      Kind = config.KindSetpoint
	KindContact       Kind = config.KindContact
	KindString        Kind = config.KindString
	KindScene         Kind = config.KindScene
)

// Tile is a resolved tile. Icon is the icon shown while the tile is idle (for a contact: closed);
// IconFor gives the one for a state. ReadOnly is a Group item: it reads like its members (Kind),
// but no command fits a Group (voice cannot switch one either), so the panel shows it with a lock
// and sends nothing.
type Tile struct {
	Item, Label, Icon string
	Kind              Kind
	ReadOnly          bool
}

const (
	iconContactClosed = "window-closed-variant"
	iconContactOpen   = "window-open-variant"
)

// IconFor is the icon to draw for the tile in the state raw: a contact that stands open shows the
// open window, unless its icon was chosen in the configuration.
func (t Tile) IconFor(raw string) string {
	if t.Kind == KindContact && t.Icon == iconContactClosed && strings.EqualFold(strings.TrimSpace(raw), "OPEN") {
		return iconContactOpen
	}
	return t.Icon
}

// Resolve turns the configured tiles into drawable ones using the openHAB items: kind from the
// configuration, else from the item's type; label from the configuration, else openHAB's, else the
// item name; icon from the configuration, else the kind's. Items openHAB does not know are left
// out and returned in missing (configuration order).
func Resolve(cfg config.Panel, items []openhab.Item) (tiles []Tile, missing []string) {
	byName := make(map[string]openhab.Item, len(items))
	for _, it := range items {
		byName[it.Name] = it
	}
	for _, pt := range cfg.Tiles {
		it, ok := byName[pt.Item]
		if !ok {
			missing = append(missing, pt.Item)
			continue
		}
		kind := Kind(pt.Kind)
		if kind == "" {
			kind = kindOf(it)
		}
		label := pt.Label
		if label == "" {
			label = it.Label
		}
		if label == "" {
			label = it.Name
		}
		icon := pt.Icon
		if icon == "" {
			icon = defaultIcon(kind, it)
		}
		tiles = append(tiles, Tile{Item: it.Name, Label: label, Icon: icon, Kind: kind, ReadOnly: it.Type == "Group"})
	}
	return tiles, missing
}

func kindOf(it openhab.Item) Kind {
	if it.Type == "Group" && it.GroupType != "" {
		it.Type = it.GroupType // a group of switches reads like a switch
	}
	switch {
	case it.Type == "Switch":
		return KindSwitch
	case it.Type == "Dimmer":
		return KindDimmer
	case it.Type == "Rollershutter":
		return KindRollershutter
	case strings.HasPrefix(it.Type, "Number"):
		if hasTag(it, "Setpoint") {
			return KindSetpoint
		}
		return KindNumber
	case it.Type == "Contact":
		return KindContact
	}
	return KindString
}

func hasTag(it openhab.Item, tags ...string) bool {
	for _, have := range it.Tags {
		for _, want := range tags {
			if strings.EqualFold(have, want) {
				return true
			}
		}
	}
	return false
}

func defaultIcon(k Kind, it openhab.Item) string {
	switch k {
	case KindSwitch:
		if hasTag(it, "Light", "Lighting") {
			return "lightbulb"
		}
		return "power"
	case KindDimmer:
		return "lightbulb"
	case KindRollershutter:
		return "window-shutter"
	case KindSetpoint:
		return "thermostat"
	case KindNumber:
		return "gauge"
	case KindContact:
		return iconContactClosed
	case KindScene:
		return "palette"
	}
	return "text"
}
