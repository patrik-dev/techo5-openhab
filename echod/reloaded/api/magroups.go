package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/mass"
)

const (
	maGroupMaxBody    = 8 << 10
	maGroupMaxName    = 40
	maGroupMaxMembers = 32
	// maGroupBudget is under the server's write deadline (10 s).
	maGroupBudget = 8 * time.Second
)

// MAGroups is Music Assistant's speakers and permanent groups (*mass.Client).
type MAGroups interface {
	Groups(ctx context.Context) ([]mass.Speaker, []mass.Group, error)
	CreateGroup(ctx context.Context, name string, members []string) error
	ChangeGroup(ctx context.Context, id, name string, members []string) error
	RemoveGroup(ctx context.Context, id string) error
}

type maGroupsAnswer struct {
	Speakers []mass.Speaker `json:"speakers"`
	Groups   []mass.Group   `json:"groups"`
}

// maGroupReq is one change: "create" (name, members), "change" (id, name, members) or "remove" (id).
type maGroupReq struct {
	Action  string   `json:"action"`
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Members []string `json:"members"`
}

// maGroups answers GET /web/ma/groups with the saved server's speakers and groups.
func (s *server) maGroups(w http.ResponseWriter, r *http.Request, _, _ string) {
	if s.o.MAGroups == nil {
		fail(w, http.StatusNotFound, "Music Assistant ist noch nicht eingerichtet.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), maGroupBudget)
	defer cancel()
	s.answerGroups(ctx, w)
}

func (s *server) answerGroups(ctx context.Context, w http.ResponseWriter) {
	sp, gr, err := s.o.MAGroups.Groups(ctx)
	if err != nil {
		failMA(w, err)
		return
	}
	writeJSON(w, http.StatusOK, maGroupsAnswer{Speakers: sp, Groups: gr})
}

// maGroup does one change (POST /web/ma/group) and answers the new state.
func (s *server) maGroup(w http.ResponseWriter, r *http.Request, _, _ string) {
	if s.o.MAGroups == nil {
		fail(w, http.StatusNotFound, "Music Assistant ist noch nicht eingerichtet.")
		return
	}
	var q maGroupReq
	if !decodeMax(w, r, &q, maGroupMaxBody) {
		return
	}
	q.Name = strings.TrimSpace(q.Name)
	if q.Action != "remove" {
		if q.Name == "" || utf8.RuneCountInString(q.Name) > maGroupMaxName || strings.IndexFunc(q.Name, unicode.IsControl) >= 0 {
			fail(w, http.StatusBadRequest, "Bitte einen Namen mit höchstens 40 Zeichen eingeben.")
			return
		}
		if len(q.Members) < 2 || len(q.Members) > maGroupMaxMembers {
			fail(w, http.StatusBadRequest, "Bitte mindestens zwei Lautsprecher auswählen.")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), maGroupBudget)
	defer cancel()
	var err error
	switch q.Action {
	case "create":
		err = s.o.MAGroups.CreateGroup(ctx, q.Name, q.Members)
	case "change":
		err = s.o.MAGroups.ChangeGroup(ctx, q.ID, q.Name, q.Members)
	case "remove":
		err = s.o.MAGroups.RemoveGroup(ctx, q.ID)
	default:
		fail(w, http.StatusBadRequest, "unbekannte Aktion")
		return
	}
	if err != nil {
		failMA(w, err)
		return
	}
	s.answerGroups(ctx, w)
}

// failMA answers with a fixed sentence; nothing of the error reaches the page.
func failMA(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, mass.ErrGroup):
		fail(w, http.StatusConflict, "Die Gruppe gibt es nicht mehr, oder die Lautsprecher passen nicht zusammen. Bitte neu laden.")
	case errors.Is(err, mass.ErrAuth):
		fail(w, http.StatusBadGateway, "Music Assistant lehnt das ab. Der Token braucht die Rechte eines Administrators.")
	case errors.Is(err, mass.ErrNetwork):
		fail(w, http.StatusBadGateway, "Music Assistant ist nicht erreichbar.")
	default:
		fail(w, http.StatusBadGateway, "Music Assistant hat einen Fehler gemeldet.")
	}
}
