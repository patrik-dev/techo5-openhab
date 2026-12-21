package turn

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/openmeteo"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/gemini"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/panel"
)

type fakeWeather struct{ f panel.Forecast }

func (w fakeWeather) Forecast() panel.Forecast { return w.f }

// weatherNow is Saturday 19 December 2026, 13:20 local time.
var weatherNow = time.Date(2026, 12, 19, 13, 20, 0, 0, time.Local)

func weatherWeek() panel.Forecast {
	start := time.Date(2026, 12, 19, 0, 0, 0, 0, time.Local)
	conds := []string{"partlycloudy", "rainy", "sunny", "snowy-rainy", "fog", "lightning-rainy", "pouring"}
	var days []openmeteo.Day
	for i, c := range conds {
		days = append(days, openmeteo.Day{When: start.AddDate(0, 0, i), Condition: c, High: 10.4 + float64(i), Low: float64(i) - 0.6, Rain: 10 * i})
	}
	days[2].Rain = -1
	var hours []openmeteo.Hour
	for h := 0; h < 48; h++ {
		hours = append(hours, openmeteo.Hour{When: start.Add(time.Duration(h) * time.Hour), Temp: float64(h)})
	}
	return panel.Forecast{
		Located: true, Fresh: true, Fetched: weatherNow.Add(-5 * time.Minute),
		Now:  openmeteo.Now{Condition: "cloudy", Temp: 7.6, Hours: hours},
		Days: days,
	}
}

func weatherRunner(t *testing.T, w Weather) *Runner {
	t.Helper()
	r := toolRunner(t, house(), nil)
	r.now = func() time.Time { return weatherNow }
	if w != nil {
		r.SetWeather(w)
	}
	return r
}

func callWeather(r *Runner, args map[string]any) map[string]any {
	return r.exec(context.Background(), fc("weather", args), &turnState{})
}

func TestWeatherToday(t *testing.T) {
	r := weatherRunner(t, fakeWeather{weatherWeek()})
	for _, args := range []map[string]any{nil, {"day": float64(0)}} {
		res := callWeather(r, args)
		if res["error"] != nil {
			t.Fatalf("%v: %v", args, res)
		}
		want := map[string]any{
			"tag": "heute", "datum": "Samstag, 19.12.2026", "wetter": "teilweise bewölkt",
			"hoechstwert_grad": 10, "tiefstwert_grad": -1, "regen_prozent": 0,
			"jetzt_grad": 8, "jetzt_wetter": "bewölkt",
		}
		for k, v := range want {
			if res[k] != v {
				t.Errorf("%v: %s = %#v, want %#v", args, k, res[k], v)
			}
		}
		trend, _ := res["verlauf"].([]map[string]any)
		// From the next full hour (14:00) every three hours to the end of today.
		if len(trend) != 4 || trend[0]["uhr"] != "14 Uhr" || trend[0]["grad"] != 14 || trend[3]["uhr"] != "23 Uhr" {
			t.Errorf("verlauf %v", res["verlauf"])
		}
	}
}

func TestWeatherTomorrowAndDaySix(t *testing.T) {
	r := weatherRunner(t, fakeWeather{weatherWeek()})
	res := callWeather(r, map[string]any{"day": float64(1)})
	if res["tag"] != "morgen" || res["datum"] != "Sonntag, 20.12.2026" || res["wetter"] != "bewölkt, vereinzelt leichter Regen möglich" ||
		res["hoechstwert_grad"] != 11 || res["tiefstwert_grad"] != 0 || res["regen_prozent"] != 10 {
		t.Errorf("tomorrow %v", res)
	}
	for _, k := range []string{"jetzt_grad", "jetzt_wetter", "verlauf"} {
		if _, ok := res[k]; ok {
			t.Errorf("tomorrow carries %s: %v", k, res)
		}
	}
	res = callWeather(r, map[string]any{"day": "6"})
	if res["tag"] != "Freitag" || res["datum"] != "Freitag, 25.12.2026" || res["wetter"] != "starker Regen" || res["regen_prozent"] != 60 {
		t.Errorf("day 6 %v", res)
	}
	// Rain unknown: left out, not 0 or -1.
	res = callWeather(r, map[string]any{"day": float64(2)})
	if _, ok := res["regen_prozent"]; ok || res["wetter"] != "sonnig" {
		t.Errorf("day 2 %v", res)
	}
}

