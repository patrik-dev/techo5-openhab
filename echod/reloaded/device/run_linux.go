//go:build linux

// Package device holds the parts of techo-reloaded that talk to the Echo Show hardware.
package device

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/hardware/led"
	"github.com/patrik-dev/techo5-openhab/echod/internal/hardware/mic"
	"github.com/patrik-dev/techo5-openhab/echod/internal/hardware/privacy"
	"github.com/patrik-dev/techo5-openhab/echod/internal/hardware/speaker"
	"github.com/patrik-dev/techo5-openhab/echod/internal/layout"
	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/hwdog"
	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/wake"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/airplay"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/announce"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/api"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/boot"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/camera"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/compat"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/gemini"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/live"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/mass"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/nearest"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/night"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/panel"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/radio"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/settings"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/share"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/timer"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/timetree"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/turn"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/update"
)

// State files of techo-reloaded on the device.
var (
	stateDir    = filepath.Dir(config.DefaultPath)
	turnsPath   = filepath.Join(stateDir, "turns.jsonl")
	timersPath  = filepath.Join(stateDir, "timers.json")
	phraseDir   = filepath.Join(stateDir, "phrases")
	announceDir = filepath.Join(stateDir, "announce")
	// webSessionsPath keeps the configuration page's logins (only hashes of the session IDs).
	webSessionsPath = filepath.Join(stateDir, "web-sessions.json")
	// logosDir keeps the station logos, fetched and scaled down (radio.Logos).
	logosDir = filepath.Join(stateDir, "logos")
	// recentPath keeps the stations heard last (radio.Recent).
	recentPath = filepath.Join(stateDir, "radio-recent.json")
	// sharePath keeps the key of the devices that share their settings (package share, 0600).
	sharePath = filepath.Join(stateDir, "share.json")
	// langDir keeps the languages Gemini translated (package i18n).
	langDir = "/data/techo-reloaded/lang"
	// timetreeSessionPath keeps the TimeTree session, timetreeCachePath the events of its search
	// window (timetree.Service, both 0600).
	timetreeSessionPath = filepath.Join(stateDir, "timetree-session.json")
	timetreeCachePath   = filepath.Join(stateDir, "timetree-cache.json")
)

// maxFallbackText is how much of the boot supervisor's fallback reason the page shows.
const maxFallbackText = 500

// fallbackText is why TECHO5 took over last (the boot supervisor's fallback file), "" if it did not.
func fallbackText() string {
	f, err := os.Open(filepath.Join(boot.DefaultOptions().StateDir, "fallback"))
	if err != nil {
		return ""
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, maxFallbackText))
	return strings.ToValidUTF8(strings.TrimSpace(string(b)), "")
}

// readTECHO5 reads the TECHO5 version of this Show once. One that reloaded was not tested on is only
// a warning here and a note on the page: reloaded keeps running.
func readTECHO5() api.TECHO5 {
	v, err := compat.ReadTECHO5(compat.ReleasePath)
	if err != nil {
		slog.Warn("TECHO5 version unknown", "err", err)
		return api.TECHO5{}
	}
	t := api.TECHO5{Version: v, Supported: compat.Supported(v)}
	if !t.Supported {
		slog.Warn(compat.Message(v), "techo5", v, "tested", compat.SupportedTECHO5)
	}
	return t
}

// withTECHO5 adds the TECHO5 version to every status answer.
func withTECHO5(f func() api.Status, t api.TECHO5) func() api.Status {
	return func() api.Status {
		st := f()
		st.TECHO5 = &t
		return st
	}
}

// clearFallback deletes the fallback record the page shows (the page's "Gelesen").
func clearFallback() error {
	return boot.ClearFallback(boot.DefaultOptions().StateDir)
}

// hostnames are the names the configuration page may be called by: the device's name and
// <name>.local (IP addresses and localhost always work).
func hostnames() []string {
	h, err := os.Hostname()
	h = strings.TrimSuffix(strings.TrimSpace(h), ".")
	if err != nil || h == "" || strings.EqualFold(h, "localhost") {
		return nil
	}
	return []string{h, h + ".local"}
}

// wakeModels lists the installed wake word models by ID, for the configuration page.
func wakeModels() []string {
	seen := map[string]bool{}
	ids := []string{}
	for _, dir := range modelDirs {
		models, err := wake.Installed(dir)
		if err != nil {
			continue
		}
		for _, m := range models {
			if !seen[m.ID] {
				seen[m.ID] = true
				ids = append(ids, m.ID)
			}
		}
	}
	if amazonOffered() {
		ids = append(ids, amazonModel)
	}
	sort.Strings(ids)
	return ids
}

