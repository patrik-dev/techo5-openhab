package openhab

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func sse(typ, topic, payload string) string {
	return fmt.Sprintf("event: message\ndata: {\"topic\":%q,\"payload\":%q,\"type\":%q}\n\n", topic, payload, typ)
}

func TestEventsParsesStateChanged(t *testing.T) {
	var gotPath, gotQuery, gotAccept string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery, gotAccept = r.URL.Path, r.URL.RawQuery, r.Header.Get("Accept")
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ": keepalive\n\n")
		fmt.Fprint(w, sse("ItemStateChangedEvent", "openhab/items/Lamp/statechanged", `{"type":"OnOff","value":"ON","oldType":"OnOff","oldValue":"OFF"}`))
		fmt.Fprint(w, sse("ItemCommandEvent", "openhab/items/Lamp/command", `{"type":"OnOff","value":"OFF"}`))
		fmt.Fprint(w, sse("GroupItemStateChangedEvent", "openhab/items/Etage/Lamp/statechanged", `{"type":"Decimal","value":"3"}`))
		fmt.Fprint(w, "data: not json\n\n")
		fmt.Fprint(w, sse("ItemStateChangedEvent", "openhab/items/Temp/statechanged", `{"type":"Quantity","value":"21.5 °C","oldType":"UnDef","oldValue":"NULL"}`))
	}))
	defer srv.Close()
	var got []StateEvent
	err := New(srv.URL, "tok").Events(context.Background(), nil, func(e StateEvent) { got = append(got, e) })
	if err != nil {
		t.Fatalf("Events = %v, want nil on a clean end", err)
	}
	want := []StateEvent{{"Lamp", "ON", "OFF"}, {"Etage", "3", ""}, {"Temp", "21.5 °C", "NULL"}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("events %v, want %v", got, want)
	}
	if gotPath != "/rest/events" || gotAccept != "text/event-stream" {
		t.Errorf("path %q accept %q", gotPath, gotAccept)
	}
	if gotQuery != "topics=openhab/items/*/statechanged,openhab/items/*/*/statechanged" {
		t.Errorf("query %q", gotQuery)
	}
}

func TestEventsSendsToken(t *testing.T) {
	const token = "geheimes-token-123"
	var auth string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		w.WriteHeader(status)
	}))
	c := New(srv.URL, token)
	if err := c.Events(context.Background(), nil, func(StateEvent) {}); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer "+token {
		t.Errorf("Authorization = %q", auth)
	}
	for _, st := range []int{401, 403, 500, 404} {
		status = st
		err := c.Events(context.Background(), nil, func(StateEvent) {})
		if err == nil || strings.Contains(err.Error(), token) {
			t.Errorf("status %d: err %v", st, err)
		}
	}
	srv.Close()
	err := c.Events(context.Background(), nil, func(StateEvent) {})
	if !errors.Is(err, ErrUnreachable) || strings.Contains(err.Error(), token) {
		t.Errorf("closed server: %v", err)
	}
}

func TestEventsIdleTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, sse("ItemStateChangedEvent", "openhab/items/A/statechanged", `{"value":"1"}`))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	c := New(srv.URL, "t")
	c.eventIdle = 150 * time.Millisecond
	var n int
	start := time.Now()
	err := c.Events(context.Background(), nil, func(StateEvent) { n++ })
	if !errors.Is(err, ErrEventsIdle) {
		t.Fatalf("err = %v, want ErrEventsIdle", err)
	}
	if n != 1 || time.Since(start) > 3*time.Second {
		t.Errorf("events %d after %v", n, time.Since(start))
	}
}

func TestEventsContextCancel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err := New(srv.URL, "t").Events(ctx, nil, func(StateEvent) {})
	if err == nil || errors.Is(err, ErrEventsIdle) {
		t.Errorf("err = %v", err)
	}
}

func TestEventsLongLineIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "data: "+strings.Repeat("x", 70<<10)+"\n\n")
	}))
	defer srv.Close()
	err := New(srv.URL, "t").Events(context.Background(), nil, func(StateEvent) { t.Error("event from a long line") })
	if err == nil || !strings.Contains(err.Error(), "64 KiB") {
		t.Errorf("err = %v", err)
	}
}

