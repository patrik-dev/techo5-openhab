package turn

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/openmeteo"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/panel"
)

// Weather is the weather at home as the voice tool reads it (panel.WeatherSource): a copy of the
// panel's last fetch, so a question costs no network call.
type Weather interface {
	Forecast() panel.Forecast
}

// SetWeather gives the runner the weather tool's source; without it the tool answers that no
// location is set (the panel's weather is not running).
func (r *Runner) SetWeather(w Weather) { r.weather = w }

const (
	maxWeatherDay = 6 // the forecast holds today and six days more
	trendStep     = 3 // hours between two temperatures of today's rest
	noLocation    = "Für das Wetter ist kein Standort eingestellt; er wird auf der Seite des Geräts unter Wetter eingetragen."
)

var conditionNames = map[string]string{
	"sunny": "sonnig", "clear-night": "klar", "partlycloudy": "teilweise bewölkt", "cloudy": "bewölkt",
	"fog": "Nebel", "rainy": "Regen", "pouring": "starker Regen", "snowy": "Schnee", "snowy-rainy": "Schneeregen",
	"lightning": "Gewitter", "lightning-rainy": "Gewitter mit Regen", "hail": "Hagel", "windy": "windig",
	"windy-variant": "windig",
}

// conditionWords is a Home Assistant weather condition in German words; one it does not know is
// "unbekannt", so the model says so rather than make one up.
func conditionWords(cond string) string {
	if w, ok := conditionNames[strings.TrimSpace(cond)]; ok {
		return w
	}
	return "unbekannt"
}

// precipitation is the noun of a condition that means falling water; thunder reads "Gewitter".
var precipitation = map[string]struct{ plain, light string }{
	"rainy": {"Regen", "leichter Regen"}, "pouring": {"starker Regen", "leichter Regen"},
	"snowy": {"Schnee", "leichter Schnee"}, "snowy-rainy": {"Schneeregen", "leichter Schneeregen"},
	"lightning": {"Gewitter", "Gewitter"}, "lightning-rainy": {"Gewitter mit Regen", "Gewitter"}, "hail": {"Hagel", "Hagel"},
}

const (
	rainSometimes = 30 // below: only isolated precipitation
	rainMostly    = 60 // from here the condition stands as it is
)

// dayWords is a day's condition in German words, made to fit its rain chance: Open-Meteo's daily
// code calls a day rainy when any drizzle is possible, so "Regen" at 10 % would contradict the
// number. Below 30 % the dry condition is said with isolated precipitation possible, from 30 to
// 59 % with precipitation at times; an unknown chance (negative) leaves the condition as it is.
func dayWords(cond string, rain int) string {
	cond = strings.TrimSpace(cond)
	p, ok := precipitation[cond]
	if !ok || rain < 0 || rain >= rainMostly {
		return conditionWords(cond)
	}
	if rain < rainSometimes {
		return "bewölkt, vereinzelt " + p.light + " möglich"
	}
	return "bewölkt, zeitweise " + p.plain
}

// weatherTool answers the weather at home for day (0 today, 1 tomorrow, up to 6; nil: today) from
// the panel's last fetch. Without a location, before the first fetch and once the data is older
// than the panel shows it, it says so and carries no numbers.
func (r *Runner) weatherTool(day any) map[string]any {
	n := 0.0
	if day != nil {
		v, ok := argNumber(day)
		if !ok || v != math.Trunc(v) || v < 0 || v > maxWeatherDay {
			return errResult("Eine Vorhersage gibt es nur für heute (0) bis in sechs Tagen (6).")
		}
		n = v
	}
	if r.weather == nil {
		return errResult(noLocation)
	}
	f := r.weather.Forecast()
	switch {
	case !f.Located:
		return errResult(noLocation)
	case f.Fetched.IsZero():
		return errResult("Es liegen noch keine Wetterdaten vor; nenne keine Werte.")
	case !f.Fresh:
		return errResult("Die Wetterdaten sind nicht aktuell (seit über drei Stunden kein Abruf); nenne keine Werte.")
	}
	now := r.now().In(time.Local)
	y, m, d := now.Date()
	target := time.Date(y, m, d+int(n), 0, 0, 0, 0, time.Local)
	found := -1
	for i := range f.Days {
		dy, dm, dd := f.Days[i].When.In(time.Local).Date()
		if ty, tm, td := target.Date(); dy == ty && dm == tm && dd == td {
			found = i
			break
		}
	}
	if found < 0 {
		return errResult("Für diesen Tag liegt keine Vorhersage vor; nenne keine Werte.")
	}
	fd := f.Days[found]
	name := weekdays[target.Weekday()]
	switch n {
	case 0:
		name = "heute"
	case 1:
		name = "morgen"
	}
	res := okResult(
		"ort", "zu Hause",
		"tag", name,
		"datum", fmt.Sprintf("%s, %s", weekdays[target.Weekday()], target.Format("02.01.2006")),
		"wetter", dayWords(fd.Condition, fd.Rain),
		"hoechstwert_grad", roundInt(fd.High),
		"tiefstwert_grad", roundInt(fd.Low),
	)
	if fd.Rain >= 0 {
		res["regen_prozent"] = fd.Rain
	}
	if n == 0 {
		res["jetzt_grad"] = roundInt(f.Now.Temp)
		res["jetzt_wetter"] = conditionWords(f.Now.Condition)
		if trend := todaysRest(f.Now.Hours, now); len(trend) > 0 {
			res["verlauf"] = trend
		}
	}
	return res
}

// todaysRest is the temperature from the next full hour every three hours to the end of today.
func todaysRest(hours []openmeteo.Hour, now time.Time) []map[string]any {
	y, m, d := now.Date()
	next := time.Date(y, m, d, now.Hour()+1, 0, 0, 0, time.Local)
	var out []map[string]any
	for _, h := range hours {
		when := h.When.In(time.Local)
		if hy, hm, hd := when.Date(); hy != y || hm != m || hd != d || when.Before(next) {
			continue
		}
		if int(when.Sub(next).Hours())%trendStep != 0 || when.Minute() != 0 {
			continue
		}
		out = append(out, map[string]any{"uhr": fmt.Sprintf("%d Uhr", when.Hour()), "grad": roundInt(h.Temp)})
	}
	return out
}

func roundInt(v float64) int { return int(math.Round(v)) }
