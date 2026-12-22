// Package livetest is a scripted Gemini Live server for tests.
package livetest

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/realtime"
)

// Script plays one session's server side.
type Script func(c *Conn)

// Server runs Script for every session opened on it.
type Server struct {
	*httptest.Server
	URL string // ws:// address

	mu       sync.Mutex
	sessions int
	closed   int // sessions the client closed
}

// The servers here are ws://, which the realtime client refuses otherwise. Set once, before any test, and
// never back: a session a test gave up on may still be opening, and read it, when the test ends.
func init() { realtime.Insecure = true }

// New starts a server; it is closed when the test ends.
func New(t testing.TB, script Script) *Server {
	t.Helper()
	s := &Server{}
	up := websocket.Upgrader{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		s.mu.Lock()
		s.sessions++
		s.mu.Unlock()
		c := &Conn{ws: ws, t: t}
		defer ws.Close()
		script(c)
		// Wait for the client to go away, so a close by the client is seen.
		_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				var ce *websocket.CloseError
				if errors.As(err, &ce) || !isTimeout(err) {
					s.mu.Lock()
					s.closed++
					s.mu.Unlock()
				}
				return
			}
		}
	}))
	s.URL = "ws" + strings.TrimPrefix(s.Server.URL, "http")
	t.Cleanup(s.Server.Close)
	return s
}

func isTimeout(err error) bool {
	var ne interface{ Timeout() bool }
	return errors.As(err, &ne) && ne.Timeout()
}

// Sessions is the number of sessions opened so far.
func (s *Server) Sessions() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions
}

// Closed is the number of sessions the client has closed after the script ended.
func (s *Server) Closed() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// Conn is the server side of one session.
type Conn struct {
	ws *websocket.Conn
	t  testing.TB

	Setup   map[string]any // the client's setup message
	Samples int            // audio samples received before activityEnd
}

// send writes one JSON message; errors (a client gone) are ignored.
func (c *Conn) send(m any) { _ = c.ws.WriteJSON(m) }

// read reads one JSON message within d.
func (c *Conn) read(d time.Duration) (map[string]any, error) {
	_ = c.ws.SetReadDeadline(time.Now().Add(d))
	_, b, err := c.ws.ReadMessage()
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return m, nil
}

// Ready reads the setup and answers setupComplete.
func (c *Conn) Ready() bool {
	m, err := c.read(5 * time.Second)
	if err != nil {
		c.t.Logf("livetest: no setup: %v", err)
		return false
	}
	c.Setup, _ = m["setup"].(map[string]any)
	c.send(map[string]any{"setupComplete": map[string]any{}})
	return true
}

// ReadSetupOnly reads the setup without answering it.
func (c *Conn) ReadSetupOnly() {
	if m, err := c.read(5 * time.Second); err == nil {
		c.Setup, _ = m["setup"].(map[string]any)
	}
}

// AwaitQuestion reads audio until activityEnd and reports whether it came.
func (c *Conn) AwaitQuestion() bool {
	for {
		m, err := c.read(5 * time.Second)
		if err != nil {
			c.t.Logf("livetest: no activityEnd: %v", err)
			return false
		}
		ri, _ := m["realtimeInput"].(map[string]any)
		if a, ok := ri["audio"].(map[string]any); ok {
			b, _ := base64.StdEncoding.DecodeString(a["data"].(string))
			c.Samples += len(b) / 2
		}
		if _, ok := ri["activityEnd"]; ok {
			return true
		}
	}
}

// ToolCall sends one function call.
func (c *Conn) ToolCall(id, name string, args map[string]any) {
	c.send(map[string]any{"toolCall": map[string]any{"functionCalls": []any{
		map[string]any{"id": id, "name": name, "args": args},
	}}})
}

// TurnComplete sends turnComplete (after a toolCall it is a yield).
func (c *Conn) TurnComplete() {
	c.send(map[string]any{"serverContent": map[string]any{"turnComplete": true}})
}

// Hear sends a piece of the input transcription.
func (c *Conn) Hear(text string) {
	c.send(map[string]any{"serverContent": map[string]any{"inputTranscription": map[string]any{"text": text}}})
}

// Say sends a piece of the output transcription.
func (c *Conn) Say(text string) {
	c.send(map[string]any{"serverContent": map[string]any{"outputTranscription": map[string]any{"text": text}}})
}

// Audio sends n samples at 24 kHz, all set to mark.
func (c *Conn) Audio(n int, mark int16) {
	b := make([]byte, 2*n)
	for i := 0; i < n; i++ {
		binary.LittleEndian.PutUint16(b[2*i:], uint16(mark))
	}
	c.send(map[string]any{"serverContent": map[string]any{"modelTurn": map[string]any{"parts": []any{
		map[string]any{"inlineData": map[string]any{"mimeType": "audio/pcm;rate=24000", "data": base64.StdEncoding.EncodeToString(b)}},
	}}}})
}

// ToolResponse reads the next toolResponse within d and returns its function
// responses' results by call id.
func (c *Conn) ToolResponse(d time.Duration) (map[string]string, bool) {
	deadline := time.Now().Add(d)
	for {
		m, err := c.read(time.Until(deadline))
		if err != nil {
			return nil, false
		}
		tr, ok := m["toolResponse"].(map[string]any)
		if !ok {
			continue
		}
		out := map[string]string{}
		frs, _ := tr["functionResponses"].([]any)
		for _, f := range frs {
			fm, _ := f.(map[string]any)
			resp, _ := fm["response"].(map[string]any)
			id, _ := fm["id"].(string)
			out[id], _ = resp["result"].(string)
		}
		return out, true
	}
}

// CloseWith closes the session with a close code and reason.
func (c *Conn) CloseWith(code int, reason string) {
	_ = c.ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason), time.Now().Add(time.Second))
}

// Wait waits for d or until the client goes away.
func (c *Conn) Wait(d time.Duration) {
	_ = c.ws.SetReadDeadline(time.Now().Add(d))
	for {
		if _, _, err := c.ws.ReadMessage(); err != nil {
			return
		}
	}
}
