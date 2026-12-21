package live

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/gemini"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/live/livetest"
)

func wav16k(pcm []int16) []byte {
	b := make([]byte, 44+2*len(pcm))
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(36+2*len(pcm)))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], 16000)
	binary.LittleEndian.PutUint32(b[28:], 32000)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(2*len(pcm)))
	for i, v := range pcm {
		binary.LittleEndian.PutUint16(b[44+2*i:], uint16(v))
	}
	return b
}

func TestPCMReadsWAV(t *testing.T) {
	got, err := PCM(wav16k([]int16{1, -2, 3}))
	if err != nil || len(got) != 3 || got[1] != -2 {
		t.Fatalf("got %v, %v", got, err)
	}
	bad := wav16k([]int16{1})
	binary.LittleEndian.PutUint32(bad[24:], 24000)
	if _, err := PCM(bad); err == nil {
		t.Error("24 kHz accepted")
	}
	if _, err := PCM([]byte("nope")); err == nil {
		t.Error("garbage accepted")
	}
}

func TestClassify(t *testing.T) {
	quota := []error{
		errors.New("websocket: close 1011 (internal server error): RESOURCE_EXHAUSTED"),
		errors.New("realtime: gemini answered 429 Too Many Requests"),
		&websocket.CloseError{Code: 429, Text: "slow down"},
		fmt.Errorf("realtime: %w", &websocket.CloseError{Code: 429}),
		errors.New("websocket: close 1008 (policy violation): You exceeded your current quota, please check your plan"),
	}
	for _, err := range quota {
		if got := classify(err); !errors.Is(got, gemini.ErrQuota) {
			t.Errorf("%q: %v", err, got)
		}
	}
	other := []error{
		errors.New("dial tcp: no route"),
		errors.New("read 1429 bytes: unexpected EOF"),
		errors.New("websocket: close 1011: request 429 of the day failed"),
		errors.New("quota service unreachable"),
	}
	for _, err := range other {
		if got := classify(err); !errors.Is(got, gemini.ErrUnavailable) || errors.Is(got, gemini.ErrQuota) {
			t.Errorf("%q: %v", err, got)
		}
	}
}

func TestSessionRoundTrip(t *testing.T) {
	var samples int
	var result map[string]string
	srv := livetest.New(t, func(c *livetest.Conn) {
		if !c.Ready() || !c.AwaitQuestion() {
			return
		}
		samples = c.Samples
		c.Hear("Wie spät")
		c.Hear(" ist es?")
		c.ToolCall("c1", "timer_list", nil)
		c.TurnComplete()
		result, _ = c.ToolResponse(2 * time.Second)
		c.Say("Es ist")
		c.Audio(480, 5)
		c.Say(" drei.")
		c.TurnComplete()
	})
	cl := New("k", "gemini-3.8-live", "Kore")
	cl.SetEndpoint(srv.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s, err := cl.Open(ctx, "sys", []gemini.Tool{{Name: "timer_list", Description: "d"}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Ask(make([]int16, 4000)); err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for e := range s.Events() {
		kinds = append(kinds, e.Kind)
		if e.Kind == Call {
			if e.Call.Name != "timer_list" || e.Call.ID != "c1" || e.Call.Args == nil {
				t.Errorf("call %+v", e.Call)
			}
			if err := s.Result(e.Call.ID, e.Call.Name, map[string]any{"ok": true}); err != nil {
				t.Fatal(err)
			}
		}
		if e.Kind == Audio && (len(e.PCM) != 480 || e.Rate != 24000 || e.PCM[0] != 5) {
			t.Errorf("audio %d samples at %d", len(e.PCM), e.Rate)
		}
		if e.Kind == Heard && e.Text != "Wie spät ist es?" {
			t.Errorf("heard %q", e.Text)
		}
		if e.Kind == Done {
			break
		}
	}
	want := []string{Call, Yield, Saying, Audio, Saying, Heard, Done}
	if len(kinds) != len(want) {
		t.Fatalf("events %v, want %v", kinds, want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("events %v, want %v", kinds, want)
		}
	}
	if samples != 4000 {
		t.Errorf("server got %d samples", samples)
	}
	if result["c1"] != `{"ok":true}` {
		t.Errorf("tool response %v", result)
	}
}

func TestQuotaCloseIsQuota(t *testing.T) {
	srv := livetest.New(t, func(c *livetest.Conn) {
		if !c.Ready() || !c.AwaitQuestion() {
			return
		}
		c.CloseWith(1011, "RESOURCE_EXHAUSTED: quota exceeded")
	})
	cl := New("k", "m", "v")
	cl.SetEndpoint(srv.URL)
	s, err := cl.Open(context.Background(), "sys", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_ = s.Ask(make([]int16, 10))
	for e := range s.Events() {
		if e.Kind == Failed {
			if !errors.Is(e.Err, gemini.ErrQuota) {
				t.Errorf("err %v", e.Err)
			}
			return
		}
	}
	t.Error("no failure")
}

func TestSetupRefusedIsUnavailable(t *testing.T) {
	srv := livetest.New(t, func(c *livetest.Conn) {
		c.ReadSetupOnly()
		c.CloseWith(1008, "model not found")
	})
	cl := New("k", "m", "v")
	cl.SetEndpoint(srv.URL)
	_, err := cl.Open(context.Background(), "sys", nil)
	if !errors.Is(err, gemini.ErrUnavailable) {
		t.Fatalf("err %v", err)
	}
}