func TestEventsCRLFAndMultiLineData(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "event: message\r\ndata: {\"topic\":\"openhab/items/A/statechanged\",\r\ndata: \"payload\":\"{\\\"value\\\":\\\"7\\\"}\",\"type\":\"ItemStateChangedEvent\"}\r\n\r\n")
		fmt.Fprint(w, "data:{\"topic\":\"openhab/items/B/statechanged\",\"payload\":\"{\\\"value\\\":\\\"8\\\"}\",\"type\":\"ItemStateChangedEvent\"}\r\n\r\n")
	}))
	defer srv.Close()
	var got []StateEvent
	if err := New(srv.URL, "t").Events(context.Background(), nil, func(e StateEvent) { got = append(got, e) }); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(got) != fmt.Sprint([]StateEvent{{"A", "7", ""}, {"B", "8", ""}}) {
		t.Errorf("events %v", got)
	}
}

func TestEventsManyShortDataLinesAreCapped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for i := 0; i < 100; i++ {
			fmt.Fprint(w, "data: "+strings.Repeat("x", 1000)+"\n")
		}
		fmt.Fprint(w, "\n")
	}))
	defer srv.Close()
	err := New(srv.URL, "t").Events(context.Background(), nil, func(StateEvent) {})
	if err == nil || !strings.Contains(err.Error(), "64 KiB") {
		t.Errorf("err = %v", err)
	}
}

func TestEventsOpenedBeforeFirstEvent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, sse("ItemStateChangedEvent", "openhab/items/A/statechanged", `{"value":"1"}`))
	}))
	defer srv.Close()
	var order []string
	_ = New(srv.URL, "t").Events(context.Background(), func() { order = append(order, "opened") }, func(StateEvent) { order = append(order, "event") })
	if fmt.Sprint(order) != "[opened event]" {
		t.Errorf("order %v", order)
	}
	// a refused stream never calls opened
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) }))
	defer bad.Close()
	_ = New(bad.URL, "t").Events(context.Background(), func() { t.Error("opened on a 401") }, func(StateEvent) {})
}

// wrappedTransport stands for the transport a TECHO5 package installs as http.DefaultTransport on
// the device (internal/feature/diag wraps it): not an *http.Transport.
type wrappedTransport struct{ base http.RoundTripper }

func (w wrappedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return w.base.RoundTrip(r)
}

func TestNewWithWrappedDefaultTransport(t *testing.T) {
	prev := http.DefaultTransport
	http.DefaultTransport = wrappedTransport{base: prev}
	defer func() { http.DefaultTransport = prev }()

	c := New("http://openhab.invalid:8080", "token")
	tr, ok := c.events.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("events transport is %T, want *http.Transport", c.events.Transport)
	}
	if tr.ResponseHeaderTimeout != connectBudget || tr.TLSHandshakeTimeout != connectBudget {
		t.Fatalf("timeouts %v/%v, want %v", tr.ResponseHeaderTimeout, tr.TLSHandshakeTimeout, connectBudget)
	}
	if tr.Proxy == nil {
		t.Fatal("no proxy function: the environment's proxy settings would be ignored")
	}
}

// Only changes count: openHAB's state, state-updated and predicted events repeat a state (ON after
// ON) and would show a triggered camera again without a change, so parsing drops them.
func TestParseStateEventDropsNonChanges(t *testing.T) {
	for _, typ := range []string{"ItemStateEvent", "ItemStateUpdatedEvent", "ItemStatePredictedEvent"} {
		topic := "openhab/items/Demo_Klingel/state"
		data := strings.TrimSuffix(strings.TrimPrefix(sse(typ, topic, `{"type":"OnOff","value":"ON"}`), "event: message\ndata: "), "\n\n")
		if ev, ok := parseStateEvent(data); ok {
			t.Errorf("%s parsed as %+v", typ, ev)
		}
	}
	data := strings.TrimSuffix(strings.TrimPrefix(sse("ItemStateChangedEvent", "openhab/items/Demo_Klingel/statechanged", `{"type":"OnOff","value":"ON","oldValue":"OFF"}`), "event: message\ndata: "), "\n\n")
	if ev, ok := parseStateEvent(data); !ok || ev.Item != "Demo_Klingel" || ev.State != "ON" {
		t.Errorf("changed event: %+v %v", ev, ok)
	}
}
