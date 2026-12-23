package panel

import (
	"math"
	"strconv"
	"strings"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
)

// Button is one button on a tile's detail sheet: its German label and the command it sends. Wide
// asks for a double-width button.
type Button struct {
	Label, Cmd string
	Wide       bool
}

const (
	dimmerStep   = 10
	setpointStep = 0.5
	setpointMin  = 5.0
	setpointMax  = 30.0
)

var (
	dimmerPresets  = []int{25, 50, 75, 100} // no 0 %: Aus does that
	shutterPresets = []int{0, 50, 100}
)

// SheetCommands are the buttons of tile t's detail sheet while its state is raw (last is the last
// level above 0 a dimmer had, 0 when not known), in the order they are drawn: a dimmer is off or
// on (back to last, ON without one), steps by 10 and has presets, a rollershutter has up, stop, down and presets, a
// setpoint steps by 0,5 °C (none while its value is not known), a switch is on or off, a scene is
// triggered. Display kinds have none.
func SheetCommands(t Tile, raw string, last int) []Button {
	var out []Button
	for _, r := range SheetRows(t, raw, last) {
		out = append(out, r...)
	}
	return out
}

// SheetRows are SheetCommands in the rows they are laid out in.
func SheetRows(t Tile, raw string, last int) [][]Button {
	switch t.Kind {
	case KindDimmer:
		level := dimmerLevel(raw)
		an := "ON"
		if last > 0 {
			an = strconv.Itoa(min(last, 100))
		}
		rows := [][]Button{{
			{Label: i18n.T("Aus"), Cmd: "OFF", Wide: true},
			{Label: i18n.T("An"), Cmd: an, Wide: true},
		}, {
			{Label: minus + strconv.Itoa(dimmerStep), Cmd: strconv.Itoa(max(level-dimmerStep, 0)), Wide: true},
			{Label: "+" + strconv.Itoa(dimmerStep), Cmd: strconv.Itoa(min(level+dimmerStep, 100)), Wide: true},
		}}
		return append(rows, presetRows(dimmerPresets, 4)...)
	case KindRollershutter:
		return append([][]Button{{
			{Label: i18n.T("Hoch"), Cmd: "UP"}, {Label: i18n.T("Stopp"), Cmd: "STOP"}, {Label: i18n.T("Runter"), Cmd: "DOWN"},
		}}, presetRows(shutterPresets, 3)...)
	case KindSetpoint:
		v, _, ok := splitNumber(raw)
		if !ok {
			return nil
		}
		return [][]Button{{
			{Label: minus + "0" + i18n.Decimal() + "5", Cmd: setpointCmd(v - setpointStep), Wide: true},
			{Label: "+0" + i18n.Decimal() + "5", Cmd: setpointCmd(v + setpointStep), Wide: true},
		}}
	case KindSwitch:
		return [][]Button{{{Label: i18n.T("An"), Cmd: "ON", Wide: true}, {Label: i18n.T("Aus"), Cmd: "OFF", Wide: true}}}
	case KindScene:
		return [][]Button{{{Label: i18n.T("Auslösen"), Cmd: "ON", Wide: true}}}
	}
	return nil
}

// presetRows are percent presets in rows of at most per buttons.
func presetRows(ps []int, per int) [][]Button {
	var rows [][]Button
	for i := 0; i < len(ps); i += per {
		var row []Button
		for _, p := range ps[i:min(i+per, len(ps))] {
			n := strconv.Itoa(p)
			row = append(row, Button{Label: n + " %", Cmd: n})
		}
		rows = append(rows, row)
	}
	return rows
}

// dimmerLevel is the percent a dimmer's state says: ON without a level counts as 100, anything
// else that is no number as 0.
func dimmerLevel(raw string) int {
	if strings.EqualFold(strings.TrimSpace(raw), "ON") {
		return 100
	}
	v, _, ok := splitNumber(raw)
	if !ok {
		return 0
	}
	return int(math.Round(math.Max(0, math.Min(100, v))))
}

// setpointCmd is v held to 5 to 30 °C, written for openHAB with a dot and one decimal ("22.0"); no
// unit is sent.
func setpointCmd(v float64) string {
	v = math.Max(setpointMin, math.Min(setpointMax, v))
	return strconv.FormatFloat(math.Round(v*10)/10, 'f', 1, 64)
}
