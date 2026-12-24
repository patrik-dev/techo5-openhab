package api

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/i18n"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/share"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/update"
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
	s.writeUpdate(w, s.o.Update.Check(r.Context(), s.o.Settings.Get().Web.UpdateCheck))
}

// updateInfo is the version and how an update of this device stands. Can says that Latest can be installed
// from the page.
type updateInfo struct {
	update.Info
	Can   bool         `json:"can"`
	State update.State `json:"state"`
}

func (s *server) writeUpdate(w http.ResponseWriter, i update.Info) {
	u := updateInfo{Info: i}
	if s.o.Updater != nil {
		u.Can = s.o.Updater.Supervised && update.Fits(i.Latest, i.Current)
		u.State = s.o.Updater.State()
		u.State.Error = i18n.T(u.State.Error)
	}
	writeJSON(w, http.StatusOK, u)
}

// updateLook asks GitHub now, also while that is switched off: someone asked for it.
func (s *server) updateLook(w http.ResponseWriter, r *http.Request, _, _ string) {
	if s.o.Update == nil {
		fail(w, http.StatusNotFound, "nicht gefunden")
		return
	}
	i, err := s.o.Update.Look(r.Context())
	if err != nil {
		slog.Warn("web: newest version not known", "err", err)
		fail(w, http.StatusBadGateway, "GitHub ist gerade nicht erreichbar. Bitte später noch einmal versuchen.")
		return
	}
	s.writeUpdate(w, i)
}

// updateStart installs the version the page showed; one published since then is not installed unseen.
func (s *server) updateStart(w http.ResponseWriter, r *http.Request, _, _ string) {
	if s.o.Updater == nil {
		fail(w, http.StatusNotFound, "nicht gefunden")
		return
	}
	var q struct {
		Version string `json:"version"`
	}
	if !decode(w, r, &q) {
		return
	}
	if q.Version == "" {
		fail(w, http.StatusBadRequest, "Ungültige Eingabe.")
		return
	}
	if err := s.o.Updater.Start(r.Context(), q.Version); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": i18n.T(err.Error())})
		return
	}
	s.writeUpdate(w, s.o.Update.Check(r.Context(), false))
}

// updateHouse tells how the other devices that share their settings with this one stand.
func (s *server) updateHouse(w http.ResponseWriter, r *http.Request, _, _ string) {
	if s.o.Updater == nil {
		fail(w, http.StatusNotFound, "nicht gefunden")
		return
	}
	latest := s.o.Update.Check(r.Context(), false).Latest
	h := s.o.Updater.House(r.Context())
	type peer struct {
		update.Peer
		Can bool `json:"can"`
	}
	peers := []peer{}
	for _, p := range h.Peers {
		p.State.Error = i18n.T(p.State.Error)
		peers = append(peers, peer{p, update.Fits(latest, p.Version)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"running": h.Running, "name": h.Name, "error": i18n.T(h.Error), "peers": peers})
}

func (s *server) updateAll(w http.ResponseWriter, r *http.Request, _, _ string) {
	if s.o.Updater == nil {
		fail(w, http.StatusNotFound, "nicht gefunden")
		return
	}
	if err := s.o.Updater.StartAll(r.Context()); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": i18n.T(err.Error())})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"running": true})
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
