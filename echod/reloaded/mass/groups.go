package mass

import (
	"context"
	"errors"
	"slices"
	"strings"
)

// groupProvider is Music Assistant's provider of permanent groups that play in step.
const groupProvider = "sync_group"

// ErrGroup is a change of a group that Music Assistant does not have, or with speakers that do not fit.
var ErrGroup = errors.New("music assistant group or speaker does not fit")

// Speaker is a player that can be put into a group. Fits are the speakers it plays in step with.
type Speaker struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Available bool     `json:"available"`
	Fits      []string `json:"fits"`
}

// Group is a permanent group.
type Group struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Members []string `json:"members"`
	Playing bool     `json:"playing"`
}

type groupPlayer struct {
	ID        string   `json:"player_id"`
	Name      string   `json:"name"`
	Provider  string   `json:"provider"`
	Type      string   `json:"type"`
	State     string   `json:"playback_state"`
	Available bool     `json:"available"`
	Static    []string `json:"static_group_members"`
	Fits      []string `json:"can_group_with"`
}

// Groups lists the speakers that can be grouped and the permanent groups. A speaker that is off is listed
// only while a group holds it (Music Assistant keeps old entries for good).
func (c *Client) Groups(ctx context.Context) ([]Speaker, []Group, error) {
	var raw []groupPlayer
	null, err := c.call(ctx, "players/all", map[string]any{"return_unavailable": true}, &raw)
	if err != nil {
		return nil, nil, err
	}
	if null {
		return nil, nil, ErrBadAnswer
	}
	speakers, groups, held := []Speaker{}, []Group{}, map[string]bool{}
	for _, p := range raw {
		if p.ID == "" || p.Type != "group" || p.Provider != groupProvider {
			continue
		}
		groups = append(groups, Group{ID: p.ID, Name: p.Name, Members: append([]string{}, p.Static...), Playing: p.State == "playing"})
		for _, m := range p.Static {
			held[m] = true
		}
	}
	for _, p := range raw {
		if p.ID == "" || p.Type == "group" || !held[p.ID] && (!p.Available || len(p.Fits) == 0) {
			continue
		}
		speakers = append(speakers, Speaker{ID: p.ID, Name: p.Name, Available: p.Available, Fits: append([]string{}, p.Fits...)})
	}
	byName := func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }
	slices.SortStableFunc(speakers, func(a, b Speaker) int { return byName(a.Name, b.Name) })
	slices.SortStableFunc(groups, func(a, b Group) int { return byName(a.Name, b.Name) })
	return speakers, groups, nil
}

// fitting checks members against what Music Assistant has: at least two known speakers, each once, that
// all play in step. A speaker that is off tells nothing about the others and is let through.
func fitting(speakers []Speaker, members []string) error {
	if len(members) < 2 {
		return ErrGroup
	}
	byID := map[string]Speaker{}
	for _, s := range speakers {
		byID[s.ID] = s
	}
	for i, a := range members {
		sa, ok := byID[a]
		if !ok || slices.Contains(members[:i], a) {
			return ErrGroup
		}
		for _, b := range members[:i] {
			sb := byID[b]
			if sa.Available && sb.Available && !slices.Contains(sa.Fits, b) && !slices.Contains(sb.Fits, a) {
				return ErrGroup
			}
		}
	}
	return nil
}

// CreateGroup makes a permanent group.
func (c *Client) CreateGroup(ctx context.Context, name string, members []string) error {
	speakers, _, err := c.Groups(ctx)
	if err != nil {
		return err
	}
	if err := fitting(speakers, members); err != nil {
		return err
	}
	return c.Call(ctx, "players/create_group_player", map[string]any{"provider": groupProvider, "name": name, "members": members, "dynamic": false}, nil)
}

// ChangeGroup sets a group's name and speakers.
func (c *Client) ChangeGroup(ctx context.Context, id, name string, members []string) error {
	speakers, groups, err := c.Groups(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(groups, func(g Group) bool { return g.ID == id })
	if i < 0 {
		return ErrGroup
	}
	if err := fitting(speakers, members); err != nil {
		return err
	}
	values := map[string]any{"group_members": members}
	if name != groups[i].Name {
		values["name"] = name
	}
	return c.Call(ctx, "config/players/save", map[string]any{"player_id": id, "values": values}, nil)
}

// RemoveGroup deletes a permanent group for good; its speakers stay. Anything else is refused.
func (c *Client) RemoveGroup(ctx context.Context, id string) error {
	_, groups, err := c.Groups(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(groups, func(g Group) bool { return g.ID == id }) {
		return ErrGroup
	}
	return c.Call(ctx, "players/remove_group_player", map[string]any{"player_id": id}, nil)
}
