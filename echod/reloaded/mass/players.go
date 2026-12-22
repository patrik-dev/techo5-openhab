package mass

import (
	"context"
	"strings"
	"unicode"
)

// Player is a Music Assistant player. The queue of a player has the player's id.
type Player struct {
	ID       string
	Name     string
	Provider string
	State    string
	QueueID  string
	// Available is false for stale entries (an answer without the field counts as available).
	Available bool
	// Members are the ids of a group's players.
	Members []string
}

type rawPlayer struct {
	ID        string   `json:"player_id"`
	Name      string   `json:"name"`
	Provider  string   `json:"provider"`
	State     string   `json:"playback_state"`
	Available *bool    `json:"available"`
	Members   []string `json:"group_members"`
}

// Players lists the available players.
func (c *Client) Players(ctx context.Context) ([]Player, error) {
	var raw []rawPlayer
	null, err := c.call(ctx, "players/all", map[string]any{"return_unavailable": false}, &raw)
	if err != nil {
		return nil, err
	}
	if null {
		return nil, ErrBadAnswer
	}
	out := make([]Player, 0, len(raw))
	for _, r := range raw {
		if r.ID == "" {
			continue
		}
		avail := r.Available == nil || *r.Available
		out = append(out, Player{ID: r.ID, Name: r.Name, Provider: r.Provider, State: r.State, QueueID: r.ID, Available: avail, Members: r.Members})
	}
	return out, nil
}

func fold(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

// FindPlayer finds the Show: by exact id if id is set, otherwise by name (ignoring case and
// spaces) among the airplay players. Stale unavailable duplicates are ignored. None is
// ErrPlayerMissing, several ErrPlayerAmbiguous.
func (c *Client) FindPlayer(ctx context.Context, name, id string) (Player, error) {
	ps, err := c.Players(ctx)
	if err != nil {
		return Player{}, err
	}
	var hits []Player
	for _, p := range ps {
		if !p.Available {
			continue
		}
		if id != "" {
			if p.ID == id {
				hits = append(hits, p)
			}
			continue
		}
		if name != "" && p.Provider == "airplay" && fold(p.Name) == fold(name) {
			hits = append(hits, p)
		}
	}
	switch len(hits) {
	case 0:
		return Player{}, ErrPlayerMissing
	case 1:
		return hits[0], nil
	}
	return Player{}, ErrPlayerAmbiguous
}
