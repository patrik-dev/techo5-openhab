package gemini

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// l16Event is one SSE data payload holding L16 audio at rate.
func l16Event(rate int, samples ...int16) []byte {
	raw := make([]byte, 2*len(samples))
	for i, s := range samples {
		raw[2*i], raw[2*i+1] = byte(uint16(s)), byte(uint16(s)>>8)
	}
	return ttsBody(fmt.Sprintf("audio/L16;codec=pcm;rate=%d", rate), raw)
}

// sse frames JSON payloads as an SSE stream, one event each.
func sse(events ...[]byte) []byte {
	var b bytes.Buffer
	for _, e := range events {
		var c bytes.Buffer
		if err := json.Compact(&c, e); err != nil {
			c.Reset()
			c.Write(e)
		}
		b.WriteString("data: ")
		b.Write(c.Bytes())
		b.WriteString("\r\n\r\n")
	}
	return b.Bytes()
}

type chunkLog struct {
	pcm   [][]int16
	rates []int
}

func (l *chunkLog) add(pcm []int16, rate int) error {
	l.pcm = append(l.pcm, pcm)
	l.rates = append(l.rates, rate)
	return nil
}

func TestSpeakStreamRequest(t *testing.T) {
	var got map[string]any
	var path, query, key string
	c := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		path, query, key = r.URL.Path, r.URL.RawQuery, r.Header.Get("x-goog-api-key")
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &got)
		w.Write(sse(l16Event(24000, 1)))
	})
	var l chunkLog
	if err := c.SpeakStream(context.Background(), "Es ist drei Uhr.", l.add); err != nil {
		t.Fatal(err)
	}
	if path != "/v1beta/models/test-tts:streamGenerateContent" || query != "alt=sse" {
		t.Errorf("path %q query %q", path, query)
	}
	if key != testKey || strings.Contains(query, testKey) {
		t.Errorf("key header %q", key)
	}
	// The text goes out bare: the TTS models read any instruction aloud.
	parts := got["contents"].([]any)[0].(map[string]any)["parts"].([]any)
	if len(parts) != 1 || parts[0].(map[string]any)["text"] != "Es ist drei Uhr." {
		t.Errorf("parts = %v", parts)
	}
	if _, ok := got["systemInstruction"]; ok {
		t.Error("tts request carries a system instruction")
	}
	gc := got["generationConfig"].(map[string]any)
	voice := gc["speechConfig"].(map[string]any)["voiceConfig"].(map[string]any)["prebuiltVoiceConfig"].(map[string]any)["voiceName"]
	if gc["responseModalities"].([]any)[0] != "AUDIO" || voice != "Kore" {
		t.Errorf("generationConfig = %v", gc)
	}
}

func TestSpeakStreamChunksInOrder(t *testing.T) {
	body := sse(
		l16Event(24000, 1, 2),
		[]byte(`{"candidates":[{"content":{"parts":[{"text":"ignored"}]}}]}`),
		l16Event(24000, 3),
		l16Event(24000, 4, 5, 6),
	)
	// A comment line and an event split over two data lines are part of SSE.
	body = append([]byte(": keep-alive\n\n"), body...)
	body = append(body, []byte("data: {\"candidates\":[{\"content\":\ndata: {\"parts\":[{\"inlineData\":{\"mimeType\":\"audio/L16;rate=24000\",\"data\":\""+
		base64.StdEncoding.EncodeToString([]byte{7, 0})+"\"}}]}}]}\n\n")...)
	c := newTest(t, serve(200, body))
	var l chunkLog
	if err := c.SpeakStream(context.Background(), "x", l.add); err != nil {
		t.Fatal(err)
	}
	want := [][]int16{{1, 2}, {3}, {4, 5, 6}, {7}}
	if !reflect.DeepEqual(l.pcm, want) {
		t.Errorf("chunks %v, want %v", l.pcm, want)
	}
	for _, r := range l.rates {
		if r != 24000 {
			t.Errorf("rate %d", r)
		}
	}
}

// slowWriter hands the body out in pieces that cut events (and lines) apart.
func slowWriter(body []byte, piece int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		fl := w.(http.Flusher)
		for len(body) > 0 {
			n := min(piece, len(body))
			w.Write(body[:n])
			fl.Flush()
			body = body[n:]
			time.Sleep(time.Millisecond)
		}
	}
}

