package api

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

const (
	maTestMaxBody  = 4 << 10
	maTestEvery    = 2 * time.Second // one test per session in this time
	msgMAURL       = "Bitte die Adresse des Music Assistant im eigenen Netz eingeben, zum Beispiel http://<adresse>:8095 (ohne Benutzer, Pfad und Anhang)."
	msgMAURLNone   = "Bitte die Adresse des Music Assistant eingeben."
	msgMATokenNew  = "Bei einer neuen Adresse den Token bitte neu eingeben."
	msgMATokenNone = "Bitte den Token eingeben."
	msgMATooOften  = "Zu viele Tests – bitte einen Moment warten."
)

// MATestResult is the answer of a connection test: Sentence is a fixed German sentence (never an
// address, a token or anything Music Assistant said); OK says Music Assistant answered with this token,
// PlayerFound that it knows the Show as a player.
type MATestResult struct {
	OK          bool   `json:"ok"`
	Sentence    string `json:"sentence"`
	Version     string `json:"version,omitempty"`
	PlayerFound bool   `json:"player_found"`
}

// MAConnected is the result of a test that reached Music Assistant (of the given version).
func MAConnected(version string, playerFound bool) MATestResult {
	s := i18n.F("Verbunden mit Music Assistant %s. Der %s ist dort als Lautsprecher bekannt.", version, board.Short)
	if !playerFound {
		s = i18n.F("Verbunden mit Music Assistant %s. Der %s ist dort noch nicht bekannt – läuft AirPlay auf dem %s und ist in Music Assistant der AirPlay-Anbieter an?", version, board.Short, board.Short)
	}
	return MATestResult{OK: true, Sentence: s, Version: version, PlayerFound: playerFound}
}

// MAUnreachable is the result of a test that got no answer.
func MAUnreachable() MATestResult {
	return MATestResult{Sentence: i18n.T("Music Assistant ist unter dieser Adresse nicht erreichbar.")}
}

// MARefused is the result of a test whose token Music Assistant refused.
func MARefused() MATestResult { return MATestResult{Sentence: i18n.T("Der Token wird abgelehnt.")} }

// maTestBudget is the time a connection test gets in all; it must stay clearly below the HTTP server's
// write timeout. A variable for the tests.
var maTestBudget = 6 * time.Second

// maTestLimit lets one test through per session every maTestEvery.
type maTestLimit struct {
	mu   sync.Mutex
	last map[string]time.Time
}

func (l *maTestLimit) allow(id string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last == nil {
		l.last = map[string]time.Time{}
	}
	for k, t := range l.last {
		if now.Sub(t) >= maTestEvery {
			delete(l.last, k)
		}
	}
	if t, ok := l.last[id]; ok && now.Sub(t) < maTestEvery {
		return false
	}
	l.last[id] = now
	return true
}

type maTestReq struct {
	URL    string `json:"url"`
	Token  string `json:"token"`
	Player string `json:"player"`
}

// maFieldError answers 400 with the field and a German text (never the entered value).
func maFieldError(w http.ResponseWriter, field, text string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"field": field, "error": i18n.T(text)})
}

// maTest tries the connection to Music Assistant with what the form has: an empty address, token or
// player stand for the saved ones, but the saved token goes only to the saved server.
func (s *server) maTest(w http.ResponseWriter, r *http.Request, id, _ string) {
	if s.o.MATest == nil {
		fail(w, http.StatusNotFound, "nicht gefunden")
		return
	}
	var q maTestReq
	if !decodeMax(w, r, &q, maTestMaxBody) {
		return
	}
	saved := s.o.Settings.Get().MusicAssistant
	addr := strings.TrimSpace(q.URL)
	if addr == "" {
		addr = saved.URL
	}
	if addr == "" {
		maFieldError(w, "music_assistant.url", msgMAURLNone)
		return
	}
	if err := config.ValidMAURL(addr); err != nil {
		maFieldError(w, "music_assistant.url", msgMAURL)
		return
	}
	token := strings.TrimSpace(q.Token)
	if token == "" {
		switch {
		case saved.Token == "":
			maFieldError(w, "music_assistant.token", msgMATokenNone)
			return
		case !config.SameServer(saved.URL, addr):
			maFieldError(w, "music_assistant.token", msgMATokenNew)
			return
		}
		token = saved.Token
	}
	player := strings.TrimSpace(q.Player)
	if player == "" {
		player = saved.Player
	}
	if !s.maLimit.allow(id, s.o.Now()) {
		w.Header().Set("Retry-After", "2")
		fail(w, http.StatusTooManyRequests, msgMATooOften)
		return
	}
	// The whole test, player lookup included, has to answer well before the server's write deadline
	// (10 s), or the browser gets a dropped connection instead of the sentence. A test that does not
	// give up with its context is not waited for: "nicht erreichbar" is the answer.
	ctx, cancel := context.WithTimeout(r.Context(), maTestBudget)
	defer cancel()
	done := make(chan MATestResult, 1)
	safego.Go("ma test", func() { done <- s.o.MATest(ctx, addr, token, player) })
	select {
	case res := <-done:
		writeJSON(w, http.StatusOK, res)
	case <-ctx.Done():
		if r.Context().Err() == nil {
			writeJSON(w, http.StatusOK, MAUnreachable())
		}
	}
}
