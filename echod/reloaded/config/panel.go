package config

import (
	"fmt"
	"math"
	"regexp"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/mdi"
)

// Panel limits and defaults.
const (
	MaxPanelTiles = 40
	MaxPowerItems = 3
)

// Panel configures the control panel. Columns is 3-5 (default 4), Rows 2-3 (default 2). Power are
// the pills at the top (at most three), Weather the weather line. Item names, labels and the
// coordinates are house data and never appear in logs.
type Panel struct {
	Tiles   []PanelTile `json:"tiles"`
	Columns int         `json:"columns"`
	Rows    int         `json:"rows"`
	Power   []PowerItem `json:"power"`
	Weather WeatherCfg  `json:"weather"`
}

// PanelTile is one tile. Kind is empty (taken from the openHAB item type) or one of the Kind*
// names; Icon is empty or a Material Design icon name.
type PanelTile struct {
	Item  string `json:"item"`
	Label string `json:"label"`
	Icon  string `json:"icon"`
	Kind  string `json:"kind"`
}

// PowerItem is a power pill: an item whose state is a power in W or kW.
type PowerItem struct {
	Item  string `json:"item"`
	Label string `json:"label"`
	Icon  string `json:"icon"`
}

// WeatherCfg is the weather line. Latitude and Longitude (both or neither) fetch Open-Meteo;
// TempItem, HighItem and LowItem, when set, win over it.
type WeatherCfg struct {
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
	TempItem  string   `json:"temp_item"`
	HighItem  string   `json:"high_item"`
	LowItem   string   `json:"low_item"`
}

// String implements fmt.Stringer without the coordinates.
func (w WeatherCfg) String() string {
	set := w.Latitude != nil || w.Longitude != nil
	return fmt.Sprintf("{coordinates:%t temp_item:%t high_item:%t low_item:%t}", set, w.TempItem != "", w.HighItem != "", w.LowItem != "")
}

// GoString implements fmt.GoStringer so %#v cannot leak the coordinates.
func (w WeatherCfg) GoString() string { return w.String() }

// String implements fmt.Stringer with counts only: item names and labels are house data.
func (p Panel) String() string {
	return fmt.Sprintf("{tiles:%d columns:%d rows:%d power:%d weather:%s}", len(p.Tiles), p.Columns, p.Rows, len(p.Power), p.Weather)
}

// GoString implements fmt.GoStringer.
func (p Panel) GoString() string { return p.String() }

// Tile kinds.
const (
	KindSwitch        = "switch"
	KindDimmer        = "dimmer"
	KindRollershutter = "rollershutter"
	KindNumber        = "number"
	KindSetpoint      = "setpoint"
	KindContact       = "contact"
	KindString        = "string"
	KindScene         = "scene"
)

var tileKinds = map[string]bool{
	KindSwitch: true, KindDimmer: true, KindRollershutter: true, KindNumber: true,
	KindSetpoint: true, KindContact: true, KindString: true, KindScene: true,
}

// DefaultPowerIcons are the icons of the power pills, in order.
var DefaultPowerIcons = []string{"solar-power-variant", "home-lightning-bolt-outline", "transmission-tower"}

// itemName is what an openHAB item name looks like.
var itemName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (p *Panel) applyDefaults() {
	if p.Columns == 0 {
		p.Columns = 4
	}
	if p.Rows == 0 {
		p.Rows = 2
	}
	for i := range p.Power {
		if p.Power[i].Icon == "" && i < len(DefaultPowerIcons) {
			p.Power[i].Icon = DefaultPowerIcons[i]
		}
	}
}