func TestSpeakStreamEventSplitAcrossReads(t *testing.T) {
	body := sse(l16Event(24000, 10, 11), l16Event(24000, 12), l16Event(24000, 13, 14))
	c := newTest(t, slowWriter(body, 7))
	var l chunkLog
	if err := c.SpeakStream(context.Background(), "x", l.add); err != nil {
		t.Fatal(err)
	}
	if want := [][]int16{{10, 11}, {12}, {13, 14}}; !reflect.DeepEqual(l.pcm, want) {
		t.Errorf("chunks %v, want %v", l.pcm, want)
	}
}

// The first chunk reaches the caller while the server still holds the rest.
func TestSpeakStreamDeliversBeforeEnd(t *testing.T) {
	gate := make(chan struct{})
	c := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write(sse(l16Event(24000, 1)))
		w.(http.Flusher).Flush()
		<-gate
		w.Write(sse(l16Event(24000, 2)))
	})
	var l chunkLog
	err := c.SpeakStream(context.Background(), "x", func(pcm []int16, rate int) error {
		if len(l.pcm) == 0 {
			close(gate)
		}
		return l.add(pcm, rate)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(l.pcm) != 2 {
		t.Errorf("chunks %v", l.pcm)
	}
}

func TestSpeakStreamChunkErrorAborts(t *testing.T) {
	c := newTest(t, serve(200, sse(l16Event(24000, 1), l16Event(24000, 2), l16Event(24000, 3))))
	stop := errors.New("stop")
	n := 0
	err := c.SpeakStream(context.Background(), "x", func([]int16, int) error {
		n++
		return stop
	})
	if !errors.Is(err, stop) || n != 1 {
		t.Errorf("err %v after %d chunks", err, n)
	}
}

func TestSpeakStreamErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   []byte
		is     error
		not    []error
	}{
		{"429", 429, []byte(`{"error":{"code":429,"message":"quota ` + testKey + `"}}`), ErrQuota, []error{ErrUnavailable}},
		{"503", 503, []byte("overloaded"), ErrUnavailable, []error{ErrQuota}},
		{"no audio", 200, sse([]byte(`{"candidates":[{"content":{"parts":[{"text":"x"}]},"finishReason":"STOP"}]}`)), ErrEmpty, []error{ErrQuota, ErrUnavailable}},
		{"empty stream", 200, nil, ErrEmpty, []error{ErrQuota, ErrUnavailable}},
		{"error event 429", 200, sse([]byte(`{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"q"}}`)), ErrQuota, []error{ErrUnavailable}},
		{"error event 500", 200, sse([]byte(`{"error":{"code":500,"status":"INTERNAL","message":"q"}}`)), ErrUnavailable, []error{ErrQuota}},
		{"error event quota wording", 200, sse([]byte(`{"error":{"code":400,"status":"FAILED_PRECONDITION","message":"You exceeded your current quota."}}`)), ErrQuota, []error{ErrUnavailable}},
	}
	for _, tc := range cases {
		c := newTest(t, serve(tc.status, tc.body))
		err := c.SpeakStream(context.Background(), "x", func([]int16, int) error { return nil })
		if !errors.Is(err, tc.is) {
			t.Errorf("%s: err %v, want %v", tc.name, err, tc.is)
		}
		for _, n := range tc.not {
			if errors.Is(err, n) {
				t.Errorf("%s: err %v is also %v", tc.name, err, n)
			}
		}
		if err != nil && strings.Contains(err.Error(), testKey) {
			t.Errorf("%s: key leaked", tc.name)
		}
	}

	c := newTest(t, serve(200, nil))
	c.base = "http://127.0.0.1:1/v1beta/"
	if err := c.SpeakStream(context.Background(), "x", func([]int16, int) error { return nil }); !errors.Is(err, ErrUnavailable) {
		t.Errorf("refused: %v", err)
	}
}

// The connection breaks after the first chunk: unavailable, not empty.
func TestSpeakStreamBrokenMidway(t *testing.T) {
	c := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100000")
		w.Write(sse(l16Event(24000, 1)))
	})
	var l chunkLog
	err := c.SpeakStream(context.Background(), "x", l.add)
	if !errors.Is(err, ErrUnavailable) || len(l.pcm) != 1 {
		t.Errorf("err %v, chunks %v", err, l.pcm)
	}
}

