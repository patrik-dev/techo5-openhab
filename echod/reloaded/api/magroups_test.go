package api

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/mass"
)

type groupsFake struct {
	calls []string
	err   error
}

func (f *groupsFake) Groups(context.Context) ([]mass.Speaker, []mass.Group, error) {
	return []mass.Speaker{{ID: "a", Name: "Küche", Available: true, Fits: []string{"b"}}}, []mass.Group{{ID: "g", Name: "Haus", Members: []string{"a", "b"}}}, nil
}
func (f *groupsFake) CreateGroup(_ context.Context, name string, m []string) error {
	f.calls = append(f.calls, fmt.Sprint("create ", name, m))
	return f.err
}
func (f *groupsFake) ChangeGroup(_ context.Context, id, name string, m []string) error {
	f.calls = append(f.calls, fmt.Sprint("change ", id, " ", name, m))
	return f.err
}
func (f *groupsFake) RemoveGroup(_ context.Context, id string) error {
	f.calls = append(f.calls, "remove "+id)
	return f.err
}

func TestMAGroups(t *testing.T) {
	f := &groupsFake{}
	e := newWebEnvWith(t, maConfig(), func(o *Options) { o.MAGroups = f })
	l := e.login()
	if w := e.req("POST", "/web/ma/group", `{"action":"remove","id":"g"}`, "Origin", webOrigin); w.Code != 401 {
		t.Errorf("no session: %d", w.Code)
	}
	if w := e.req("POST", "/web/ma/group", `{"action":"remove","id":"g"}`, "Cookie", "reloaded_session="+l.cookie, "Origin", webOrigin); w.Code != 403 {
		t.Errorf("no CSRF: %d", w.Code)
	}
	if w := e.authed(l, "GET", "/web/ma/groups", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"members":["a","b"]`) || strings.Contains(w.Body.String(), secMA) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for _, b := range []string{`{"action":"create","name":" ","members":["a","b"]}`, `{"action":"create","name":"` + strings.Repeat("x", 41) + `","members":["a","b"]}`,
		`{"action":"create","name":"x","members":["a"]}`, `{"action":"change","id":"g","name":"x"}`, `{"action":"other","name":"x","members":["a","b"]}`} {
		if w := e.authed(l, "POST", "/web/ma/group", b); w.Code != 400 {
			t.Errorf("%s: %d", b, w.Code)
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("refused requests reached Music Assistant: %v", f.calls)
	}
	for _, b := range []string{`{"action":"create","name":" Unten ","members":["a","b"]}`, `{"action":"change","id":"g","name":"Haus","members":["b","a"]}`, `{"action":"remove","id":"g"}`} {
		if w := e.authed(l, "POST", "/web/ma/group", b); w.Code != 200 || !strings.Contains(w.Body.String(), `"speakers"`) {
			t.Errorf("%s: %d %s", b, w.Code, w.Body)
		}
	}
	if got := strings.Join(f.calls, "; "); got != "create Unten[a b]; change g Haus[b a]; remove g" {
		t.Fatal(got)
	}
	for err, code := range map[error]int{mass.ErrGroup: 409, mass.ErrAuth: 502, mass.ErrNetwork: 502, errors.New("secret detail"): 502} {
		f.err = err
		if w := e.authed(l, "POST", "/web/ma/group", `{"action":"remove","id":"g"}`); w.Code != code || strings.Contains(w.Body.String(), "secret detail") {
			t.Errorf("%v: %d %s", err, w.Code, w.Body)
		}
	}
	e = newWebEnvWith(t, webConfig(true), nil)
	if w := e.authed(e.login(), "GET", "/web/ma/groups", ""); w.Code != 404 {
		t.Errorf("not set up: %d", w.Code)
	}
}
