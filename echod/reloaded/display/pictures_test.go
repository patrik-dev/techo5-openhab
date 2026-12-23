package display

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/openmeteo"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/panel"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/timer"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/timetree"
)

// calColor are the calendar colors of the pictures.
func calColor(i int) color.NRGBA {
	return []color.NRGBA{{R: 0x64, G: 0xd2, B: 0xff, A: 255}, {R: 0x30, G: 0xd1, B: 0x58, A: 255}, {R: 0xff, G: 0x9f, B: 0x0a, A: 255}, {R: 0xbf, G: 0x5a, B: 0xf2, A: 255}}[i]
}

// TestPictures draws the pictures of the README, all with made-up data:
//
//	PICTURES=../../../docs/bilder go test ./reloaded/display -run TestPictures
//
// Without PICTURES it only checks that they can be drawn.
func TestPictures(t *testing.T) {
	t.Cleanup(func() { i18n.Use("de", "") })
	for _, l := range []struct {
		code, notice, timer string
		names               [8]string
		texts               [7]string
		power               [2]string
	}{
		{"de", "Die Waschmaschine ist fertig. Morgen wird es deutlich kälter.", "Tee",
			[8]string{"Wohnzimmer", "Leselampe", "Kaffeemaschine", "Markise", "Heizung", "Fenster Bad", "Terrasse", "Filmabend"},
			[7]string{"Musikschule", "Ferien", "Müllabfuhr", "Oma Inge", "Zahnarzt", "Elternabend", "Fahrrad abholen"}, [2]string{"Solar", "Haus"}},
		{"en", "The washing machine is done. It will be much colder tomorrow.", "Tea",
			[8]string{"Living room", "Reading lamp", "Coffee", "Awning", "Heating", "Bath window", "Patio", "Film night"},
			[7]string{"Music lesson", "Holidays", "Bin collection", "Grandma", "Dentist", "Parents’ evening", "Pick up the bike"}, [2]string{"Solar", "House"}},
	} {
		i18n.Use(l.code, "")
		var tiles []panel.Tile
		for i, k := range []struct {
			kind panel.Kind
			icon string
		}{{panel.KindDimmer, "lightbulb"}, {panel.KindSwitch, "lightbulb"}, {panel.KindSwitch, "power-socket-de"}, {panel.KindRollershutter, "window-shutter"},
			{panel.KindSetpoint, "thermometer"}, {panel.KindContact, "window-closed-variant"}, {panel.KindSwitch, "lightbulb"}, {panel.KindScene, "palette"}} {
			tiles = append(tiles, panel.Tile{Item: string(rune('A' + i)), Label: l.names[i], Icon: k.icon, Kind: k.kind})
		}
		now := time.Date(2026, 6, 13, 16, 20, 0, 0, time.Local)
		at := func(d, h, m int) time.Time { return time.Date(2026, 6, d, h, m, 0, 0, time.Local) }
		lat, lon := 50.0, 8.0
		store := panel.NewStore([]string{"A", "B", "C", "D", "E", "F", "G", "H", "Solar", "Haus"})
		for name, state := range map[string]string{"A": "70", "B": "ON", "C": "OFF", "D": "40", "E": "21.5 °C", "F": "OPEN", "G": "OFF", "H": "NULL", "Solar": "4120 W", "Haus": "860 W"} {
			store.Set(name, state)
		}
		store.SetConnected(true, now)
		weather := panel.NewWeather(config.WeatherCfg{Latitude: &lat, Longitude: &lon}, store, func(context.Context, float64, float64) (openmeteo.Now, []openmeteo.Day, error) {
			return openmeteo.Now{Condition: "partlycloudy", Temp: 24}, []openmeteo.Day{{When: now, Condition: "partlycloudy", High: 26, Low: 14}}, nil
		})
		ctx, cancel := context.WithCancel(context.Background())
		go func() { _ = weather.Run(ctx) }()
		<-weather.Changed()
		notice := ""
		next := timetree.Occurrence{Title: l.texts[0], Start: at(13, 17, 30), End: at(13, 18, 15), Color: calColor(0)}
		agenda := timetree.Agenda{Next: &next, Loaded: true, Synced: now,
			Running: []timetree.Occurrence{{Title: l.texts[1], Start: at(10, 0, 0), End: at(17, 0, 0), AllDay: true, Color: calColor(1)}},
			Later: []timetree.Occurrence{
				{Title: l.texts[2], Start: at(14, 0, 0), End: at(15, 0, 0), AllDay: true, Color: calColor(2)},
				{Title: l.texts[3], Start: at(14, 0, 0), End: at(15, 0, 0), AllDay: true, Birthday: true, Color: calColor(3)},
				{Title: l.texts[4], Start: at(15, 8, 15), End: at(15, 9, 0), Color: calColor(0)},
				{Title: l.texts[5], Start: at(16, 19, 0), End: at(16, 20, 0), Color: calColor(1)},
				{Title: l.texts[6], Start: at(19, 10, 0), End: at(19, 11, 0), Color: calColor(2)},
			}}
		h := NewHome(ctx, HomeModel{Tiles: tiles, Store: store, Weather: weather, Columns: 4, Rows: 2,
			Power: []config.PowerItem{{Item: "Solar", Label: l.power[0], Icon: "solar-power"}, {Item: "Haus", Label: l.power[1], Icon: "home-lightning-bolt"}},
			Timers: func() []timer.Timer {
				return []timer.Timer{{Name: l.timer, Ends: now.Add(4*time.Minute + 10*time.Second)}}
			},
			Notice:   func() string { return notice },
			Calendar: &CalendarModel{Agenda: func(time.Time, int) timetree.Agenda { return agenda }, Available: func() bool { return true }},
		}).(*home)
		h.now = func() time.Time { return now }
		cv := image.NewRGBA(image.Rect(0, 0, canvasW, canvasH))
		save := func(name string) {
			dir := os.Getenv("PICTURES")
			if dir == "" {
				return
			}
			f, err := os.Create(filepath.Join(dir, name+"-"+l.code+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, cv); err != nil {
				t.Fatal(err)
			}
		}
		notice = l.notice
		h.Draw(cv, now)
		save("bedienfeld")
		NewNotice(l.notice, now.Add(time.Minute), func() {}, func() {}).Draw(cv, now)
		save("meldung")
		h.Gesture(Gesture{Kind: GestureSwipeLeft})
		h.Draw(cv, now)
		save("kalender")
		cancel()
	}
}