func (p Panel) validate() error {
	if p.Columns != 0 && (p.Columns < 3 || p.Columns > 5) { // 0: Load fills the default
		return fieldErr("panel.columns", "Möglich sind 3 bis 5 Spalten.", "config: panel.columns must be between 3 and 5, got %d", p.Columns)
	}
	if p.Rows != 0 && (p.Rows < 2 || p.Rows > 3) {
		return fieldErr("panel.rows", "Möglich sind 2 oder 3 Zeilen.", "config: panel.rows must be between 2 and 3, got %d", p.Rows)
	}
	if len(p.Tiles) > MaxPanelTiles {
		return fieldErr("panel.tiles", "Höchstens 40 Kacheln sind möglich.", "config: panel.tiles has %d entries, at most %d are allowed", len(p.Tiles), MaxPanelTiles)
	}
	for i, t := range p.Tiles {
		if !itemName.MatchString(t.Item) {
			return fieldErr(fmt.Sprintf("panel.tiles[%d].item", i), "Bitte den Namen eines openHAB-Items eingeben (Buchstaben, Ziffern, _).", "config: panel.tiles[%d].item must be an openHAB item name (letters, digits, _)", i)
		}
		if t.Kind != "" && !tileKinds[t.Kind] {
			return fieldErr(fmt.Sprintf("panel.tiles[%d].kind", i), "Unbekannte Art – möglich sind Schalter, Dimmer, Rollladen, Zahl, Sollwert, Kontakt, Text und Szene.", "config: panel.tiles[%d].kind %q is not one of switch, dimmer, rollershutter, number, setpoint, contact, string, scene", i, t.Kind)
		}
		if err := checkIcon(t.Icon); err != nil {
			return fieldErr(fmt.Sprintf("panel.tiles[%d].icon", i), "Dieses Symbol gibt es nicht.", "config: panel.tiles[%d].icon %s", i, err)
		}
	}
	if len(p.Power) > MaxPowerItems {
		return fieldErr("panel.power", "Höchstens 3 Strom-Anzeigen sind möglich.", "config: panel.power has %d entries, at most %d are allowed", len(p.Power), MaxPowerItems)
	}
	for i, pw := range p.Power {
		if !itemName.MatchString(pw.Item) {
			return fieldErr(fmt.Sprintf("panel.power[%d].item", i), "Bitte den Namen eines openHAB-Items eingeben (Buchstaben, Ziffern, _).", "config: panel.power[%d].item must be an openHAB item name (letters, digits, _)", i)
		}
		if err := checkIcon(pw.Icon); err != nil {
			return fieldErr(fmt.Sprintf("panel.power[%d].icon", i), "Dieses Symbol gibt es nicht.", "config: panel.power[%d].icon %s", i, err)
		}
	}
	w := p.Weather
	if (w.Latitude == nil) != (w.Longitude == nil) {
		return fieldErr("panel.weather.latitude", "Breite und Länge nur zusammen angeben.", "config: panel.weather.latitude and panel.weather.longitude must be set together")
	}
	if w.Latitude != nil {
		if v := *w.Latitude; math.IsNaN(v) || v < -90 || v > 90 {
			return fieldErr("panel.weather.latitude", "Die Breite muss zwischen -90 und 90 liegen.", "config: panel.weather.latitude must be between -90 and 90")
		}
		if v := *w.Longitude; math.IsNaN(v) || v < -180 || v > 180 {
			return fieldErr("panel.weather.longitude", "Die Länge muss zwischen -180 und 180 liegen.", "config: panel.weather.longitude must be between -180 and 180")
		}
	}
	for name, v := range map[string]string{"temp_item": w.TempItem, "high_item": w.HighItem, "low_item": w.LowItem} {
		if v != "" && !itemName.MatchString(v) {
			return fieldErr("panel.weather."+name, "Bitte den Namen eines openHAB-Items eingeben (Buchstaben, Ziffern, _).", "config: panel.weather.%s must be an openHAB item name (letters, digits, _)", name)
		}
	}
	return nil
}

// checkIcon accepts an empty name or a known Material Design icon; the error continues a sentence
// that starts with the field name and never quotes the value.
func checkIcon(name string) error {
	if name == "" {
		return nil
	}
	if _, ok := mdi.Rune(name); !ok {
		return fmt.Errorf("is not a known Material Design icon name")
	}
	return nil
}
