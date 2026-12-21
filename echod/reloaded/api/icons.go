package api

import (
	"net/http"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/mdi"
)

// pageIcons are the icons the page offers for a tile or a power pill: the panel's own defaults
// first (so a tile can be set back to what it would show anyway), then common house things. Every
// name must be in the icon font (TestIconsListValid); config checks a chosen one the same way.
var pageIcons = []string{
	// panel defaults (panel.defaultIcon, config.DefaultPowerIcons)
	"lightbulb", "power", "window-shutter", "thermostat", "gauge", "palette", "text",
	"window-closed-variant", "solar-power-variant", "home-lightning-bolt-outline", "transmission-tower",
	// light
	"lightbulb-outline", "ceiling-light", "floor-lamp", "lamp", "led-strip-variant", "string-lights", "desk-lamp",
	// rooms and house
	"home", "sofa", "bed", "silverware-fork-knife", "shower", "toilet", "garage", "door", "gate",
	"window-open-variant", "blinds", "curtains", "stairs", "balcony",
	// devices
	"television", "speaker", "fan", "air-conditioner", "radiator", "washing-machine", "tumble-dryer",
	"dishwasher", "fridge", "coffee-maker", "robot-vacuum", "power-socket-de", "ev-station", "battery",
	"water-pump", "printer-3d",
	// climate and weather
	"thermometer", "water-percent", "snowflake", "fire", "weather-sunny", "flower",
	// misc
	"lock", "bell", "cctv", "flash", "leaf",
}

type pageIcon struct {
	Name string `json:"name"`
	Code int    `json:"code"` // the glyph's code point in /mdi.ttf
}

// icons answers the offered icons with their glyphs, so the page draws them with /mdi.ttf.
func (s *server) icons(w http.ResponseWriter, _ *http.Request, _, _ string) {
	out := make([]pageIcon, 0, len(pageIcons))
	for _, n := range pageIcons {
		if r, ok := mdi.Rune(n); ok {
			out = append(out, pageIcon{Name: n, Code: int(r)})
		}
	}
	writeJSON(w, http.StatusOK, out)
}
