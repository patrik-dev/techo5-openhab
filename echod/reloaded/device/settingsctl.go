package device

import (
	"errors"
	"log/slog"
	"math"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/api"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/settings"
)

const (
	// brightnessSaveAfter: a brightness set on the sheet is saved once it has stood this long.
	brightnessSaveAfter = 2 * time.Second
	// sheetSaveTries is how often a save from the sheet is tried when the configuration keeps
	// changing between reading its revision and saving.
	sheetSaveTries    = 3
	minIdleBrightness = 4
)

// settingsCtl is what the settings sheet on the device changes: brightness and night mode are
// saved in the configuration (through the store, so the page and the sheet never overwrite each
// other's changes), the volume only for the running daemon.
type settingsCtl struct {
	st    *settings.Store
	mc    display.MusicControl
	codes *api.LoginCodes
	url   func() string
	// after starts a timer (time.AfterFunc); its result stops it.
	after func(time.Duration, func()) func() bool
	// preview, if set, gets new display levels at once (the backlight follows before the save).
	preview func(config.Display)
	// beforeSave, if set, runs between reading the revision and saving (tests).
	beforeSave func()

	mu      sync.Mutex
	pending int         // the brightness level (1-10) not saved yet, 0 for none
	stop    func() bool // stops the timer of the pending save
}

// newSettingsCtl makes the device's settings for the sheet (its model): brightness n (1-10) is
// saved as display.brightness round(255·n/10) and display.idle_brightness max(4, brightness/4), 2 s
// after the last change; the night switch saves night.enabled at once; the volume is set on mc only.
// url is the configuration page's address; each LoginCode issues a new code from codes.
func newSettingsCtl(st *settings.Store, mc display.MusicControl, codes *api.LoginCodes, url func() string) *settingsCtl {
	return &settingsCtl{st: st, mc: mc, codes: codes, url: url,
		after: func(d time.Duration, f func()) func() bool {
			return time.AfterFunc(d, func() { safego.Run("settings sheet save", f) }).Stop
		}}
}

// model is the sheet's view of c.
func (c *settingsCtl) model() display.SettingsModel {
	return display.SettingsModel{
		Brightness:    c.brightness,
		SetBrightness: c.setBrightness,
		Volume:        func() int { return c.mc.Volume(nil, nil) },
		SetVolume:     func(n int) { c.mc.Volume(&n, nil) },
		Night: func() (bool, string, string) {
			n := c.st.Get().Night
			return n.Enabled, n.From, n.To
		},
		SetNight:  c.setNight,
		WebURL:    c.url,
		LoginCode: c.codes.Issue,
	}
}

// displayLevels are the backlight levels for brightness n (1-10, clamped).
func displayLevels(n int) config.Display {
	n = min(max(n, 1), 10)
	b := int(math.Round(255 * float64(n) / 10))
	return config.Display{Brightness: b, IdleBrightness: max(minIdleBrightness, b/4)}
}

// brightnessLevel is the level 1-10 nearest to backlight level b (0-255).
func brightnessLevel(b int) int {
	return min(max(int(math.Round(float64(b)*10/255)), 1), 10)
}

func (c *settingsCtl) brightness() int {
	c.mu.Lock()
	p := c.pending
	c.mu.Unlock()
	if p > 0 {
		return p
	}
	return brightnessLevel(c.st.Get().Display.Brightness)
}

// setBrightness shows level n at once (preview) and saves it 2 s after the last change. It does not
// block (it is called on the display's goroutine).
func (c *settingsCtl) setBrightness(n int) {
	n = min(max(n, 1), 10)
	c.mu.Lock()
	c.pending = n
	if c.stop != nil {
		c.stop()
	}
	c.stop = c.after(brightnessSaveAfter, c.saveBrightness)
	c.mu.Unlock()
	if c.preview != nil {
		c.preview(displayLevels(n))
	}
}

// saveBrightness saves the pending brightness, if there is one.
func (c *settingsCtl) saveBrightness() {
	c.mu.Lock()
	n := c.pending
	c.mu.Unlock()
	if n == 0 {
		return
	}
	d := displayLevels(n)
	c.write("brightness", func(cfg *config.Config) { cfg.Display = d })
	c.mu.Lock()
	if c.pending == n { // not changed again meanwhile
		c.pending = 0
	}
	c.mu.Unlock()
}