func TestWeatherOutOfRange(t *testing.T) {
	r := weatherRunner(t, fakeWeather{weatherWeek()})
	for _, d := range []any{float64(7), float64(-1), float64(1.5), "morgen"} {
		res := callWeather(r, map[string]any{"day": d})
		if res["error"] == nil || !strings.Contains(res["error"].(string), "sechs") {
			t.Errorf("day %v: %v", d, res)
		}
	}
}

// A day the fetch does not hold (the last fetch is from yesterday evening): said, not guessed.
func TestWeatherDayNotInForecast(t *testing.T) {
	f := weatherWeek()
	f.Days = f.Days[:2]
	r := weatherRunner(t, fakeWeather{f})
	res := callWeather(r, map[string]any{"day": float64(3)})
	if res["error"] == nil || res["hoechstwert_grad"] != nil {
		t.Errorf("missing day: %v", res)
	}
}

// Fetched yesterday evening, asked at 00:30: day 0 is today's entry (Days[1]), day 6 is not in the
// fetch and is said so.
func TestWeatherAfterMidnightWithEveningFetch(t *testing.T) {
	f := weatherWeek() // Days start 19.12.
	f.Fetched = time.Date(2026, 12, 19, 22, 0, 0, 0, time.Local)
	r := weatherRunner(t, fakeWeather{f})
	r.now = func() time.Time { return time.Date(2026, 12, 20, 0, 30, 0, 0, time.Local) }
	res := callWeather(r, nil)
	if res["error"] != nil || res["tag"] != "heute" || res["datum"] != "Sonntag, 20.12.2026" || res["wetter"] != "bewölkt, vereinzelt leichter Regen möglich" ||
		res["hoechstwert_grad"] != 11 || res["regen_prozent"] != 10 {
		t.Fatalf("day 0 %v", res)
	}
	trend, _ := res["verlauf"].([]map[string]any)
	// Today's (20.12.) hours: from 01:00 every three hours; hour h of the data has Temp h, 24 on 20.12. at 00:00.
	if len(trend) != 8 || trend[0]["uhr"] != "1 Uhr" || trend[0]["grad"] != 25 || trend[7]["uhr"] != "22 Uhr" {
		t.Errorf("verlauf %v", res["verlauf"])
	}
	res = callWeather(r, map[string]any{"day": float64(6)})
	if res["error"] == nil || res["hoechstwert_grad"] != nil {
		t.Errorf("day 6 %v", res)
	}
}

// Open-Meteo marks a day rainy when any drizzle is possible: a low chance must not read as
// "überwiegend Regen".
func TestWeatherPrecipitationWordingByChance(t *testing.T) {
	cases := []struct {
		cond  string
		rain  int
		want  string
	}{
		{"rainy", 10, "bewölkt, vereinzelt leichter Regen möglich"},
		{"rainy", 29, "bewölkt, vereinzelt leichter Regen möglich"},
		{"rainy", 30, "bewölkt, zeitweise Regen"},
		{"rainy", 59, "bewölkt, zeitweise Regen"},
		{"rainy", 60, "Regen"},
		{"rainy", 0, "bewölkt, vereinzelt leichter Regen möglich"},
		{"rainy", -1, "Regen"},
		{"pouring", 20, "bewölkt, vereinzelt leichter Regen möglich"},
		{"pouring", 45, "bewölkt, zeitweise starker Regen"},
		{"pouring", 80, "starker Regen"},
		{"snowy", 15, "bewölkt, vereinzelt leichter Schnee möglich"},
		{"snowy", 40, "bewölkt, zeitweise Schnee"},
		{"snowy-rainy", 15, "bewölkt, vereinzelt leichter Schneeregen möglich"},
		{"snowy-rainy", 40, "bewölkt, zeitweise Schneeregen"},
		{"lightning", 15, "bewölkt, vereinzelt Gewitter möglich"},
		{"lightning", 40, "bewölkt, zeitweise Gewitter"},
		{"lightning-rainy", 15, "bewölkt, vereinzelt Gewitter möglich"},
		{"lightning-rainy", 40, "bewölkt, zeitweise Gewitter mit Regen"},
		{"hail", 15, "bewölkt, vereinzelt Hagel möglich"},
		{"hail", 40, "bewölkt, zeitweise Hagel"},
		{"cloudy", 10, "bewölkt"},
		{"sunny", 10, "sonnig"},
	}
	for _, c := range cases {
		f := weatherWeek()
		f.Days[0].Condition, f.Days[0].Rain = c.cond, c.rain
		res := callWeather(weatherRunner(t, fakeWeather{f}), nil)
		if res["wetter"] != c.want {
			t.Errorf("%s at %d %%: wetter = %q, want %q", c.cond, c.rain, res["wetter"], c.want)
		}
		if c.rain >= 0 && res["regen_prozent"] != c.rain {
			t.Errorf("%s at %d %%: regen_prozent = %v", c.cond, c.rain, res["regen_prozent"])
		}
	}
}

