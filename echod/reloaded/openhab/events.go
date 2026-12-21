package openhab

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

// StateEvent is a changed item state from the event stream. State is the raw openHAB value,
// for example "ON", "60" or "21.5 °C"; Old is the value before the change as the event names it
// (for example "OFF" or "NULL"), empty when the event carries none.
type StateEvent struct{ Item, State, Old string }

const (
	eventTopics   = "openhab/items/*/statechanged,openhab/items/*/*/statechanged"
	defaultIdle   = 5 * time.Minute
	maxEventLine  = 64 << 10
	connectBudget = 5 * time.Second
)

// ErrEventsIdle ends a stream that delivered nothing for the idle limit (5 minutes).
var ErrEventsIdle = errors.New("openhab: event stream idle")

// newEventsClient is an HTTP client with no overall timeout (the stream lives for hours) but a
// 5 s budget to connect and to receive the response headers.
func newEventsClient() *http.Client {
	tr := baseTransport()
	tr.DialContext = (&net.Dialer{Timeout: connectBudget, KeepAlive: 30 * time.Second}).DialContext
	tr.TLSHandshakeTimeout = connectBudget
	tr.ResponseHeaderTimeout = connectBudget
	return &http.Client{Transport: tr}
}

// baseTransport is a copy of http.DefaultTransport when that is an *http.Transport. On the device
// it is not: a TECHO5 package linked into reloaded (internal/feature/diag) wraps it, so then it is
// a transport of its own with the standard library's defaults.
func baseTransport() *http.Transport {
	if def, ok := http.DefaultTransport.(*http.Transport); ok {
		return def.Clone()
	}
	return &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}

// Events streams item state changes to fn until the connection ends (nil), a line is longer than
// 64 KiB or the connection fails (error), nothing arrives for 5 minutes (ErrEventsIdle) or ctx
// ends. opened, if not nil, is called once when the server has accepted the stream (status 200),
// before any event; fn is called from the calling goroutine, one event at a time. Errors never contain the token.
func (c *Client) Events(ctx context.Context, opened func(), fn func(StateEvent)) error {
	idle := c.eventIdle
	if idle <= 0 {
		idle = defaultIdle
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var idled atomic.Bool
	timer := time.AfterFunc(idle, func() { idled.Store(true); cancel() })
	defer timer.Stop()

	req, err := c.newRequest(ctx, http.MethodGet, "/rest/events", "topics="+eventTopics, "", "", "text/event-stream")
	if err != nil {
		return fmt.Errorf("openhab: event request: %w", err)
	}
	req.Header.Set("Cache-Control", "no-cache")
	client := c.events
	if client == nil {
		client = newEventsClient()
	}
	resp, err := client.Do(req)
	if err != nil {
		return c.streamErr(ctx, &idled, err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return ErrUnauthorized
	case resp.StatusCode >= 500:
		return fmt.Errorf("%w: status %d", ErrUnreachable, resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("openhab: event stream: unexpected status %d", resp.StatusCode)
	}

	if opened != nil {
		opened()
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 4096), maxEventLine)
	var data strings.Builder
	for sc.Scan() {
		timer.Reset(idle)
		line := sc.Text()
		switch {
		case line == "":
			if data.Len() > 0 {
				if ev, ok := parseStateEvent(data.String()); ok {
					fn(ev)
				}
				data.Reset()
			}
		case strings.HasPrefix(line, "data:"):
			if data.Len()+len(line) > maxEventLine {
				return errors.New("openhab: event longer than 64 KiB")
			}
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
		// "event:", "id:", "retry:" and ":" comments carry nothing we use.
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return errors.New("openhab: event line longer than 64 KiB")
		}
		return c.streamErr(ctx, &idled, err)
	}
	if idled.Load() {
		return ErrEventsIdle
	}
	return nil
}

// streamErr classifies a failed stream: idle limit, the caller's cancellation, or unreachable.
func (c *Client) streamErr(ctx context.Context, idled *atomic.Bool, err error) error {
	if idled.Load() {
		return ErrEventsIdle
	}
	return transportErr(ctx, err)
}

// parseStateEvent reads one SSE message of openHAB: {"topic","payload"(a JSON string),"type"}.
func parseStateEvent(data string) (StateEvent, bool) {
	var msg struct {
		Topic   string `json:"topic"`
		Payload string `json:"payload"`
		Type    string `json:"type"`
	}
	if json.Unmarshal([]byte(data), &msg) != nil {
		return StateEvent{}, false
	}
	if msg.Type != "ItemStateChangedEvent" && msg.Type != "GroupItemStateChangedEvent" {
		return StateEvent{}, false
	}
	parts := strings.Split(msg.Topic, "/") // openhab/items/<item>[/<member>]/statechanged
	if len(parts) < 4 || parts[0] != "openhab" || parts[1] != "items" || parts[2] == "" {
		return StateEvent{}, false
	}
	var p struct {
		Value    json.RawMessage `json:"value"`
		OldValue json.RawMessage `json:"oldValue"`
	}
	if json.Unmarshal([]byte(msg.Payload), &p) != nil || len(p.Value) == 0 {
		return StateEvent{}, false
	}
	return StateEvent{Item: parts[2], State: rawValue(p.Value), Old: rawValue(p.OldValue)}, true
}

// rawValue is a payload value as text: a JSON string unquoted, a number or boolean written bare as
// it is, nothing as "".
func rawValue(r json.RawMessage) string {
	if len(r) == 0 {
		return ""
	}
	var v string
	if json.Unmarshal(r, &v) != nil {
		v = string(r)
	}
	return v
}
