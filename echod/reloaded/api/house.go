package api

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/share"
)

// The page's cards for the device itself: shared settings, update, report, translation.

func (s *server) shareState(w http.ResponseWriter, _ *http.Request, _, _ string) {
	if s.o.Share == nil {
		fail(w, http.StatusNotFound, "nicht gefunden")
		return
	}
	writeJSON(w, http.StatusOK, s.o.Share.State())
}

func (s *server) shareCode(w http.ResponseWriter, _ *http.Request, _, _ string) {
	if s.o.Share == nil {
		fail(w, http.StatusNotFound, "nicht gefunden")
		return
	}
	code, until, err := s.o.Share.NewCode()
	if err != nil {
		slog.Warn("web: no code for sharing", "err", err)
		fail(w, http.StatusInternalServerError, "Speichern fehlgeschlagen")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"code": code, "minutes": int(time.Until(until).Round(time.Minute).Minutes())})
}

func (s *server) shareJoin(w http.ResponseWriter, r *http.Request, _, _ string) {
	if s.o.Share == nil {
		fail(w, http.StatusNotFound, "nicht gefunden")
		return
	}
	var q struct {
		Code string `json:"code"`
	}
	if !decode(w, r, &q) {
		return
	}
	switch err := s.o.Share.Join(r.Context(), q.Code); {
	case err == nil:
		writeJSON(w, http.StatusOK, s.o.Share.State())
	case errors.Is(err, share.ErrForm):
		fail(w, http.StatusBadRequest, "Das ist kein vollständiger Code: Er hat 20 Zeichen.")
	case errors.Is(err, share.ErrNobody):
		fail(w, http.StatusBadGateway, "Es wurde kein anderes Gerät gefunden. Bitte prüfen, ob beide eingeschaltet sind und sich unter „Mehrere Geräte“ sehen.")
	case errors.Is(err, share.ErrCode):
		fail(w, http.StatusUnauthorized, "Kein Gerät kennt diesen Code. Er gilt 10 Minuten und nur einmal – bitte dort einen neuen erzeugen.")
	default:
		slog.Warn("web: not joined", "err", err)
		fail(w, http.StatusInternalServerError, "Speichern fehlgeschlagen")
	}
}

func (s *server) shareLeave(w http.ResponseWriter, _ *http.Request, _, _ string) {
	if s.o.Share == nil {
		fail(w, http.StatusNotFound, "nicht gefunden")
		return
	}
	if err := s.o.Share.Leave(); err != nil {
		slog.Warn("web: sharing not ended", "err", err)
		fail(w, http.StatusInternalServerError, "Speichern fehlgeschlagen")
		return
	}
	writeJSON(w, http.StatusOK, s.o.Share.State())
}

// update answers the version running and the newest one. GitHub is only asked while that is switched on.
func (s *server) update(w http.ResponseWriter, r *http.Request, _, _ string) {
	if s.o.Update == nil {
		fail(w, http.StatusNotFound, "nicht gefunden")
		return
	}
	writeJSON(w, http.StatusOK, s.o.Update.Check(r.Context(), s.o.Settings.Get().Web.UpdateCheck))
}

func (s *server) diagnose(w http.ResponseWriter, _ *http.Request, _, _ string) {
	if s.o.Diagnose == nil {
		fail(w, http.StatusNotFound, "nicht gefunden")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"text": s.o.Diagnose()})
}

func (s *server) translation(w http.ResponseWriter, _ *http.Request, _, _ string) {
	var j i18n.Job
	if s.o.Translation != nil {
		j = s.o.Translation()
	}
	j.Error = i18n.T(j.Error)
	writeJSON(w, http.StatusOK, j)
}
