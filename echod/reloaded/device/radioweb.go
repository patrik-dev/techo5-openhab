package device

import (
	"context"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/api"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/radio"
)

// radioSearch is api.Options.RadioSearch: Radio-Browser's stations for the settings page (radio.Search),
// as the page shows them.
func radioSearch(ctx context.Context, q string) ([]api.RadioHit, error) {
	return radioHits(radio.Search(ctx, q))
}

// radioHits turns stations into the page's hits; an error passes through with no hits.
func radioHits(st []radio.Station, err error) ([]api.RadioHit, error) {
	if err != nil {
		return nil, err
	}
	out := make([]api.RadioHit, 0, len(st))
	for _, s := range st {
		out = append(out, api.RadioHit{Name: s.Name, URL: s.URL, Logo: s.Logo, Country: s.Country, Tags: s.Tags,
			Codec: s.Codec, Bitrate: s.Bitrate})
	}
	return out, nil
}
