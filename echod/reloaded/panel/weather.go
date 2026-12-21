package panel

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/openmeteo"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

const (
	weatherEvery    = 15 * time.Minute
	weatherRetry    = time.Minute
	weatherMaxAge   = 3 * time.Hour
	forecastDays    = 2
	weatherFallback = "weather-cloudy"
)

// Weather is the weather line: an icon name, the temperature and today's high and low in °C.
// OK is false when there is nothing current to show; HaveHighLow is false when High and Low are not
// known (only a temperature item and no forecast), so the line leaves them out.
type Weather struct {
	Icon            string
	Temp, High, Low float64
	OK              bool
	HaveHighLow     bool
}

// ForecastFunc fetches the weather now and the coming days (today first) at a place.
type ForecastFunc func(ctx context.Context, lat, lon float64) (openmeteo.Now, []openmeteo.Day, error)

// OpenMeteoForecast is the real ForecastFunc: Open-Meteo, Celsius, two days.
func OpenMeteoForecast(ctx context.Context, lat, lon float64) (openmeteo.Now, []openmeteo.Day, error) {
	return openmeteo.Forecast(ctx, lat, lon, false, forecastDays)
}

// WeatherSource follows the weather. Items named in the configuration win over Open-Meteo, field
// by field; they must be among the names of the Store it is given.
type WeatherSource struct {
	cfg     config.WeatherCfg
	store   *Store
	fetch   ForecastFunc
	clk     clock
	changed chan struct{}

	mu       sync.Mutex
	have     bool
	fetched  time.Time
	cond     string
	temp     float64
	high     float64
	low      float64
	haveDays bool
}

// NewWeather returns a source that reads the configured items from s and, with coordinates in cfg,
// asks fetch every 15 minutes.
func NewWeather(cfg config.WeatherCfg, s *Store, fetch ForecastFunc) *WeatherSource {
	return newWeather(cfg, s, fetch, realClock{})
}

func newWeather(cfg config.WeatherCfg, s *Store, fetch ForecastFunc, clk clock) *WeatherSource {
	return &WeatherSource{cfg: cfg, store: s, fetch: fetch, clk: clk, changed: make(chan struct{}, 1)}
}

// Changed signals (buffer of one) that a fetch changed the forecast.
func (w *WeatherSource) Changed() <-chan struct{} { return w.changed }

// Run fetches the forecast now and every 15 minutes (a minute after a failure) until ctx ends. A
// failed fetch keeps the last forecast for up to 3 hours. Without coordinates there is nothing to
// fetch and Run only waits for ctx.
func (w *WeatherSource) Run(ctx context.Context) error {
	if w.cfg.Latitude == nil || w.cfg.Longitude == nil || w.fetch == nil {
		<-ctx.Done()
		return ctx.Err()
	}
	for {
		wait := weatherEvery
		if err := w.refresh(ctx); err != nil {
			wait = weatherRetry
		}
		if err := w.clk.Sleep(ctx, wait); err != nil {
			return err
		}
	}
}

// refresh fetches once.
func (w *WeatherSource) refresh(ctx context.Context) error {
	now, days, err := w.fetch(ctx, *w.cfg.Latitude, *w.cfg.Longitude)
	if err != nil {
		w.mu.Lock()
		stale := w.have && w.clk.Now().Sub(w.fetched) >= weatherMaxAge
		w.mu.Unlock()
		if stale {
			w.signal() // the line goes away
		}
		return err
	}
	w.mu.Lock()
	w.have, w.fetched = true, w.clk.Now()
	w.cond, w.temp = now.Condition, now.Temp
	w.haveDays = len(days) > 0
	if w.haveDays {
		w.high, w.low = days[0].High, days[0].Low
	}
	w.mu.Unlock()
	w.signal()
	return nil
}

func (w *WeatherSource) signal() {
	poke(w.changed)
}

// itemValue is the number in a configured item's state.
func (w *WeatherSource) itemValue(name string) (float64, bool) {
	if name == "" {
		return 0, false
	}
	raw, ok := w.store.Get(name)
	if !ok || unknown(raw) {
		return 0, false
	}
	v, _, ok := splitNumber(raw)
	return v, ok
}

// Now is the weather line to show now.
func (w *WeatherSource) Now() Weather {
	w.mu.Lock()
	fresh := w.have && w.clk.Now().Sub(w.fetched) < weatherMaxAge
	cond, temp, high, low, haveDays := w.cond, w.temp, w.high, w.low, w.haveDays
	w.mu.Unlock()

	var out Weather
	hiOK, loOK := false, false
	if fresh {
		out = Weather{Icon: WeatherIcon(cond), Temp: temp, OK: true}
		if haveDays {
			out.High, out.Low = high, low
			hiOK, loOK = true, true
		}
	}
	if v, ok := w.itemValue(w.cfg.TempItem); ok {
		out.Temp, out.Icon, out.OK = v, "thermometer", true
	}
	if !out.OK {
		return Weather{}
	}
	if v, ok := w.itemValue(w.cfg.HighItem); ok {
		out.High, hiOK = v, true
	}
	if v, ok := w.itemValue(w.cfg.LowItem); ok {
		out.Low, loOK = v, true
	}
	out.HaveHighLow = hiOK && loOK
	return out
}

var weatherIcons = map[string]string{
	"sunny": "weather-sunny", "clear-night": "weather-night", "partlycloudy": "weather-partly-cloudy",
	"cloudy": "weather-cloudy", "fog": "weather-fog", "rainy": "weather-rainy", "pouring": "weather-pouring",
	"snowy": "weather-snowy", "snowy-rainy": "weather-snowy-rainy", "lightning": "weather-lightning",
	"lightning-rainy": "weather-lightning-rainy", "hail": "weather-hail", "windy": "weather-windy",
}

// WeatherIcon is the icon name for a Home Assistant weather condition; unknown ones are a cloud.
func WeatherIcon(condition string) string {
	if icon, ok := weatherIcons[strings.TrimSpace(condition)]; ok {
		return icon
	}
	return weatherFallback
}