const (
	warmEvery = 10 * time.Minute // item list refresh and phrase cache top-up
	// warmApart is the pause between the runner's phrases and the announcer's in one warm round,
	// so their syntheses do not come back to back (the free TTS quota allows 3 a minute).
	warmApart = time.Minute
)

// Run feeds the watchdog, holds the mute, opens speaker and microphones and
// runs the voice loop until ctx ends. If the speaker or the microphone stops
// (or the microphone delivers no frames for frameGapLimit), everything is
// ended and the error is returned; the caller then releases the hold
// (ExitOnError) and the process exits non-zero. Run itself never removes
// the hold while it still holds the devices or feeds the watchdog: on an
// error the teardown (closing the devices, stopping the watchdog feed) is
// bounded by boundTeardown, which releases the hold and exits the process
// if it hangs. If the parts do not stop within stopWithin, supervise
// releases the hold and exits at once. On a clean exit (ctx ended by a
// signal) the hold stays.
//
// Display, touch, announcements and the HTTP API are not vital: if the screen cannot be opened the
// daemon runs without it, and if one of them fails later it is logged and the rest runs on.
//
// store holds the running configuration. When a saved change needs a restart (RestartRequested),
// Run waits until the floor is free and the camera closed (at most restartWithin), ends all parts as
// on a clean exit and returns ErrRestart; the hold stays.
func Run(parent context.Context, store *settings.Store) (err error) {
	started := time.Now()
	cfg := store.Get()
	i18n.Use(cfg.Language, langDir)
	// ctx ends with parent (a signal) or for a restart.
	ctx, stopRun := context.WithCancel(parent)
	defer stopRun()
	var restarting atomic.Bool
	// The teardown, in reverse order; on an error it is bounded (boundTeardown).
	var cleanup []func()
	defer func() {
		if err != nil {
			boundTeardown(err)
		}
		for i := len(cleanup) - 1; i >= 0; i-- {
			cleanup[i]()
		}
	}()

	here, ok := board.Running(layout.Board)
	if !ok {
		return errors.New("dieses reloaded ist für " + board.Name + ", dieses Gerät ist " + here)
	}
	_ = os.MkdirAll("/run/techo5", 0o755)
	_ = os.WriteFile("/run/techo5/board", []byte(here+"\n"), 0o644)

	// Same rule as TECHO5's daemon: feed the watchdog on this board unless booted into rescue.
	if os.Getenv("TECHO5_RESCUE") == "" {
		stopDog, secs, err := hwdog.Start()
		if err != nil {
			slog.Warn("hardware watchdog not fed", "err", err)
		} else {
			slog.Info("hardware watchdog fed", "timeout_s", secs)
			cleanup = append(cleanup, stopDog)
		}
	}
	privacy.HoldTheMute()

	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}

	w, err := loadWake(cfg.Wake)
	if err != nil {
		return err
	}
	if cfg.Wake.Model == amazonModel {
		w.amazon = startAmazonWake(ctx)
		cleanup = append(cleanup, func() { w.amazon.close(amazonStop) })
	}

	sp := speaker.Get()
	if err := sp.Start(ctx); err != nil {
		return fmt.Errorf("speaker: %w", err)
	}
	cleanup = append(cleanup, func() { _ = sp.Close() })
	// The music lane. The player sets the media step from the music volume (0-10); replies and the
	// device's own sounds play at it, announcements at an offset from it. Stopped before the speaker
	// closes (cleanup runs in reverse).
	mout := newMusicOut(sp)
	player := music.NewPlayer(mout, cfg.Music.Volume, cfg.Music.DuckVolume)
	cleanup = append(cleanup, func() { player.Close(); mout.Close() })
	slog.Info("speaker ready", "volume_step", sp.Step(), "music_volume", player.Volume(), "duck_volume", cfg.Music.DuckVolume)

	src := mic.Get()
	if err := src.Start(ctx); err != nil {
		return fmt.Errorf("microphone: %w", err)
	}
	cleanup = append(cleanup, func() { _ = src.Close() })

	logf, err := os.OpenFile(turnsPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	cleanup = append(cleanup, func() { logf.Close() })

	var a *assistant
	timers := timer.New(realClock{}, func(t timer.Timer) {
		slog.Info("timer: done", "name", t.Name)
		a.ring(t)
	})
	brain := gemini.New(cfg.Gemini.APIKey, cfg.Gemini.Model, cfg.Gemini.TTSModel, cfg.Gemini.TTSVoice)
	brain.SetTTSFallback(cfg.Gemini.TTSFallback)
	house := openhab.New(cfg.OpenHAB.URL, cfg.OpenHAB.Token)
	runner := turn.NewRunner(brain, house, timers, speakerVoice{sp}, logf, cfg.OpenHAB.VoiceItems, phraseDir)
	runner.SetTimeout(cfg.Voice.Timeout.Duration)
	// Not set up (a fresh Show): without a Gemini key every turn answers that, on the screen, and no
	// Gemini call is made (gemini.ErrNotConfigured); without an openHAB address nothing asks openHAB
	// (openhab.ErrNotConfigured) and nothing follows it. Saving them on the page restarts the daemon.
	if !cfg.Gemini.Configured() {
		slog.Warn("gemini: not set up (no key); set it up on the page (port 8181)")
		runner.SetNotConfigured()
	} else if cfg.Voice.Mode == config.ModeLive {
		runner.SetLive(live.New(cfg.Gemini.APIKey, cfg.Gemini.LiveModel, cfg.Gemini.TTSVoice))
	}
	if !cfg.OpenHAB.Configured() {
		slog.Warn("openhab: not set up (no address); set it up on the page (port 8181)")
	}
	// TimeTree (read only): its section is live. The service reads it from ttSec, which follows the
	// store, so that Available (asked on every draw of the panel) never waits for the store's lock.
	// Only HTTPS to timetreeapp.com (the client's own guarded transport). Not set up, the sync part
	// waits silently, the voice offers no calendar tool and the panel no calendar page.
	ttChanges := store.Subscribe()
	ttSec := newTTSection(store.Get().TimeTree)
	safego.Go("timetree settings", func() { ttSec.follow(ctx, ttChanges) })
	tt := timetree.New(timetree.Options{
		Config:      ttSec.Get,
		Changed:     ttSec.Changed(),
		Client:      timetree.NewClient(timetree.ClientOptions{}),
		SessionPath: timetreeSessionPath,
		CachePath:   timetreeCachePath,
		Now:         time.Now,
		Loc:         time.Local,
	})
	runner.SetCalendar(tt)
	slog.Info("timetree", "available", tt.Available()) // never the e-mail

	// The night mode: one schedule for the dark screen, the wake word and the announcements' quiet
	// time (P5-R3). It and the display levels follow the store (the "settings" goroutine).
	sched := night.New(cfg.Night)
	var levels atomic.Pointer[config.Display]
	levels.Store(&cfg.Display)

	// The screen: without it (or without touch) the daemon still runs.
	var (
		disp *display.Display
		scr  *display.Screen
	)
	if board.HasRing {
		slog.Info("display: no screen on this device, its ring shows the state")
	} else if scr, err = display.Open(ctx); err != nil {
		slog.Warn("display: cannot open the screen, running without it", "err", err)
		scr, err = nil, nil
	} else {
		cleanup = append(cleanup, func() { _ = scr.Close() })
		// A touch panel that failed is logged once, by scr.RunTouch.
		disp = display.New(scr, cfg.Display, time.Now)
		disp.SetNightIdle(display.NewNightClock(time.Now))
		disp.SetPolicy(display.NightPolicy(sched, func() config.Display { return *levels.Load() }))
	}
	show := showOn(disp)
	var noticeLight func(bool)
	if board.HasRing {
		li := newLights(led.Get(), sched.Active)
		noticeLight = li.notice()
		if !cfg.Gemini.Configured() {
			li.setup() // no screen to say it on: orange until the page has been filled in
		}
		show = li.Show
	}

	// Music: radio and AirPlay through the one player. The receiver plays as the source "airplay"; a
	// sender's slider sets the player's volume (P6-R4); its covers go to the player's store, decoded
	// off the receiver's metadata goroutine (without a screen nobody would see them: none kept). The
	// programs' paths are TECHO5's (the defaults); iptables for the door is the default: run directly,
	// at most 10 s each.
	var (
		covers   *display.Covers
		feed     *coverFeed
		putCover func(key string, data []byte)
	)
	if disp != nil {
		covers = display.NewCovers()
		feed = newCoverFeed(covers.Put)
		putCover = feed.Put
	}
	rcv := airplay.New(airplay.Options{
		Enabled:   cfg.AirPlay.Enabled,
		Name:      cfg.AirPlay.Name,
		Mode:      cfg.AirPlay.Mode,
		JumpFile:  airplay.DefaultJumpFile,
		Pending:   mout.Pending,
		SetVolume: func(level int) { player.SetVolume(level) },
		Covers:    putCover,
	}, player)
	// Music Assistant: one client for the run (a new address or token restarts the daemon); its watch
	// tells the receiver when MA is the sender. Not set up: no client, and song_play says so.
	var (
		maC maClient
		maW *maWatch
		// maGroups is for the page's groups; no client leaves it a nil interface.
		maGroups api.MAGroups
	)
	if cfg.MusicAssistant.Configured() {
		cl := mass.New(cfg.MusicAssistant.URL, cfg.MusicAssistant.Token, nil)
		maGroups = cl
		maC = cl
		maW = newMAWatch(cl, rcv, cfg.AirPlay.Name, cfg.MusicAssistant.Player, time.Now)
	}
	mctl := newMusicCtl(player, func() []config.RadioStation { return store.Get().Radio.Favorites }, rcv, maC, maW)
	// The station logos (the page and the radio view); without the folder there are none.
	logos, lerr := radio.NewLogos(logosDir)
	if lerr != nil {
		slog.Warn("radio: station logos off", "err", lerr)
		logos = nil
	}
	// The radio view's model; every station that starts, by voice or on the view, is remembered.
	rc := newRadioCtl(store, mctl, radio.OpenRecent(recentPath), logos)
	mctl.onStart = rc.record
	runner.SetMusic(mctl)

	fl := newFloor(runner, voiceBusy(sp), player.Duck)
	a = newAssistant(cfg.Voice, runner, sp, src, w, fl, show, mout.raiseFloor)
	a.wakeAllowed = sched.WakeAllowed
	group := nearest.New(nearest.Options{Peers: cfg.Nearest.Peers, Discover: cfg.Nearest.Discover, Name: cfg.AirPlay.Name,
		Listen: cfg.API.Listen, Offset: float64(cfg.Nearest.Offset),
		Speaking: func() bool { return a.spoke.within(time.Now(), spokeFor) }})
	if a.group = group; group != nil {
		src.SetStandout(true) // how well a word was heard, over this room's noise
		slog.Info("nearest: only the best of the devices answers", "discover", cfg.Nearest.Discover, "entered", len(cfg.Nearest.Peers), "offset_db", cfg.Nearest.Offset)
	}
	a.musicOn = func() bool { _, on := player.Now(); return on }
	// After each turn what was heard and the answer stay on the screen for 8 s.
	runner.SetObserver(a.scene.exchange)

	// Announcements: cached speech, else Gemini TTS; without either only chime and banner.
	cache, cerr := announce.OpenCache(announceDir)
	if cerr != nil {
		slog.Warn("announce: no speech cache", "err", cerr)
		cache = nil
	} else {
		cache.SetVoice(cfg.Gemini.TTSVoice)
	}
	var tts announce.TTS // nil without a Gemini key: announcements are chime and banner (or cached speech)
	if cfg.Gemini.Configured() {
		tts = brain
	}
	ann := announce.New(cfg.Announce, tts, cache, newAnnouncePlayer(sp, mout), fl, show, time.Now)
	ann.SetQuota(runner) // one view of the free TTS quota for voice and announcements
	ann.SetQuiet(sched.Active)

	// The message of the house: the text of an openHAB item.
	var notes *notices
	if cfg.Notify.Item != "" && cfg.OpenHAB.Configured() {
		notes = newNotices(cfg.Notify.Item, cfg.Notify.Speak)
		notes.house, notes.say, notes.show, notes.screen = house, ann.Enqueue, show, disp != nil
		notes.night, notes.light = sched.Active, noticeLight
		runner.SetNotices(notes)
		a.readNotice = notes.ReadAny
	}
	// What is the same on every device: followed from here on, so no change is missed.
	shareChanges := store.Subscribe()
	shared := share.New(sharePath, store, func() string { return store.Get().AirPlay.Name }, group.Addrs)
	// The update of this device, started on its page or by another one of the group.
	checker := update.New(Version)
	updater := (&update.Installer{Checker: checker, Dir: boot.DefaultOptions().StateDir, Asset: board.Asset, Compat: board.CompatAsset,
		TECHO5: func() (string, error) { return compat.ReadTECHO5(compat.ReleasePath) }, Config: config.DefaultPath,
		Restart: store.RequestRestart, Supervised: os.Getenv(boot.SupervisedEnv) == "1"}).Init()
	updater.Peers = shared
	shared.SetUpdater(Version, updater)
	// The language: anything but German and English is translated by Gemini, once.
	var ask i18n.Generate
	if cfg.Gemini.Configured() {
		ask = func(ctx context.Context, system, text string) (string, error) {
			r, err := brain.Generate(ctx, gemini.Request{System: system,
				Contents: []gemini.Content{{Role: "user", Parts: []gemini.Part{{Text: text}}}}})
			return r.Text, err
		}
	}
	translator := i18n.NewTranslator(langDir, api.HelpPages(), ask, func(err error) bool { return errors.Is(err, gemini.ErrQuota) })

	// The doorbell camera. Open blocks up to ~2 s: it is called from the API's goroutines, never
	// from the display's; taps reach the view through the display.
	// Without a screen the viewer gets no show function: Open answers ErrNoScreen (API 503) and
	// starts no decoder or snapshot polling nobody could see.
	viewShow := show
	if disp == nil {
		viewShow = nil
	}
	viewer := camera.NewViewer(cfg.Cameras, viewShow)
	cleanup = append(cleanup, viewer.Close)
	// A camera's trigger item switching on shows it as POST /api/camera does (its view_seconds);
	// the panel's event stream carries the changes (startPanel).
	triggers := camera.NewTriggers(cfg.Cameras, func(name string) error { return viewer.Open(name, 0) })
	// The HTTP server: openHAB's /api/* and the configuration page with its logins.
	codes := api.NewLoginCodes(time.Now)
	cleanup = append(cleanup, codes.Close) // no code file outlives the daemon
	if cfg.Web.Enabled && disp == nil {
		// Without a screen there is no settings sheet to show a code: one is issued at start (in
		// /run/techo-reloaded/login-code, root only). With a screen the sheet issues one each time
		// it opens.
		_, until := codes.Issue()
		slog.Info("web: login code issued", "until", until.Format("15:04"))
	}
	techo5 := readTECHO5()
	// The station logos the page shows; without the folder the page shows none.
	var radioLogo func(ctx context.Context, u string) ([]byte, bool)
	if logos != nil {
		radioLogo = logos.PNG
	}
	var claims http.Handler // a nil *Group is not a nil Handler
	if group != nil {
		claims = group
	}
	handler := api.NewServer(api.Options{
		Nearest: claims, NearestFound: group.Found,
		API: cfg.API, Announcer: ann, Viewer: viewer,
		Status:        withTECHO5(statusFunc(Version, started, fl, viewer, player, rcv, maW), techo5), // a nil maW: MA not set up
		TECHO5:        techo5,
		TECHO5Tested:  compat.SupportedTECHO5,
		Settings:      store,
		Items:         house.Items,
		Models:        wakeModels,
		WakeEngine:    w.amazon.State,
		Codes:         codes,
		Sessions:      api.OpenSessions(webSessionsPath, time.Now),
		Hostnames:     hostnames(),
		Restart:       store.RequestRestart,
		Now:           time.Now,
		Fallback:      fallbackText,
		ClearFallback: clearFallback,
		MAGroups:      maGroups,
		MATest:        newMATest(func() string { return store.Get().AirPlay.Name }),
		AirPlay:       airplayPart(rcv),
		RadioSearch:   radioSearch,
		RadioLogo:     radioLogo,
		TimeTree:      timetreeStatus(tt),
		Share:         shared,
		Translation:   translator.State,
		Update:        checker,
		Updater:       updater,
		Diagnose:      func() string { return diagnose(store.Get(), techo5, started, w.amazon.State()) },
	})
	// Only now that a is set: an overdue saved timer rings at once.
	if err := timers.Persist(timersPath); err != nil {
		slog.Warn("timers not persisted", "err", err)
	}

	safego.Go("warm", func() {
		t := time.NewTicker(warmEvery)
		defer t.Stop()
		for {
			start := time.Now()
			runner.Warm(ctx)
			slog.Info("warm done", "items", runner.ItemCount(), "ms", time.Since(start).Milliseconds())
			if len(cfg.Announce.Phrases) > 0 {
				// Not right after the runner's syntheses, and not during a voice round.
				sleepCtx(ctx, warmApart)
				if fl.WaitIdle(ctx) == nil {
					ann.Warm(ctx)
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	})

	// Live changes: the music volume, the display levels and the night schedule.
	changes := store.Subscribe()
	safego.Go("settings", func() {
		vol, nightCfg := cfg.Music.Volume, cfg.Night
		for {
			select {
			case <-ctx.Done():
				return
			case c := <-changes:
				if c.Music.Volume != vol {
					vol = c.Music.Volume
					slog.Info("settings: music volume", "volume", player.SetVolume(vol))
				}
				if c.Display != *levels.Load() {
					levels.Store(&c.Display)
					slog.Info("settings: display", "brightness", c.Display.Brightness, "idle_brightness", c.Display.IdleBrightness)
				}
				if c.Night != nightCfg {
					nightCfg = c.Night
					sched.Set(nightCfg)
					slog.Info("settings: night", "enabled", nightCfg.Enabled, "from", nightCfg.From, "to", nightCfg.To,
						"screen", nightCfg.Screen, "brightness", nightCfg.Brightness, "wake", nightCfg.Wake)
				}
			}
		}
	})
	safego.Go("restart", func() {
		select {
		case <-ctx.Done():
			return
		case <-store.RestartRequested():
		}
		slog.Info("restart requested: waiting for the floor and the camera", "within", restartWithin.String())
		quiet := waitQuiet(ctx, func() bool { return !fl.Idle() || viewer.Showing() }, restartPoll, restartWithin)
		if ctx.Err() != nil {
			return
		}
		if !quiet {
			slog.Warn("restart: floor or camera still busy, restarting anyway", "after", restartWithin.String())
		}
		restarting.Store(true)
		// A clean stop waits for every part without a bound; a restart must not hang the Show.
		time.AfterFunc(restartStopWithin, func() {
			slog.Error("reloaded: stopping for the restart takes too long, exiting", "within", restartStopWithin.String())
			releaseHold(ErrRestart)
			exit(1)
		})
		stopRun()
	})

	slog.Info("night", "enabled", cfg.Night.Enabled, "from", cfg.Night.From, "to", cfg.Night.To, "screen", cfg.Night.Screen,
		"brightness", cfg.Night.Brightness, "wake", cfg.Night.Wake, "web", cfg.Web.Enabled)
	slog.Info("reloaded läuft", "mode", cfg.Voice.Mode, "live_model", cfg.Gemini.LiveModel, "max_listen", cfg.Voice.MaxListen.String(), "follow_up", cfg.Voice.FollowUp.String(),
		"timeout", cfg.Voice.Timeout.String(), "tts_model", cfg.Gemini.TTSModel, "tts_fallback", cfg.Gemini.TTSFallback)
	parts := []part{
		{"speaker", sp.Run},
		{"microphone", src.Run},
		{"voice loop", a.run},
		soft("announce", ann.Run),
		soft("api", func(ctx context.Context) error { return api.Serve(ctx, cfg.API, handler) }),
		soft("airplay", rcv.Run),
		soft("nearest", func(ctx context.Context) error {
			if group == nil {
				<-ctx.Done()
				return nil
			}
			return group.Run(ctx)
		}),
		soft("share", func(ctx context.Context) error { return shared.Run(ctx, shareChanges) }),
		soft("translation", func(ctx context.Context) error {
			sleepCtx(ctx, warmApart) // after what the voice needs at the start
			translator.Run(ctx)
			<-ctx.Done()
			return nil
		}),
		// Its own part: a TimeTree failure never touches the rest of the Show.
		soft("timetree", tt.Run),
	}
	if notes != nil {
		parts = append(parts, soft("notices", func(ctx context.Context) error { return notes.Run(ctx, house) }))
	}
	if maW != nil {
		parts = append(parts, soft("music assistant", maW.Run))
	}
	if disp != nil {
		// The player stage is the only reader of the player's change signal.
		stage := newPlayerStage(show, mctl, player.Changed(), covers)
		parts = append(parts, soft("display", disp.Run), soft("touch", scr.RunTouch), soft("player", stage.Run),
			soft("covers", feed.Run), soft("radio", rc.Run))
		// The radio view keeps the player down while it is open (renewed by each command from it).
		rm := rc.model(stage.Hold)
		// The settings sheet behind the panel's gear: the backlight follows a new brightness at once,
		// the save comes 2 s after the last change (and at the end, if one is still waiting).
		sheet := newSettingsCtl(store, mctl, codes, webURL(cfg.API.Listen))
		sheet.preview = func(d config.Display) { levels.Store(&d) }
		cleanup = append(cleanup, sheet.Close)
		sm := sheet.model()
		if !cfg.Web.Enabled {
			sm.WebURL, sm.LoginCode = nil, nil // no page: no address, no code
		}
		parts = append(parts, startPanel(ctx, cfg.Panel, disp, house, runner, timers, stage, &sm, &rm, calendarModel(tt), cfg.Cameras, triggers, notes)...)
	}
	if disp == nil {
		// No panel fetches the weather then, but the voice tool still answers from it.
		parts = append(parts, startWeather(cfg.Panel.Weather, house, runner)...)
	}
	if board.HasRing {
		parts = append(parts, soft("ring", runRing(led.Get())))
	}
	// The volume buttons: a step of the music volume (the same as "lauter"/"leiser" and the player's
	// - and +) with the level on the screen; over a ringing timer they stop the ring (as TECHO5).
	// The Dot's action button is a wake word by hand, and stops what runs (assistant.press).
	parts = append(parts, deviceButtons(&volumeKeys{
		step:     func(d int) int { return mctl.Volume(nil, &d) },
		level:    func() int { return mctl.Volume(nil, nil) },
		stopRing: a.ringer.requestStopCurrent,
		show:     show,
		now:      time.Now,
	}, a.press, func() {
		// Without a screen a login code lasts 5 minutes from the start; this makes a new one.
		if !cfg.Web.Enabled || disp != nil {
			return
		}
		_, until := codes.Issue()
		slog.Info("web: login code issued by the action button", "until", until.Format("15:04"))
		show(display.NewBanner("", time.Now().Add(2*time.Second)))
	}))
	err = supervise(ctx, parts...)
	switch {
	case err != nil:
		slog.Error("reloaded beendet mit Fehler", "err", err)
	case restarting.Load() && parent.Err() == nil:
		slog.Info("reloaded beendet für den Neustart")
		err = ErrRestart // bounded teardown too: a hang releases the hold rather than leave no daemon
	default:
		slog.Info("reloaded beendet")
	}
	return err
}

// panelRetry is how long the panel waits before it asks openHAB for the item list again.
const panelRetry = 30 * time.Second

// panelSwitch lets the panel switch an item by the voice system's rules (runner.CanSwitch,
// runner.CanSend: permission and command type, P4-R12) through the openHAB client.
type panelSwitch struct {
	runner *turn.Runner
	house  *openhab.Client
}

func (p panelSwitch) CanSwitch(ctx context.Context, name string) (ok, known bool) {
	return p.runner.CanSwitch(ctx, name)
}

func (p panelSwitch) CanSend(ctx context.Context, name, cmd string) (norm string, ok, known bool) {
	return p.runner.CanSend(ctx, name, cmd)
}

func (p panelSwitch) Send(ctx context.Context, name, cmd string) error {
	return p.house.Send(ctx, name, cmd)
}

// startPanel makes the control panel the idle picture at once (clock, timers, music pill and
// weather) and swaps its tiles in once they are resolved against openHAB's items (retried every
// 30 s while openHAB cannot be read; until then the tile area says they are loading). It returns
// the parts that keep it live: the event stream, the weather and the commander. Item names are
// house data: only counts are logged. sm is the settings sheet behind the gear (nil: no gear), rm the
// radio view beside the first page (nil: none); a swipe right on the player opens it too. cm is the
// calendar page behind the last tile page (nil: none).
// The cameras' trigger items (triggers, from cams) ride on the same event stream: it runs for them
// even when the panel itself has no item to follow.
func startPanel(ctx context.Context, pc config.Panel, disp *display.Display, house *openhab.Client,
	runner *turn.Runner, timers *timer.Timers, stage *playerStage, sm *display.SettingsModel, rm *display.RadioModel,
	cm *display.CalendarModel, cams map[string]config.Camera, triggers *camera.Triggers, notes *notices) []part {
	var names []string
	for _, t := range pc.Tiles {
		names = append(names, t.Item)
	}
	for _, p := range pc.Power {
		names = append(names, p.Item)
	}
	for _, n := range []string{pc.Weather.TempItem, pc.Weather.HighItem, pc.Weather.LowItem} {
		if n != "" {
			names = append(names, n)
		}
	}
	store := panel.NewStore(names)
	ws := panel.NewWeather(pc.Weather, store, panel.OpenMeteoForecast)
	// The voice tool "weather" answers from the same fetch (a copy of it, no call of its own); set
	// before the voice loop runs. Without a screen there is no panel and the tool says no location is set.
	runner.SetWeather(ws)
	cmd := panel.NewCommander(panelSwitch{runner, house}, store, time.Now)

	// One NewHome per Store (it is the only reader of the change signals); the tiles come later.
	hm := display.HomeModel{
		Loading: len(pc.Tiles) > 0,
		Store:   store,
		Cmd:     cmd,
		Weather: ws,
		Power:   pc.Power,
		Timers:  timers.List,
		Music: func() (music.Track, bool) {
			t, playing, _ := stage.Active()
			return t, playing
		},
		OpenPlayer:   stage.Open,
		MusicChanged: stage.HomeChanged(),
		Columns:      pc.Columns,
		Rows:         pc.Rows,
		Settings:     sm,
		Radio:        rm,
		Calendar:     cm,
	}
	if notes != nil {
		hm.Notice, hm.OpenNotice, hm.NoticeChanged = notes.Text, notes.Open, notes.changed
	}
	home := display.NewHome(ctx, hm)
	if rm != nil {
		stage.setRadio(home.OpenRadio)
	}
	disp.SetIdle(home)

	if !house.Configured() {
		// No openHAB address: no tiles to resolve, no events to follow, no trigger to check (the
		// tile area keeps saying it loads until openHAB is set up and the daemon restarted).
		slog.Info("panel: shown without openHAB (not set up)", "tiles_configured", len(pc.Tiles), "columns", pc.Columns, "rows", pc.Rows)
		return []part{soft("weather", ws.Run), soft("panel-cmd", cmd.Run)}
	}
	if len(pc.Tiles) > 0 {
		safego.Go("panel tiles", func() {
			for {
				items, err := house.Items(ctx)
				if err == nil {
					tiles, missing := panel.Resolve(pc, items)
					if len(missing) > 0 {
						slog.Warn("panel: tiles left out, openHAB does not know their items", "count", len(missing))
					}
					slog.Info("panel: tiles ready", "tiles", len(tiles))
					home.SetTiles(tiles)
					return
				}
				// The error is not logged: it could name the host.
				slog.Warn("panel: openHAB items unreadable, tiles wait", "retry_in", panelRetry)
				sleepCtx(ctx, panelRetry)
				if ctx.Err() != nil {
					return
				}
			}
		})
	}
	slog.Info("panel: shown", "tiles_configured", len(pc.Tiles), "power", len(pc.Power), "columns", pc.Columns, "rows", pc.Rows)

	parts := []part{soft("weather", ws.Run), soft("panel-cmd", cmd.Run)}
	var events panel.EventSource = house
	if triggers.Len() > 0 {
		events = panel.Tap(house, triggers.Changed)
		safego.Go("camera triggers check", func() { checkCameraTriggers(ctx, house, cams) })
		slog.Info("camera: trigger items followed", "count", triggers.Len())
	}
	if len(names) > 0 || triggers.Len() > 0 { // nothing to follow otherwise
		parts = append(parts, soft("panel-events", func(ctx context.Context) error { return panel.Watch(ctx, events, store) }))
	}
	return parts
}

// startWeather keeps the voice tool's weather on a device without a panel: the forecast and, from
// openHAB, the items configured for it.
func startWeather(wc config.WeatherCfg, house *openhab.Client, runner *turn.Runner) []part {
	var names []string
	for _, n := range []string{wc.TempItem, wc.HighItem, wc.LowItem} {
		if n != "" {
			names = append(names, n)
		}
	}
	store := panel.NewStore(names)
	ws := panel.NewWeather(wc, store, panel.OpenMeteoForecast)
	runner.SetWeather(ws)
	parts := []part{soft("weather", ws.Run)}
	if len(names) > 0 && house.Configured() {
		parts = append(parts, soft("weather-events", func(ctx context.Context) error { return panel.Watch(ctx, house, store) }))
	}
	return parts
}

// checkCameraTriggers logs once, as soon as openHAB's items can be read (retried every 30 s), each
// camera whose trigger item openHAB does not know or that is no Switch. The web page refuses such an
// item when it can ask openHAB; one saved while openHAB was down is only reported here. The log names
// the camera, never the item (house data).
func checkCameraTriggers(ctx context.Context, house *openhab.Client, cams map[string]config.Camera) {
	for {
		items, err := house.Items(ctx)
		if err == nil {
			for name, err := range camera.CheckTriggers(cams, items) {
				slog.Warn("camera: trigger item unknown to openHAB or not a Switch", "camera", name, "why", err)
			}
			return
		}
		sleepCtx(ctx, panelRetry)
		if ctx.Err() != nil {
			return
		}
	}
}
