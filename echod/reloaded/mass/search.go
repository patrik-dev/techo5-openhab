package mass

import (
	"context"
	"strings"
)

const searchLimit = 10

// Item is a track or an artist found in a music provider.
type Item struct {
	URI      string
	Name     string
	Artists  []string
	Provider string
}

// Results of a search; empty slices when nothing was found.
type Results struct {
	Tracks, Artists []Item
}

type rawItem struct {
	URI      string `json:"uri"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Artists  []struct {
		Name string `json:"name"`
	} `json:"artists"`
}

func (r rawItem) item() Item {
	it := Item{URI: r.URI, Name: r.Name, Provider: r.Provider}
	for _, a := range r.Artists {
		if a.Name != "" {
			it.Artists = append(it.Artists, a.Name)
		}
	}
	return it
}

func items(raw []rawItem) []Item {
	var out []Item
	for _, r := range raw {
		if r.URI == "" || r.Name == "" {
			continue
		}
		out = append(out, r.item())
	}
	return out
}

// Search looks for tracks and artists over all providers. Either track or artist may be empty.
func (c *Client) Search(ctx context.Context, track, artist string) (Results, error) {
	q := strings.TrimSpace(strings.TrimSpace(track) + " " + strings.TrimSpace(artist))
	if q == "" {
		return Results{}, nil
	}
	var raw struct {
		Tracks  []rawItem `json:"tracks"`
		Artists []rawItem `json:"artists"`
	}
	null, err := c.call(ctx, "music/search", map[string]any{
		"search_query": q,
		"media_types":  []string{"track", "artist"},
		"limit":        searchLimit,
	}, &raw)
	if err != nil {
		return Results{}, err
	}
	if null {
		return Results{}, ErrBadAnswer
	}
	return Results{Tracks: items(raw.Tracks), Artists: items(raw.Artists)}, nil
}