func TestSpeakStreamCallerCancel(t *testing.T) {
	gate := make(chan struct{})
	t.Cleanup(func() { close(gate) })
	c := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write(sse(l16Event(24000, 1)))
		w.(http.Flusher).Flush()
		select {
		case <-gate:
		case <-r.Context().Done():
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	n := 0
	err := c.SpeakStream(ctx, "x", func([]int16, int) error {
		n++
		cancel() // a barge-in after the first chunk
		return nil
	})
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrUnavailable) || n != 1 {
		t.Errorf("err %v after %d chunks", err, n)
	}
}

// fallbackServer answers per model: primary gets status/body, the fallback audio.
type fallbackServer struct {
	mu     sync.Mutex
	models []string
}

func (s *fallbackServer) handler(status int, body []byte, partial bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		model := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1beta/models/"), ":streamGenerateContent")
		s.mu.Lock()
		s.models = append(s.models, model)
		s.mu.Unlock()
		if model == "test-tts" {
			if partial {
				w.Header().Set("Content-Length", "100000")
				w.Write(sse(l16Event(24000, 1)))
				return
			}
			w.WriteHeader(status)
			w.Write(body)
			return
		}
		w.Write(sse(l16Event(24000, 9)))
	}
}

func TestSpeakStreamFallback(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		body     string
		partial  bool
		fallback bool
	}{
		{"quota", 429, `{"error":{"code":429}}`, false, true},
		{"not found", 404, `{"error":{"code":404,"message":"models/x is not found for API version v1beta"}}`, false, true},
		{"unsupported", 400, `{"error":{"code":400,"message":"models/x is not supported for streamGenerateContent"}}`, false, true},
		{"other 400", 400, `{"error":{"code":400,"message":"Request contains an invalid argument."}}`, false, false},
		{"5xx", 503, `overloaded`, false, false},
		{"after a chunk", 0, ``, true, false},
	}
	for _, tc := range cases {
		s := &fallbackServer{}
		c := newTest(t, s.handler(tc.status, []byte(tc.body), tc.partial))
		c.SetTTSFallback("test-tts-2")
		var l chunkLog
		err := c.SpeakStream(context.Background(), "x", l.add)
		want := []string{"test-tts"}
		if tc.fallback {
			want = append(want, "test-tts-2")
			if err != nil || !reflect.DeepEqual(l.pcm, [][]int16{{9}}) {
				t.Errorf("%s: err %v chunks %v", tc.name, err, l.pcm)
			}
		} else if err == nil {
			t.Errorf("%s: no error", tc.name)
		}
		if !reflect.DeepEqual(s.models, want) {
			t.Errorf("%s: models %v, want %v", tc.name, s.models, want)
		}
	}

	// Without a fallback (or with the same model) the error stands.
	s := &fallbackServer{}
	c := newTest(t, s.handler(429, nil, false))
	c.SetTTSFallback("test-tts")
	if err := c.SpeakStream(context.Background(), "x", func([]int16, int) error { return nil }); !errors.Is(err, ErrQuota) || len(s.models) != 1 {
		t.Errorf("same-model fallback: err %v models %v", err, s.models)
	}
}

func TestSpeakCollectsStream(t *testing.T) {
	c := newTest(t, slowWriter(sse(l16Event(24000, 1, 2), l16Event(24000, 3)), 5))
	pcm, rate, err := c.Speak(context.Background(), "x")
	if err != nil || rate != 24000 || !reflect.DeepEqual(pcm, []int16{1, 2, 3}) {
		t.Errorf("pcm %v rate %d err %v", pcm, rate, err)
	}
	c = newTest(t, serve(200, sse(l16Event(24000, 1), l16Event(16000, 2))))
	if _, _, err := c.Speak(context.Background(), "x"); err == nil {
		t.Error("mixed rates: want error")
	}
}

// A quota error names the quota and when to retry, ahead of the long message.
func TestQuotaErrorNamesTheQuota(t *testing.T) {
	body := []byte(`{"error":{"code":429,"message":"You exceeded your current quota ` + strings.Repeat("x", 300) + `","status":"RESOURCE_EXHAUSTED","details":[
	{"@type":"type.googleapis.com/google.rpc.QuotaFailure","violations":[{"quotaMetric":"m","quotaId":"GenerateRequestsPerDayPerProjectPerModel-FreeTier","quotaValue":"10"}]},
	{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"61162s"}]}}`)
	c := newTest(t, serve(429, body))
	err := c.SpeakStream(context.Background(), "x", func([]int16, int) error { return nil })
	if !errors.Is(err, ErrQuota) {
		t.Fatalf("err %v", err)
	}
	for _, s := range []string{"GenerateRequestsPerDayPerProjectPerModel-FreeTier", "limit 10", "retry in 61162s"} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("%q lacks %q", err, s)
		}
	}
	// Generate's quota errors say it the same way.
	if _, err := c.Generate(context.Background(), Request{}); !strings.Contains(fmt.Sprint(err), "limit 10") {
		t.Errorf("generate: %v", err)
	}
}

