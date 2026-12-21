package panel

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/openmeteo"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

// week is a seven-day forecast as Open-Meteo gives it with forecastDays = 7: today first.
func week() ([]openmeteo.Day, openmeteo.Now) {
	start := time.Date(2026, 12, 19, 0, 0, 0, 0, time.Local)
	var days []openmeteo.Day
	for i := 0; i < 7; i++ {
		days = append(days, openmeteo.Day{When: start.AddDate(0, 0, i), Condition: "rainy", High: float64(10 + i), Low: float64(i), Rain: 10 * i})
	}
	now := openmeteo.Now{Condition: "cloudy", Temp: 7.5, Hours: []openmeteo.Hour{{When: start.Add(13 * time.Hour), Temp: 8}}}
	return days, now
}

func weekFetch(fail *bool) ForecastFunc {
	return func(context.Context, float64, float64) (openmeteo.Now, []openmeteo.Day, error) {
		if fail != nil && *fail {
			return openmeteo.Now{}, nil, errors.New("offline")
		}
		days, now := week()
		return now, days, nil
	}
}

func TestForecastDaysIsAWeek(t *testing.T) {
	if forecastDays != 7 {
		t.Errorf("forecastDays = %d, want 7 (the voice tool answers up to six days ahead)", forecastDays)
	}
}

// With seven days fetched the panel still shows today's high and low, nothing else changes.
func TestWeatherNowUnchangedWithAWeek(t *testing.T) {
	w := newWeather(config.WeatherCfg{Latitude: f64(50), Longitude: f64(8)}, NewStore(nil), weekFetch(nil), newClock())
	if err := w.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := Weather{Icon: "weather-cloudy", Temp: 7.5, High: 10, Low: 0, OK: true, HaveHighLow: true}
	if got := w.Now(); got != want {
		t.Errorf("Now = %+v, want %+v", got, want)
	}
}

func TestWeatherForecastSnapshot(t *testing.T) {
	clk := newClock()
	fail := false
	w := newWeather(config.WeatherCfg{Latitude: f64(50), Longitude: f64(8)}, NewStore(nil), weekFetch(&fail), clk)
	if f := w.Forecast(); !f.Located || f.Fresh || len(f.Days) != 0 || !f.Fetched.IsZero() {
		t.Errorf("before the first fetch: %+v", f)
	}
	if err := w.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	f := w.Forecast()
	if !f.Located || !f.Fresh || !f.Fetched.Equal(clk.Now()) {
		t.Errorf("after a fetch: located %v fresh %v fetched %v", f.Located, f.Fresh, f.Fetched)
	}
	days, now := week()
	if len(f.Days) != 7 || f.Days[6] != days[6] || f.Now.Temp != now.Temp || f.Now.Condition != now.Condition || len(f.Now.Hours) != 1 {
		t.Errorf("snapshot %+v", f)
	}
	// A copy: what the caller does with it does not reach the source.
	f.Days[0].High = 99
	f.Now.Hours[0].Temp = 99
	if g := w.Forecast(); g.Days[0].High != 10 || g.Now.Hours[0].Temp != 8 {
		t.Errorf("snapshot shares memory with the source: %+v", g)
	}
	// Failures keep it for 3 hours, then it is no longer fresh.
	fail = true
	clk.advance(3*time.Hour + time.Minute)
	_ = w.refresh(context.Background())
	if g := w.Forecast(); g.Fresh || !g.Located {
		t.Errorf("after 3h01 without a fetch: fresh %v located %v", g.Fresh, g.Located)
	}
}

func TestWeatherForecastWithoutCoordinates(t *testing.T) {
	w := newWeather(config.WeatherCfg{TempItem: "T"}, NewStore([]string{"T"}), nil, newClock())
	if f := w.Forecast(); f.Located || f.Fresh {
		t.Errorf("no coordinates: %+v", f)
	}
	var nilSource *WeatherSource
	if f := nilSource.Forecast(); f.Located || f.Fresh {
		t.Errorf("no source: %+v", f)
	}
}

// The items that win on the panel win in the snapshot too: what is said matches what is shown.
func TestWeatherForecastItemsWin(t *testing.T) {
	s := NewStore([]string{"T", "H", "L"})
	cfg := config.WeatherCfg{Latitude: f64(1), Longitude: f64(2), TempItem: "T", HighItem: "H", LowItem: "L"}
	w := newWeather(cfg, s, weekFetch(nil), newClock())
	_ = w.refresh(context.Background())
	s.Set("T", "21.5 °C")
	s.Set("H", "25 °C")
	s.Set("L", "NULL")
	f := w.Forecast()
	if f.Now.Temp != 21.5 || f.Days[0].High != 25 || f.Days[0].Low != 0 || f.Days[1].High != 11 {
		t.Errorf("items: now %v, today %+v, tomorrow %+v", f.Now.Temp, f.Days[0], f.Days[1])
	}
}

// After midnight, until the next fetch, Days[0] is yesterday: the high and low items are today's
// and must not land on it.
func TestWeatherForecastItemsOnlyForToday(t *testing.T) {
	s := NewStore([]string{"H", "L"})
	cfg := config.WeatherCfg{Latitude: f64(1), Longitude: f64(2), HighItem: "H", LowItem: "L"}
	clk := newClock()
	w := newWeather(cfg, s, weekFetch(nil), clk)
	_ = w.refresh(context.Background())
	s.Set("H", "25 °C")
	s.Set("L", "3 °C")
	clk.mu.Lock()
	clk.now = time.Date(2026, 12, 19, 18, 0, 0, 0, time.Local)
	clk.mu.Unlock()
	if f := w.Forecast(); f.Days[0].High != 25 || f.Days[0].Low != 3 {
		t.Errorf("same evening: today %+v", f.Days[0])
	}
	clk.mu.Lock()
	clk.now = time.Date(2026, 12, 20, 0, 30, 0, 0, time.Local)
	clk.mu.Unlock()
	f := w.Forecast()
	if f.Days[0].High != 10 || f.Days[0].Low != 0 || f.Days[1].High != 11 {
		t.Errorf("after midnight: yesterday %+v, today %+v", f.Days[0], f.Days[1])
	}
}
