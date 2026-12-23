package mass

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

const groupPlayers = `[
 {"player_id":"show","name":"Echo Show","provider":"airplay","type":"player","available":true,"can_group_with":["dot","dot5"]},
 {"player_id":"old","name":"Echo Show","provider":"airplay","type":"player","available":false,"can_group_with":[]},
 {"player_id":"dot","name":"Echo Dot","provider":"airplay","type":"player","available":true,"can_group_with":["show","dot5"]},
 {"player_id":"dot5","name":"Dot 5","provider":"airplay","type":"player","available":true,"can_group_with":["show","dot"]},
 {"player_id":"off","name":"Bad","provider":"airplay","type":"player","available":false,"can_group_with":[]},
 {"player_id":"cast","name":"Cast","provider":"chromecast","type":"player","available":true,"can_group_with":["cast2"]},
 {"player_id":"tv","name":"TV","provider":"dlna","type":"player","available":true,"can_group_with":[]},
 {"player_id":"g1","name":"Überall","provider":"sync_group","type":"group","available":true,"playback_state":"playing","static_group_members":["show","off"],"can_group_with":["dot"]},
 {"player_id":"g2","name":"Fremd","provider":"universal_group","type":"group","available":true,"static_group_members":["tv"]}]`

func groupServer(t *testing.T) (*Client, *[]got) {
	t.Helper()
	var changes []got
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var g got
		if err := json.NewDecoder(r.Body).Decode(&g); err != nil {
			t.Error(err)
		}
		if g.Command == "players/all" {
			_, _ = w.Write([]byte(groupPlayers))
			return
		}
		changes = append(changes, g)
		_, _ = w.Write([]byte("null"))
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL, tok, srv.Client()), &changes
}

func TestGroupsList(t *testing.T) {
	c, _ := groupServer(t)
	sp, gr, err := c.Groups(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range sp {
		ids = append(ids, s.ID)
	}
	if !reflect.DeepEqual(ids, []string{"off", "cast", "dot5", "dot", "show"}) {
		t.Fatalf("speakers %v", ids)
	}
	if len(gr) != 1 || gr[0].ID != "g1" || !gr[0].Playing || !reflect.DeepEqual(gr[0].Members, []string{"show", "off"}) {
		t.Fatalf("groups %+v", gr)
	}
}

func TestGroupChanges(t *testing.T) {
	c, changes := groupServer(t)
	ctx := context.Background()
	for name, err := range map[string]error{
		"one speaker":     c.CreateGroup(ctx, "x", []string{"show"}),
		"twice":           c.CreateGroup(ctx, "x", []string{"show", "show"}),
		"unknown":         c.CreateGroup(ctx, "x", []string{"show", "nope"}),
		"does not fit":    c.CreateGroup(ctx, "x", []string{"show", "cast"}),
		"unknown group":   c.ChangeGroup(ctx, "nope", "x", []string{"show", "dot"}),
		"remove speaker":  c.RemoveGroup(ctx, "show"),
		"remove foreign":  c.RemoveGroup(ctx, "g2"),
		"change to one":   c.ChangeGroup(ctx, "g1", "x", []string{"show"}),
		"change to a tv":  c.ChangeGroup(ctx, "g1", "x", []string{"show", "tv"}),
		"change a player": c.ChangeGroup(ctx, "show", "x", []string{"show", "dot"}),
	} {
		if !errors.Is(err, ErrGroup) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(*changes) != 0 {
		t.Fatalf("refused changes were sent: %+v", *changes)
	}
	if err := errors.Join(c.CreateGroup(ctx, "Unten", []string{"show", "dot"}), c.ChangeGroup(ctx, "g1", "Überall", []string{"show", "off", "dot5"}),
		c.ChangeGroup(ctx, "g1", "Haus", []string{"show", "dot"}), c.RemoveGroup(ctx, "g1")); err != nil {
		t.Fatal(err)
	}
	want := []got{
		{"players/create_group_player", map[string]any{"provider": "sync_group", "name": "Unten", "members": []any{"show", "dot"}, "dynamic": false}},
		{"config/players/save", map[string]any{"player_id": "g1", "values": map[string]any{"group_members": []any{"show", "off", "dot5"}}}},
		{"config/players/save", map[string]any{"player_id": "g1", "values": map[string]any{"group_members": []any{"show", "dot"}, "name": "Haus"}}},
		{"players/remove_group_player", map[string]any{"player_id": "g1"}},
	}
	if !reflect.DeepEqual(*changes, want) {
		t.Fatalf("got %+v", *changes)
	}
}
