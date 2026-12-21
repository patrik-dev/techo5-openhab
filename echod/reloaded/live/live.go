// Package live opens Gemini Live sessions for voice turns. It wraps TECHO5's
// realtime client (internal/lib/realtime) unchanged: the question goes up as
// 16 kHz PCM, the answer comes back as 24 kHz speech with its transcription,
// and the model's function calls are handed to the caller, which decides
// alone what is executed.
package live

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/gorilla/websocket"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/realtime"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/gemini"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// Kinds of event.
const (
	Heard     = "heard"     // input transcription, whole (Text)
	Saying    = "saying"    // a piece of the output transcription (Text)
	Audio     = "audio"     // a piece of the answer's speech (PCM, Rate)
	Call      = "call"      // a function call (Call)
	Yield     = "yield"     // the model's calls are all made; it waits for their results
	Done      = "done"      // the answer is complete
	Interrupt = "interrupt" // the provider ended its answer early
	Failed    = "failed"    // the session failed (Err wraps gemini.ErrQuota or gemini.ErrUnavailable)
)

// Event is something the session says.
type Event struct {
	Kind string
	Text string
	PCM  []int16
	Rate int
	Call gemini.Call
	Err  error
}

// chunkSamples is the size of one audio message going up: 100 ms at 16 kHz.
const chunkSamples = 1600

// Client opens sessions with one key, model and voice.
type Client struct {
	key, model, voice string
	endpoint          string
}

// New returns a client. The key is sent only in the x-goog-api-key header.
func New(key, model, voice string) *Client {
	return &Client{key: key, model: model, voice: voice}
}

// SetEndpoint replaces Google's address (tests: a ws:// server, which also
// needs realtime.Insecure; the key is never sent to such an address).
func (c *Client) SetEndpoint(url string) { c.endpoint = url }

// Open connects, sends the setup (system instruction, tools, voice, input and
// output transcription) and waits until the session is set up.
func (c *Client) Open(ctx context.Context, system string, tools []gemini.Tool) (*Session, error) {
	fns := make([]realtime.Function, 0, len(tools))
	for _, t := range tools {
		fns = append(fns, realtime.Function{Name: t.Name, Description: t.Description, Parameters: t.Parameters})
	}
	s, err := realtime.Dial(ctx, realtime.Config{
		Provider:     realtime.Gemini,
		Key:          c.key,
		Endpoint:     c.endpoint,
		Model:        c.model,
		Voice:        c.voice,
		Instructions: system,
		Functions:    fns,
	})
	if err != nil {
		return nil, classify(err)
	}
	ls := &Session{s: s, events: make(chan Event, 16), stop: make(chan struct{})}
	safego.Go("live pump", ls.pump)
	return ls, nil
}

// Session is one open Live session.
type Session struct {
	s      *realtime.Session
	events chan Event
	stop   chan struct{}
	once   sync.Once
}

// Events is what the session says, until it ends or is closed.
func (s *Session) Events() <-chan Event { return s.events }

// Ask sends the question (16 kHz mono PCM) and says that it is complete.
func (s *Session) Ask(pcm []int16) error {
	for off := 0; off < len(pcm); off += chunkSamples {
		if err := s.s.Audio(pcm[off:min(off+chunkSamples, len(pcm))]); err != nil {
			return classify(err)
		}
	}
	if err := s.s.EndOfSpeech(); err != nil {
		return classify(err)
	}
	return nil
}

// Result answers the function call id with result, as JSON.
func (s *Session) Result(id, name string, result map[string]any) error {
	b, err := json.Marshal(result)
	if err != nil {
		return err
	}
	if err := s.s.ToolResult(id, name, string(b)); err != nil {
		return classify(err)
	}
	return nil
}

// Close ends the session at once; it may be called more than once.
func (s *Session) Close() {
	s.once.Do(func() {
		close(s.stop)
		_ = s.s.Close()
	})
}

// pump turns the realtime events into this package's events.
func (s *Session) pump() {
	defer close(s.events)
	for e := range s.s.Events() {
		out := Event{Text: e.Text, PCM: e.PCM, Rate: e.Rate}
		switch e.Kind {
		case realtime.Heard:
			out.Kind = Heard
		case realtime.Saying:
			out.Kind = Saying
		case realtime.Audio:
			out.Kind = Audio
		case realtime.Call:
			out.Kind = Call
			var args map[string]any
			if err := json.Unmarshal([]byte(e.Args), &args); err != nil || args == nil {
				args = map[string]any{}
			}
			out.Call = gemini.Call{ID: e.CallID, Name: e.Name, Args: args}
		case realtime.Calls:
			out.Kind = Yield
		case realtime.Done:
			out.Kind = Done
		case realtime.Interrupt:
			out.Kind = Interrupt
		case realtime.Failed:
			out.Kind, out.Err = Failed, classify(e.Err)
		default:
			continue
		}
		select {
		case s.events <- out:
		case <-s.stop:
			return
		}
	}
}

// answered429 is the realtime client's message for a refused handshake.
var answered429 = regexp.MustCompile(`\banswered 429\b`)

// classify wraps err as gemini.ErrQuota or gemini.ErrUnavailable. Quota is
// only a RESOURCE_EXHAUSTED status, a handshake answered with HTTP 429, a
// close with code 429 or Google's "exceeded your current quota"; any other
// mention of "quota" or "429" is not.
func classify(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, gemini.ErrQuota) || errors.Is(err, gemini.ErrUnavailable) {
		return err
	}
	var ce *websocket.CloseError
	if strings.Contains(err.Error(), "RESOURCE_EXHAUSTED") || answered429.MatchString(err.Error()) || gemini.QuotaMessage(err.Error()) ||
		(errors.As(err, &ce) && ce.Code == 429) {
		return fmt.Errorf("%w: %v", gemini.ErrQuota, err)
	}
	return fmt.Errorf("%w: %v", gemini.ErrUnavailable, err)
}

// PCM returns the samples of a 16 kHz mono 16-bit WAV.
func PCM(wav []byte) ([]int16, error) {
	if len(wav) < 12 || string(wav[:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		return nil, errors.New("live: not a WAV")
	}
	var fmtOK bool
	for off := 12; off+8 <= len(wav); {
		id := string(wav[off : off+4])
		n := int(binary.LittleEndian.Uint32(wav[off+4:]))
		body := off + 8
		if n < 0 || body+n > len(wav) {
			n = len(wav) - body
		}
		switch id {
		case "fmt ":
			if n < 16 {
				return nil, errors.New("live: short fmt chunk")
			}
			f := wav[body:]
			format := binary.LittleEndian.Uint16(f)
			ch := binary.LittleEndian.Uint16(f[2:])
			rate := binary.LittleEndian.Uint32(f[4:])
			bits := binary.LittleEndian.Uint16(f[14:])
			if format != 1 || ch != 1 || rate != 16000 || bits != 16 {
				return nil, fmt.Errorf("live: want 16 kHz mono 16-bit PCM, got format %d, %d ch, %d Hz, %d bit", format, ch, rate, bits)
			}
			fmtOK = true
		case "data":
			if !fmtOK {
				return nil, errors.New("live: data before fmt")
			}
			pcm := make([]int16, n/2)
			for i := range pcm {
				pcm[i] = int16(binary.LittleEndian.Uint16(wav[body+2*i:]))
			}
			return pcm, nil
		}
		off = body + n + n%2
	}
	return nil, errors.New("live: no data chunk")
}