// The primary delivers a chunk and then runs out of quota inside the stream:
// the fallback must not start a second answer after the first one began.
func TestSpeakStreamNoFallbackAfterDeliveredChunk(t *testing.T) {
	s := &fallbackServer{}
	c := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		model := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1beta/models/"), ":streamGenerateContent")
		s.mu.Lock()
		s.models = append(s.models, model)
		s.mu.Unlock()
		if model == "test-tts" {
			w.Write(sse(l16Event(24000, 1), []byte(`{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"q"}}`)))
			return
		}
		w.Write(sse(l16Event(24000, 9)))
	})
	c.SetTTSFallback("test-tts-2")
	var l chunkLog
	err := c.SpeakStream(context.Background(), "x", l.add)
	if !errors.Is(err, ErrQuota) {
		t.Errorf("err %v, want ErrQuota", err)
	}
	if !reflect.DeepEqual(s.models, []string{"test-tts"}) {
		t.Errorf("models %v: fallback called after a delivered chunk", s.models)
	}
	if !reflect.DeepEqual(l.pcm, [][]int16{{1}}) {
		t.Errorf("chunks %v", l.pcm)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The caller gives up while the primary answers 429: no fallback, and the
// error says the caller cancelled.
func TestSpeakStreamNoFallbackAfterCancel(t *testing.T) {
	c := New(testKey, "test-model", "test-tts", "Kore")
	c.base = "http://gemini.invalid/v1beta/"
	c.SetTTSFallback("test-tts-2")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var models []string
	c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		models = append(models, r.URL.Path)
		cancel() // the barge-in comes while the 429 is on its way
		return &http.Response{StatusCode: 429, Header: http.Header{},
			Body: io.NopCloser(strings.NewReader(`{"error":{"code":429}}`)), Request: r}, nil
	})
	err := c.SpeakStream(ctx, "x", func([]int16, int) error { return nil })
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrUnavailable) {
		t.Errorf("err %v, want context.Canceled", err)
	}
	if len(models) != 1 {
		t.Errorf("requests %v: fallback called after cancel", models)
	}
}

// One SSE data line far larger than any default scanner buffer.
func TestSpeakStreamLargeEvent(t *testing.T) {
	samples := make([]int16, 120000) // 240 KB raw, 320 KB base64
	for i := range samples {
		samples[i] = int16(i)
	}
	ev := l16Event(24000, samples...)
	if len(ev) < 200<<10 {
		t.Fatalf("event only %d bytes", len(ev))
	}
	c := newTest(t, slowWriter(sse(ev, l16Event(24000, 7)), 64<<10))
	var l chunkLog
	if err := c.SpeakStream(context.Background(), "x", l.add); err != nil {
		t.Fatal(err)
	}
	if len(l.pcm) != 2 || !reflect.DeepEqual(l.pcm[0], samples) || !reflect.DeepEqual(l.pcm[1], []int16{7}) {
		t.Errorf("got %d chunks", len(l.pcm))
	}
}

// An event that grows past maxSSEEvent is refused as unavailable, as one
// endless line or as many data lines.
func TestSpeakStreamEventCap(t *testing.T) {
	if maxSSEEvent != 8<<20 {
		t.Errorf("maxSSEEvent %d, want 8 MB", maxSSEEvent)
	}
	old := maxSSEEvent
	maxSSEEvent = 4096
	t.Cleanup(func() { maxSSEEvent = old })
	bodies := map[string][]byte{
		"one line":   []byte("data: " + strings.Repeat("A", 10000) + "\n\n"),
		"many lines": []byte(strings.Repeat("data: "+strings.Repeat("A", 100)+"\n", 100) + "\n"),
	}
	for name, b := range bodies {
		c := newTest(t, serve(200, b))
		err := c.SpeakStream(context.Background(), "x", func([]int16, int) error { return nil })
		if !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: err %v", name, err)
		}
	}
	// Events below the cap still work.
	c := newTest(t, serve(200, sse(l16Event(24000, 1))))
	if err := c.SpeakStream(context.Background(), "x", func([]int16, int) error { return nil }); err != nil {
		t.Errorf("small event: %v", err)
	}
}