func TestWeatherUnavailable(t *testing.T) {
	stale := weatherWeek()
	stale.Fresh = false
	none := panel.Forecast{Located: true}
	cases := []struct {
		name string
		w    Weather
		want string
	}{
		{"no source", nil, "kein Standort"},
		{"no coordinates", fakeWeather{panel.Forecast{}}, "kein Standort"},
		{"not yet fetched", fakeWeather{none}, "noch keine Wetterdaten"},
		{"stale", fakeWeather{stale}, "nicht aktuell"},
	}
	for _, c := range cases {
		r := weatherRunner(t, c.w)
		res := callWeather(r, map[string]any{"day": float64(1)})
		msg, _ := res["error"].(string)
		if !strings.Contains(msg, c.want) || res["hoechstwert_grad"] != nil || res["jetzt_grad"] != nil {
			t.Errorf("%s: %v", c.name, res)
		}
	}
	if !strings.Contains(callWeather(weatherRunner(t, nil), nil)["error"].(string), "Für das Wetter ist kein Standort eingestellt") {
		t.Error("no-location sentence changed")
	}
}

func TestWeatherConditionWords(t *testing.T) {
	for cond, want := range map[string]string{
		"sunny": "sonnig", "clear-night": "klar", "partlycloudy": "teilweise bewölkt", "cloudy": "bewölkt",
		"fog": "Nebel", "rainy": "Regen", "pouring": "starker Regen", "snowy": "Schnee", "snowy-rainy": "Schneeregen",
		"lightning": "Gewitter", "lightning-rainy": "Gewitter mit Regen", "hail": "Hagel", "windy": "windig",
		"windy-variant": "windig", "exceptional": "unbekannt", "": "unbekannt", " rainy ": "Regen",
	} {
		if got := conditionWords(cond); got != want {
			t.Errorf("conditionWords(%q) = %q, want %q", cond, got, want)
		}
	}
}

func TestWeatherToolRegistered(t *testing.T) {
	var tl *gemini.Tool
	for i := range tools {
		if tools[i].Name == "weather" {
			tl = &tools[i]
		}
	}
	if tl == nil {
		t.Fatal("no weather tool")
	}
	if !strings.Contains(tl.Description, "Wetter") || !strings.Contains(tl.Description, "zu Hause") {
		t.Errorf("description %q", tl.Description)
	}
	if tl.Parameters["type"] != "object" {
		t.Errorf("schema %v", tl.Parameters)
	}
	props, _ := tl.Parameters["properties"].(map[string]any)
	day, _ := props["day"].(map[string]any)
	if len(props) != 1 || day["type"] != "integer" || day["description"] == "" {
		t.Errorf("properties %v", props)
	}
	if _, ok := tl.Parameters["required"]; ok {
		t.Errorf("day must be optional: %v", tl.Parameters)
	}
	have := false
	for _, l := range liveTools {
		have = have || l.Name == "weather"
	}
	if !have {
		t.Error("live tools lack weather")
	}
	for _, rules := range []string{rules, liveRules} {
		if !strings.Contains(rules, "weather") || !strings.Contains(rules, "anderen Ort") {
			t.Error("the prompt does not name weather or the home-only rule")
		}
	}
}

// The weather tool needs no openHAB: it answers with the item list down.
func TestWeatherWithoutOpenHAB(t *testing.T) {
	r := NewRunner(&fakeBrain{}, house(), nil, &fakeVoice{}, nil, nil, t.TempDir())
	r.now = func() time.Time { return weatherNow }
	r.SetWeather(fakeWeather{weatherWeek()})
	if res := callWeather(r, nil); res["error"] != nil {
		t.Errorf("without the item list: %v", res)
	}
}