// Close saves a brightness not saved yet and stops its timer.
func (c *settingsCtl) Close() {
	c.mu.Lock()
	if c.stop != nil {
		c.stop()
		c.stop = nil
	}
	c.mu.Unlock()
	c.saveBrightness()
}

func (c *settingsCtl) setNight(on bool) {
	c.write("night", func(cfg *config.Config) { cfg.Night.Enabled = on })
}

// write saves f's change on top of the current configuration (writeConfig); a failure is logged.
func (c *settingsCtl) write(what string, f func(*config.Config)) {
	_ = writeConfig(c.st, what, func(cfg *config.Config) error { f(cfg); return nil }, c.beforeSave)
}

// writeConfig saves f's change on top of the current configuration. It goes through UpdateIf with
// the revision it just read: if another change (from the page) was saved in between, it reads the
// configuration again and applies f to that, so the other change stays; f checks what it needs
// again on each try. It tries sheetSaveTries times, once only when the file was changed from outside
// (the daemon restarts to load it). f's own error ends it at once. beforeSave, if set, runs between
// reading the revision and saving (tests). The error says why nothing was saved.
func writeConfig(st *settings.Store, what string, f func(*config.Config) error, beforeSave func()) error {
	var err error
	for range sheetSaveTries {
		rev := st.Revision()
		if beforeSave != nil {
			beforeSave()
		}
		if _, _, err = st.UpdateIf(rev, f); err == nil {
			slog.Info("settings: saved on the Show", "what", what)
			return nil
		}
		if !errors.Is(err, settings.ErrStale) || errors.Is(err, settings.ErrChangedOutside) {
			slog.Warn("settings: not saved on the Show", "what", what, "err", err)
			return err
		}
	}
	slog.Warn("settings: not saved on the Show, the configuration kept changing", "what", what)
	return err
}

// netIface is a network interface as webURLFrom needs it.
type netIface struct {
	name     string
	up       bool
	loopback bool
	addrs    []net.IP
}

// interfaces lists the device's network interfaces.
func interfaces() []netIface {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []netIface
	for _, i := range ifs {
		n := netIface{name: i.Name, up: i.Flags&net.FlagUp != 0, loopback: i.Flags&net.FlagLoopback != 0}
		addrs, err := i.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok {
				n.addrs = append(n.addrs, ipn.IP)
			}
		}
		out = append(out, n)
	}
	return out
}

// webURL is the configuration page's address for the API listening on listen (see webURLFrom),
// read from the interfaces at each call.
func webURL(listen string) func() string {
	return func() string { return webURLFrom(interfaces(), listen) }
}

// webURLFrom is "http://<ip>:<port>/": the port from listen; the address listen names, else the
// first IPv4 address of wlan0, else the first of any other interface that is up (not loopback or
// link-local). "" when there is none.
func webURLFrom(ifs []netIface, listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil || port == "" {
		port = "8181"
	}
	if p, err := strconv.Atoi(port); err != nil || p <= 0 || p > 65535 {
		return ""
	}
	if ip := net.ParseIP(host); ip != nil && !ip.IsUnspecified() && ip.To4() != nil {
		return "http://" + ip.To4().String() + ":" + port + "/"
	}
	usable := func(i netIface) net.IP {
		if !i.up || i.loopback {
			return nil
		}
		for _, a := range i.addrs {
			if v4 := a.To4(); v4 != nil && !v4.IsLoopback() && !v4.IsLinkLocalUnicast() && !v4.IsUnspecified() {
				return v4
			}
		}
		return nil
	}
	for _, i := range ifs {
		if i.name == "wlan0" {
			if ip := usable(i); ip != nil {
				return "http://" + ip.String() + ":" + port + "/"
			}
		}
	}
	for _, i := range ifs {
		if ip := usable(i); ip != nil {
			return "http://" + ip.String() + ":" + port + "/"
		}
	}
	return ""
}
