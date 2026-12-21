package gemini

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

const testKey = "SECRET-KEY-123"

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func newTest(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := New(testKey, "test-model", "test-tts", "Kore")
	c.base = srv.URL + "/v1beta/"
	c.http.Timeout = 2 * time.Second
	return c
}

func serve(status int, body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		w.Write(body)
	}
}

func TestGenerateSendsAudioAndTools(t *testing.T) {
	var got map[string]any
	var path, key, rawURL string
	c := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		path, key, rawURL = r.URL.Path, r.Header.Get("x-goog-api-key"), r.URL.String()
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &got)
		w.Write(fixture(t, "generate_text.json"))
	})
	_, err := c.Generate(context.Background(), Request{
		System: "Sei kurz.",
		Contents: []Content{{Role: "user", Parts: []Part{
			{Audio: []byte("RIFFwav")},
			{Result: &Result{ID: "1", Name: "heard", Response: map[string]any{"ok": true}}},
		}}},
		Tools: []Tool{{Name: "send_command", Description: "d", Parameters: map[string]any{"type": "OBJECT"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if path != "/v1beta/models/test-model:generateContent" {
		t.Errorf("path = %q", path)
	}
	if key != testKey || strings.Contains(rawURL, testKey) {
		t.Errorf("key header %q, url %q", key, rawURL)
	}
	parts := got["contents"].([]any)[0].(map[string]any)["parts"].([]any)
	inline := parts[0].(map[string]any)["inlineData"].(map[string]any)
	if inline["mimeType"] != "audio/wav" || inline["data"] != base64.StdEncoding.EncodeToString([]byte("RIFFwav")) {
		t.Errorf("inlineData = %v", inline)
	}
	fr := parts[1].(map[string]any)["functionResponse"].(map[string]any)
	if fr["name"] != "heard" || fr["response"].(map[string]any)["ok"] != true {
		t.Errorf("functionResponse = %v", fr)
	}
	decl := got["tools"].([]any)[0].(map[string]any)["functionDeclarations"].([]any)[0].(map[string]any)
	if decl["name"] != "send_command" {
		t.Errorf("declaration = %v", decl)
	}
	sys := got["systemInstruction"].(map[string]any)["parts"].([]any)[0].(map[string]any)["text"]
	if sys != "Sei kurz." {
		t.Errorf("systemInstruction = %v", sys)
	}
}

func TestGenerateParsesFunctionCalls(t *testing.T) {
	c := newTest(t, serve(200, fixture(t, "generate_calls.json")))
	rep, err := c.Generate(context.Background(), Request{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Calls) != 2 {
		t.Fatalf("calls = %d", len(rep.Calls))
	}
	if rep.Calls[1].Name != "send_command" || rep.Calls[1].Args["item"] != "Licht_Wohnzimmer" || rep.Calls[1].Args["command"] != "ON" {
		t.Errorf("call 1 = %+v", rep.Calls[1])
	}
	if rep.Calls[0].Name != "heard" {
		t.Errorf("call 0 = %+v", rep.Calls[0])
	}
}

func TestGenerateParsesText(t *testing.T) {
	c := newTest(t, serve(200, fixture(t, "generate_text.json")))
	rep, err := c.Generate(context.Background(), Request{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Text != "Das Licht im Wohnzimmer ist jetzt an." {
		t.Errorf("text = %q (thought part must be left out)", rep.Text)
	}
	if rep.Raw.Role != "model" || len(rep.Raw.Parts) != 2 {
		t.Errorf("raw = %+v", rep.Raw)
	}
}

// The model's content, including thoughtSignature, goes back unchanged.
func TestRawRoundTripKeepsSignature(t *testing.T) {
	var round int
	var second map[string]any
	c := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		round++
		if round == 2 {
			b, _ := io.ReadAll(r.Body)
			json.Unmarshal(b, &second)
			w.Write(fixture(t, "generate_text.json"))
			return
		}
		w.Write(fixture(t, "generate_calls.json"))
	})
	first, err := c.Generate(context.Background(), Request{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Generate(context.Background(), Request{Contents: []Content{
		{Role: "user", Parts: []Part{{Text: "hi"}}},
		first.Raw,
		{Role: "user", Parts: []Part{{Result: &Result{Name: "heard", Response: map[string]any{"ok": true}}}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	model := second["contents"].([]any)[1].(map[string]any)
	if model["role"] != "model" {
		t.Errorf("role = %v", model["role"])
	}
	p0 := model["parts"].([]any)[0].(map[string]any)
	if p0["thoughtSignature"] != "c2lnLTE=" || p0["functionCall"] == nil {
		t.Errorf("part 0 = %v", p0)
	}
}

func TestQuota(t *testing.T) {
	c := newTest(t, serve(429, []byte(`{"error":{"message":"quota `+testKey+`"}}`)))
	_, err := c.Generate(context.Background(), Request{})
	if !errors.Is(err, ErrQuota) || errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), testKey) {
		t.Errorf("key leaked: %v", err)
	}
}

// Google's quota wording counts as quota whatever the status; any other
// mention of "quota" in a refusal does not.
func TestQuotaWordingIsQuota(t *testing.T) {
	c := newTest(t, serve(400, []byte(`{"error":{"code":400,"message":"You exceeded your current quota, please check your plan and billing details."}}`)))
	if _, err := c.Generate(context.Background(), Request{}); !errors.Is(err, ErrQuota) {
		t.Errorf("400 with quota wording: err = %v", err)
	}
	c = newTest(t, serve(503, []byte(`{"error":{"message":"You exceeded your current quota."}}`)))
	if _, err := c.Generate(context.Background(), Request{}); !errors.Is(err, ErrQuota) {
		t.Errorf("503 with quota wording: err = %v", err)
	}
	c = newTest(t, serve(400, []byte(`{"error":{"message":"quota project not set"}}`)))
	if _, err := c.Generate(context.Background(), Request{}); errors.Is(err, ErrQuota) {
		t.Errorf("400 mentioning quota: err = %v, want no quota", err)
	}
}

func TestUnavailable(t *testing.T) {
	c := newTest(t, serve(503, []byte("overloaded")))
	if _, err := c.Generate(context.Background(), Request{}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("503: err = %v", err)
	}

	c = newTest(t, func(w http.ResponseWriter, r *http.Request) { time.Sleep(300 * time.Millisecond) })
	c.http.Timeout = 50 * time.Millisecond
	if _, err := c.Generate(context.Background(), Request{}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("timeout: err = %v", err)
	}

	c = newTest(t, serve(200, nil))
	c.base = "http://127.0.0.1:1/v1beta/"
	if _, err := c.Generate(context.Background(), Request{}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("refused: err = %v", err)
	}
}

func TestCallerCancelIsNotUnavailable(t *testing.T) {
	c := newTest(t, func(w http.ResponseWriter, r *http.Request) { time.Sleep(300 * time.Millisecond) })
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(30 * time.Millisecond); cancel() }()
	_, err := c.Generate(ctx, Request{})
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

func TestOtherStatusRedactsAndTruncates(t *testing.T) {
	c := newTest(t, serve(400, []byte(testKey+strings.Repeat("x", 1000))))
	_, err := c.Generate(context.Background(), Request{})
	if err == nil || errors.Is(err, ErrQuota) || errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), testKey) || len(err.Error()) > 400 {
		t.Errorf("not redacted/truncated: %d chars", len(err.Error()))
	}
}

func TestSpeakDecodesPCM(t *testing.T) {
	var got map[string]any
	var path string
	c := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &got)
		w.Write(sse(fixture(t, "tts_l16.json")))
	})
	pcm, rate, err := c.Speak(context.Background(), "Hallo")
	if err != nil {
		t.Fatal(err)
	}
	if rate != 24000 || !reflect.DeepEqual(pcm, []int16{1, -1, -32768}) {
		t.Errorf("rate %d pcm %v", rate, pcm)
	}
	if path != "/v1beta/models/test-tts:streamGenerateContent" {
		t.Errorf("path = %q", path)
	}
	gc := got["generationConfig"].(map[string]any)
	if gc["responseModalities"].([]any)[0] != "AUDIO" {
		t.Errorf("modalities = %v", gc["responseModalities"])
	}
	voice := gc["speechConfig"].(map[string]any)["voiceConfig"].(map[string]any)["prebuiltVoiceConfig"].(map[string]any)["voiceName"]
	if voice != "Kore" {
		t.Errorf("voice = %v", voice)
	}
}

func ttsBody(mimeType string, raw []byte) []byte {
	b, _ := json.Marshal(map[string]any{"candidates": []any{map[string]any{"content": map[string]any{
		"parts": []any{map[string]any{"inlineData": map[string]any{
			"mimeType": mimeType, "data": base64.StdEncoding.EncodeToString(raw)}}}}}}})
	return b
}

func TestSpeakLowerCaseL16(t *testing.T) {
	c := newTest(t, serve(200, sse(ttsBody("audio/l16; rate=16000; channels=1", []byte{2, 0, 3, 0}))))
	pcm, rate, err := c.Speak(context.Background(), "x")
	if err != nil || rate != 16000 || !reflect.DeepEqual(pcm, []int16{2, 3}) {
		t.Errorf("rate %d pcm %v err %v", rate, pcm, err)
	}
}

func wavFile(rate int, extraChunk bool, samples []int16) []byte {
	data := make([]byte, 2*len(samples))
	for i, s := range samples {
		binary.LittleEndian.PutUint16(data[2*i:], uint16(s))
	}
	var b bytes.Buffer
	le := func(v any) { binary.Write(&b, binary.LittleEndian, v) }
	b.WriteString("RIFF")
	le(uint32(36 + len(data)))
	b.WriteString("WAVEfmt ")
	le(uint32(16))
	le(uint16(1))
	le(uint16(1))
	le(uint32(rate))
	le(uint32(rate * 2))
	le(uint16(2))
	le(uint16(16))
	if extraChunk {
		b.WriteString("LIST")
		le(uint32(3))
		b.WriteString("abc\x00") // odd size, padded
	}
	b.WriteString("data")
	le(uint32(len(data)))
	b.Write(data)
	return b.Bytes()
}

func TestSpeakDecodesWAV(t *testing.T) {
	for _, extra := range []bool{false, true} {
		c := newTest(t, serve(200, sse(ttsBody("audio/wav", wavFile(22050, extra, []int16{5, -7, 300})))))
		pcm, rate, err := c.Speak(context.Background(), "x")
		if err != nil || rate != 22050 || !reflect.DeepEqual(pcm, []int16{5, -7, 300}) {
			t.Errorf("extra=%v: rate %d pcm %v err %v", extra, rate, pcm, err)
		}
	}
}

func TestSpeakRejectsUnknownOrBadAudio(t *testing.T) {
	cases := map[string][]byte{
		"audio/mpeg":                      {1, 2},
		"audio/L16;codec=pcm":             {1, 2}, // no rate
		"audio/wav":                       []byte("not a wav"),
		"audio/l16;rate=24000;channels=2": {1, 2},
	}
	for mt, raw := range cases {
		c := newTest(t, serve(200, sse(ttsBody(mt, raw))))
		if _, _, err := c.Speak(context.Background(), "x"); err == nil {
			t.Errorf("%s: want error", mt)
		}
	}
	c := newTest(t, serve(200, sse([]byte(`{"candidates":[{"content":{"parts":[{"text":"no audio"}]}}]}`))))
	if _, _, err := c.Speak(context.Background(), "x"); err == nil {
		t.Error("response without audio: want error")
	}
}

func TestEmptyCandidateIsError(t *testing.T) {
	bodies := map[string]string{
		"no candidates": `{"promptFeedback":{"blockReason":"SAFETY"}}`,
		"empty parts":   `{"candidates":[{"content":{"role":"model","parts":[]},"finishReason":"STOP"}]}`,
		"safety":        `{"candidates":[{"finishReason":"SAFETY"}]}`,
		"only thought":  `{"candidates":[{"content":{"parts":[{"text":"x","thought":true}]},"finishReason":"MAX_TOKENS"}]}`,
	}
	for name, b := range bodies {
		c := newTest(t, serve(200, []byte(b)))
		_, err := c.Generate(context.Background(), Request{})
		if !errors.Is(err, ErrEmpty) || errors.Is(err, ErrUnavailable) || errors.Is(err, ErrQuota) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	c := newTest(t, serve(200, []byte(`{"candidates":[{"content":{"parts":[{"text":"teils"}]},"finishReason":"MAX_TOKENS"}]}`)))
	rep, err := c.Generate(context.Background(), Request{})
	if err != nil || rep.Text != "teils" {
		t.Errorf("text with MAX_TOKENS: %q, %v", rep.Text, err)
	}
}

// Without a key no request is made: Generate and the speech say ErrNotConfigured at once.
func TestNoKeyMakesNoRequest(t *testing.T) {
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { asked++ }))
	defer srv.Close()
	c := New("", "m", "tts", "Kore")
	c.base = srv.URL + "/"
	if _, err := c.Generate(context.Background(), Request{}); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("Generate: %v", err)
	}
	if _, _, err := c.Speak(context.Background(), "Hallo"); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("Speak: %v", err)
	}
	if asked != 0 {
		t.Errorf("%d requests", asked)
	}
}
