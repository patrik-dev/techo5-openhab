package device

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/announce"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/display"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/panel"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

const (
	noticeMax   = 500 // runes shown and read, as an announcement
	noticeShown = 30 * time.Second
	noticeClear = 10 * time.Second // the item is emptied within this or not at all
	noticeNight = time.Minute      // how often the light looks whether it is night
)

// notices is the household's message: the text of an openHAB item. While there is one, the ring breathes
// orange and the panel has an orange pill; heard or dismissed, the item is emptied, and with it the message
// is gone on every device that follows the same item.
type notices struct {
	item  string
	speak bool // read a new one out at once
	house interface {
		Send(ctx context.Context, name, cmd string) error
	}
	say    func(announce.Request) error
	show   func(display.Scene) func()
	screen bool
	night  func(time.Time) bool
	light  func(on bool) // nil: no ring

	changed chan struct{}

	mu    sync.Mutex
	text  string
	known bool // the item's state was read once: what was there before is no news
	close func()
	// reading: it is being read out, or waits for its turn.
	reading bool
}

func newNotices(item string, speak bool) *notices {
	return &notices{item: item, speak: speak, changed: make(chan struct{}, 1)}
}

// noticeText is the message in an item's state, "" for none.
func noticeText(raw string) string {
	switch raw = strings.TrimSpace(raw); raw {
	case "", "NULL", "UNDEF", "-":
		return ""
	}
	if r := []rune(raw); len(r) > noticeMax {
		raw = string(r[:noticeMax]) + " …"
	}
	return raw
}

// Text is the message now, "" for none.
func (n *notices) Text() string {
	if n == nil {
		return ""
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.text
}

// set takes the item's state.
func (n *notices) set(raw string) {
	text := noticeText(raw)
	n.mu.Lock()
	first := !n.known
	n.known = true
	if text == n.text {
		n.mu.Unlock()
		return
	}
	n.text = text
	n.mu.Unlock()
	select {
	case n.changed <- struct{}{}:
	default:
	}
	n.relight()
	n.hide()
	if text == "" {
		slog.Info("notice: gone")
		return
	}
	slog.Info("notice: new", "chars", len([]rune(text)), "at_start", first)
	if first {
		return // the pill or the ring says it; a restart must not read it again
	}
	if n.night != nil && n.night(time.Now()) {
		return // the pill or the ring says it in the morning
	}
	n.Open()
	if n.speak {
		if err := n.say(announce.Request{Text: text}); err != nil {
			slog.Warn("notice: not read out", "err", err)
		}
	}
}

func (n *notices) relight() {
	if n.light != nil {
		n.light(n.Text() != "" && (n.night == nil || !n.night(time.Now())))
	}
}

// Open shows the message with its buttons (nothing without a screen).
func (n *notices) Open() {
	text := n.Text()
	if text == "" || !n.screen {
		return
	}
	n.hide()
	c := n.show(display.NewNotice(text, time.Now().Add(noticeShown), n.Read, n.Dismiss))
	n.mu.Lock()
	n.close = c
	n.mu.Unlock()
}

func (n *notices) hide() {
	n.mu.Lock()
	c := n.close
	n.close = nil
	n.mu.Unlock()
	if c != nil {
		c()
	}
}

// Read reads the message out, at night too: someone asked for it. Only once it was heard is it dismissed.
func (n *notices) Read() { n.ReadAny() }

// ReadAny is Read and reports whether there was a message.
func (n *notices) ReadAny() bool {
	text := n.Text()
	if text == "" {
		return false
	}
	n.mu.Lock()
	busy := n.reading
	n.reading = true
	n.mu.Unlock()
	if busy {
		return true
	}
	end := func() {
		n.mu.Lock()
		n.reading = false
		n.mu.Unlock()
	}
	err := n.say(announce.Request{Text: text, Asked: true, Done: func(spoken bool) {
		end()
		if spoken {
			n.dismiss(text)
		}
	}})
	if err != nil {
		end()
		slog.Warn("notice: not read out", "err", err)
	}
	return true
}

// Dismiss empties the item.
func (n *notices) Dismiss() { n.dismiss(n.Text()) }

func (n *notices) dismiss(text string) {
	if text == "" {
		return
	}
	safego.Go("notice", func() { _ = n.empty(context.Background(), text) })
}

// empty empties the item, unless another message than text is there by now.
func (n *notices) empty(ctx context.Context, text string) error {
	if n.Text() != text {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, noticeClear)
	defer cancel()
	if err := n.house.Send(ctx, n.item, ""); err != nil {
		slog.Warn("notice: the item could not be emptied", "err", err)
		return err
	}
	n.set("")
	return nil
}

// Clear is Dismiss for the voice tool, which says whether it worked.
func (n *notices) Clear(ctx context.Context) error { return n.empty(ctx, n.Text()) }

// Run follows the item until ctx ends.
func (n *notices) Run(ctx context.Context, events panel.EventSource) error {
	store := panel.NewStore([]string{n.item})
	safego.Go("notice item", func() {
		t := time.NewTicker(noticeNight)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-store.Changed():
				if raw, ok := store.Get(n.item); ok {
					n.set(raw)
				}
			case <-t.C:
				n.relight()
			}
		}
	})
	return panel.Watch(ctx, events, store)
}
