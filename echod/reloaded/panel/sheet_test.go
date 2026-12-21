package panel

import (
	"slices"
	"strings"
	"testing"
)

func cmds(bs []Button) []string {
	var out []string
	for _, b := range bs {
		out = append(out, b.Label+"="+b.Cmd)
	}
	return out
}

func find(t *testing.T, bs []Button, label string) Button {
	t.Helper()
	for _, b := range bs {
		if b.Label == label {
			return b
		}
	}
	t.Fatalf("no button %q in %v", label, cmds(bs))
	return Button{}
}

func TestSheetCommandsDimmer(t *testing.T) {
	d := Tile{Item: "D", Kind: KindDimmer}
	cases := []struct {
		raw, label, want string
	}{
		{"95", "+10", "100"},
		{"5", "−10", "0"},
		{"50", "+10", "60"},
		{"50.0", "−10", "40"},
		{"50 %", "+10", "60"},
		{"0", "−10", "0"},
		{"100", "+10", "100"},
		{"ON", "−10", "90"},
		{"OFF", "+10", "10"},
		{"NULL", "+10", "10"},
		{"", "−10", "0"},
		{"37", "+10", "47"},
	}
	for _, c := range cases {
		if got := find(t, SheetCommands(d, c.raw, 0), c.label).Cmd; got != c.want {
			t.Errorf("dimmer %q %s: %q, want %q", c.raw, c.label, got, c.want)
		}
	}
	bs := SheetCommands(d, "50", 0)
	for _, p := range []string{"25", "50", "75", "100"} {
		if find(t, bs, p+" %").Cmd != p {
			t.Errorf("preset %s", p)
		}
	}
	if len(bs) != 8 {
		t.Errorf("%d buttons: %v", len(bs), cmds(bs))
	}
}

func TestSheetCommandsSetpoint(t *testing.T) {
	s := Tile{Item: "S", Kind: KindSetpoint}
	cases := []struct {
		raw, label, want string
	}{
		{"21.5 °C", "+0,5", "22.0"},
		{"21.5 °C", "−0,5", "21.0"},
		{"30 °C", "+0,5", "30.0"},
		{"5", "−0,5", "5.0"},
		{"29.9", "+0,5", "30.0"},
		{"4", "+0,5", "5.0"},
		{"21", "+0,5", "21.5"},
		{"0.1", "+0,5", "5.0"},
	}
	for _, c := range cases {
		if got := find(t, SheetCommands(s, c.raw, 0), c.label).Cmd; got != c.want {
			t.Errorf("setpoint %q %s: %q, want %q", c.raw, c.label, got, c.want)
		}
	}
	// Without a known value there is nothing to step from.
	for _, raw := range []string{"", "NULL", "UNDEF", "warm"} {
		if bs := SheetCommands(s, raw, 0); len(bs) != 0 {
			t.Errorf("setpoint %q: %v, want no buttons", raw, cmds(bs))
		}
	}
	// A plain Number is a display.
	if bs := SheetCommands(Tile{Kind: KindNumber}, "21", 0); len(bs) != 0 {
		t.Errorf("number: %v", cmds(bs))
	}
}

func TestSheetCommandsRollershutter(t *testing.T) {
	bs := SheetCommands(Tile{Item: "R", Kind: KindRollershutter}, "40", 0)
	want := []string{"Hoch=UP", "Stopp=STOP", "Runter=DOWN", "0 %=0", "50 %=50", "100 %=100"}
	if got := cmds(bs); !slices.Equal(got, want) {
		t.Errorf("rollershutter %v, want %v", got, want)
	}
}

func TestSheetCommandsSwitchAndScene(t *testing.T) {
	if got, want := cmds(SheetCommands(Tile{Kind: KindSwitch}, "ON", 0)), []string{"An=ON", "Aus=OFF"}; !slices.Equal(got, want) {
		t.Errorf("switch %v", got)
	}
	if got, want := cmds(SheetCommands(Tile{Kind: KindScene}, "", 0)), []string{"Auslösen=ON"}; !slices.Equal(got, want) {
		t.Errorf("scene %v", got)
	}
}

func TestSheetCommandsDisplayOnlyEmpty(t *testing.T) {
	for _, k := range []Kind{KindNumber, KindContact, KindString, "weird"} {
		if bs := SheetCommands(Tile{Item: "X", Kind: k}, "1", 0); len(bs) != 0 {
			t.Errorf("kind %s: %v, want no buttons", k, cmds(bs))
		}
		if rows := SheetRows(Tile{Item: "X", Kind: k}, "1", 0); len(rows) != 0 {
			t.Errorf("kind %s rows: %v", k, rows)
		}
	}
}

// Every button's command is one the voice gate would accept for the item's type, and the rows hold
// the same buttons in the same order.
func TestSheetRowsMatchCommands(t *testing.T) {
	for _, tl := range []Tile{{Kind: KindDimmer}, {Kind: KindRollershutter}, {Kind: KindSetpoint}, {Kind: KindSwitch}, {Kind: KindScene}} {
		rows := SheetRows(tl, "21.5", 0)
		var flat []Button
		for _, r := range rows {
			if len(r) == 0 {
				t.Errorf("%s: empty row", tl.Kind)
			}
			flat = append(flat, r...)
		}
		if !slices.Equal(flat, SheetCommands(tl, "21.5", 0)) {
			t.Errorf("%s: rows %v differ from commands %v", tl.Kind, rows, SheetCommands(tl, "21.5", 0))
		}
		for _, b := range flat {
			if b.Label == "" || b.Cmd != strings.TrimSpace(b.Cmd) || b.Cmd == "" {
				t.Errorf("%s: bad button %+v", tl.Kind, b)
			}
		}
	}
}

// A dimmer's sheet starts with Aus and An; An brings back the last brightness above 0 (ON when none
// is known), then come the steps and the presets (no 0 % one: Aus does that).
func TestSheetRowsDimmerAusAn(t *testing.T) {
	d := Tile{Item: "D", Kind: KindDimmer}
	cases := []struct {
		raw  string
		last int
		an   string
	}{
		{"0", 40, "40"},
		{"OFF", 40, "40"},
		{"60", 40, "40"},
		{"OFF", 100, "100"},
		{"OFF", 0, "ON"},
		{"", 0, "ON"},
	}
	for _, c := range cases {
		rows := SheetRows(d, c.raw, c.last)
		if len(rows) != 3 {
			t.Fatalf("%q: %d rows, want 3 (Aus/An, steps, presets)", c.raw, len(rows))
		}
		if got, want := cmds(rows[0]), []string{"Aus=OFF", "An=" + c.an}; !slices.Equal(got, want) {
			t.Errorf("%q last %d: first row %v, want %v", c.raw, c.last, got, want)
		}
		if !rows[0][0].Wide || !rows[0][1].Wide {
			t.Errorf("first row not wide: %+v", rows[0])
		}
		if rows[1][0].Label != minus+"10" || rows[1][1].Label != "+10" {
			t.Errorf("second row %v, want the steps", cmds(rows[1]))
		}
	}
}
