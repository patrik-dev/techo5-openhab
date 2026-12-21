package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

// RadioHit is one station the settings page found in Radio-Browser: its name, stream address, logo
// address (an internet address or ""), country, genres, format and bitrate (kbit/s, 0 unknown).
type RadioHit struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	Logo    string `json:"logo"`
	Country string `json:"country"`
	Tags    string `json:"tags"`
	Codec   string `json:"codec"`
	Bitrate int    `json:"bitrate"`
}

const (
	// radioMaxHits is how many hits GET /web/radio/search answers at most.
	radioMaxHits = 8
	// radioQueryMin and radioQueryMax are the shortest and longest search term, in characters after
	// trimming.
	radioQueryMin = 2
	radioQueryMax = 60
	// radioSearches is how many searches may run at once (all sessions together).
	radioSearches = 2
	// radioLogoMaxURL is the longest logo address asked for, as long as a favorite's may be.
	radioLogoMaxURL = 2048

	msgRadioShort = "Bitte mindestens 2 Zeichen eingeben."
	msgRadioLong  = "Suchbegriff zu lang."
	msgRadioBusy  = "Bitte kurz warten."
	msgRadioDown  = "Radio-Browser antwortet gerade nicht – bitte später noch einmal."
)

// radioSearchTimeout is how long a search may take before it is given up (a variable for the tests).
var radioSearchTimeout = 8 * time.Second

// radioSearch answers GET /web/radio/search?q=: at most 8 Radio-Browser hits for q, as {"hits":[…]}.
// At most two run at once; a third is asked to wait (429) rather than queued. None of these answers
// counts as a failed attempt: the page searches as the owner types.
func (s *server) radioSearch(w http.ResponseWriter, r *http.Request, _, _ string) {
	if s.o.RadioSearch == nil {
		fail(w, http.StatusNotFound, "nicht gefunden")
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	switch n := utf8.RuneCountInString(q); {
	case n < radioQueryMin:
		fail(w, http.StatusBadRequest, msgRadioShort)
		return
	case n > radioQueryMax:
		fail(w, http.StatusBadRequest, msgRadioLong)
		return
	}
	select {
	case s.radioSlots <- struct{}{}:
		defer func() { <-s.radioSlots }()
	default:
		w.Header().Set("Retry-After", "1")
		fail(w, http.StatusTooManyRequests, msgRadioBusy)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), radioSearchTimeout)
	defer cancel()
	hits, err := s.o.RadioSearch(ctx, q)
	if err == nil {
		err = ctx.Err() // a search that answered only after it was given up
	}
	if err != nil {
		slog.Warn("web: radio search failed", "err", err)
		fail(w, http.StatusServiceUnavailable, msgRadioDown)
		return
	}
	if len(hits) > radioMaxHits {
		hits = hits[:radioMaxHits]
	}
	if hits == nil {
		hits = []RadioHit{}
	}
	writeJSON(w, http.StatusOK, map[string][]RadioHit{"hits": hits})
}

// radioLogo answers GET /web/radio/logo?u=: the station logo of the internet address u as PNG, fetched
// and checked by the Show (never by the browser), 404 if there is none. The browser may keep it a day.
func (s *server) radioLogo(w http.ResponseWriter, r *http.Request, _, _ string) {
	u := r.URL.Query().Get("u")
	if s.o.RadioLogo == nil || !logoAddress(u) {
		fail(w, http.StatusNotFound, "nicht gefunden")
		return
	}
	b, ok := s.o.RadioLogo(r.Context(), u)
	if !ok || len(b) == 0 {
		fail(w, http.StatusNotFound, "nicht gefunden")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "image/png")
	h.Set("Cache-Control", "private, max-age=86400") // over serveWeb's no-store
	_, _ = w.Write(b)
}

// logoAddress reports whether u is an http or https address with a host, at most 2048 bytes.
func logoAddress(u string) bool {
	if u == "" || len(u) > radioLogoMaxURL {
		return false
	}
	p, err := url.Parse(u)
	if err != nil || p.Host == "" {
		return false
	}
	return p.Scheme == "http" || p.Scheme == "https"
}
