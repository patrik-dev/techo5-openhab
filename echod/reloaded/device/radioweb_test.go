package device

import (
	"errors"
	"testing"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/api"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/radio"
)

// Every field the page shows is carried over; an error comes back without hits.
func TestRadioHits(t *testing.T) {
	got, err := radioHits([]radio.Station{{Name: "SWR3", URL: "https://radio.invalid/swr3.mp3", Codec: "MP3",
		Logo: "https://radio.invalid/swr3.png", Country: "Germany", Tags: "pop, rock", Bitrate: 128, HLS: true}}, nil)
	want := api.RadioHit{Name: "SWR3", URL: "https://radio.invalid/swr3.mp3", Logo: "https://radio.invalid/swr3.png",
		Country: "Germany", Tags: "pop, rock", Codec: "MP3", Bitrate: 128}
	if err != nil || len(got) != 1 || got[0] != want {
		t.Fatalf("%+v %v", got, err)
	}
	boom := errors.New("down")
	if got, err := radioHits(nil, boom); got != nil || !errors.Is(err, boom) {
		t.Fatalf("%+v %v", got, err)
	}
}
