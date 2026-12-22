// Package radio plays internet radio as a music.Source: it finds stations among the owner's
// favorites and in Radio-Browser, fetches the stream itself (only from internet addresses, with ICY
// titles), and decodes it with the image's ffmpeg running as an unprivileged user.
package radio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/radiobrowser"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/board"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

// ErrSearchUnavailable is returned by Find and Search when no Radio-Browser mirror answered.
var ErrSearchUnavailable = errors.New("radio: searching Radio-Browser failed")

// UserAgent names this daemon to Radio-Browser and to the stations. main sets it to
// "techo-reloaded/<version>".
var UserAgent = "techo-reloaded/dev"

// Station is a playable station. HLS marks an HLS playlist address, whose playlists and segments
// Go fetches through the checked client and pipes to ffmpeg (ruling P3-R5); Favorite marks one from
// the owner's configuration. Logo is the address of its picture (an internet address, or empty);
// Country, Tags (at most two of Radio-Browser's, joined by ", ") and Bitrate (kbit/s, 0 unknown)
// are what Radio-Browser says of it.
type Station struct {
	Name, URL, Codec string
	Logo             string
	Country, Tags    string
	Bitrate          int
	HLS              bool
	Favorite         bool
}

// FromConfig is the station of a favorite.
func FromConfig(f config.RadioStation) Station {
	return Station{Name: f.Name, URL: f.URL, Logo: f.Logo, HLS: isHLSURL(f.URL), Favorite: true}
}

// searchLimit is how many Radio-Browser hits Find asks for (most votes first).
const searchLimit = 8

// Search asks Radio-Browser for pageAsk hits and returns at most pageHits of them, as some are
// left out (P8-PF6).
const (
	pageAsk  = 16
	pageHits = 8
)

// maxLogoURL is the longest logo address kept, as long as a favorite's may be.
const maxLogoURL = 2048

// directoryServers are Radio-Browser's mirrors, tried in turn (the same as radiobrowser's).
var directoryServers = []string{"https://de1.api.radio-browser.info", "https://de2.api.radio-browser.info",
	"https://fi1.api.radio-browser.info", "https://nl1.api.radio-browser.info"}

// directoryClient asks Radio-Browser, a fixed set of public hosts.
var directoryClient = &http.Client{Timeout: 12 * time.Second}

// Find returns the stations called name. Favorites whose name matches (ignoring case, umlaut
// spelling, spaces, punctuation and a leading "Radio") come first and alone; without one, it asks
// Radio-Browser and returns its hits without OGG and FLAC streams (ffmpeg on the device has no Vorbis
// or FLAC decoder), without addresses that are not on the internet and without repeated addresses.
// No match is an empty list, not an error.
func Find(ctx context.Context, favs []config.RadioStation, name string) ([]Station, error) {
	want := normalize(name)
	if want == "" {
		return nil, nil
	}
	var out []Station
	for _, f := range favs {
		if normalize(f.Name) == want {
			out = append(out, FromConfig(f))
		}
	}
	if len(out) > 0 {
		return out, nil
	}
	return search(ctx, strings.TrimSpace(name), searchLimit, 0)
}

// Search returns at most 8 Radio-Browser stations whose name contains q, most voted first, for the
// settings page: only Radio-Browser (favorites are not looked at), left out what Find leaves out
// (OGG, FLAC, addresses not on the internet, repeated addresses). A logo that is not an internet
// address is dropped, the hit kept. A blank q is no hits.
func Search(ctx context.Context, q string) ([]Station, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil, nil
	}
	return search(ctx, q, pageAsk, pageHits)
}

// search asks Radio-Browser for ask stations called name and returns the playable ones, at most keep
// (0: all).
func search(ctx context.Context, name string, ask, keep int) ([]Station, error) {
	hits, err := searchDirectory(ctx, name, ask)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrSearchUnavailable, why(err))
	}
	var out []Station
	seen := map[string]bool{}
	for _, h := range hits {
		switch strings.ToUpper(strings.TrimSpace(h.Codec)) {
		case "OGG", "FLAC":
			continue
		}
		if seen[h.URL] {
			continue
		}
		seen[h.URL] = true
		out = append(out, h)
		if keep > 0 && len(out) == keep {
			break
		}
	}
	return out, nil
}

// searchDirectory asks the first mirror that answers for limit stations whose name contains name,
// most voted first, working streams only: the query radiobrowser.Search makes, under this daemon's
// name.
func searchDirectory(ctx context.Context, name string, limit int) ([]Station, error) {
	v := url.Values{"hidebroken": {"true"}, "order": {"votes"}, "reverse": {"true"},
		"limit": {strconv.Itoa(limit)}, "name": {name}}
	var last error
	for _, srv := range directoryServers {
		out, err := directoryGet(ctx, srv+"/json/stations/search?"+v.Encode())
		if err == nil {
			return out, nil
		}
		last = err
		if ctx.Err() != nil {
			break
		}
	}
	return nil, last
}

func directoryGet(ctx context.Context, u string) ([]Station, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	resp, err := directoryClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("directory answered %d", resp.StatusCode)
	}
	var raw []struct {
		Name        string `json:"name"`
		URLResolved string `json:"url_resolved"`
		URL         string `json:"url"`
		Codec       string `json:"codec"`
		HLS         int    `json:"hls"`
		Favicon     string `json:"favicon"`
		Country     string `json:"country"`
		Tags        string `json:"tags"`
		Bitrate     int    `json:"bitrate"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&raw); err != nil {
		return nil, errors.New("directory answer not readable")
	}
	var out []Station
	for _, r := range raw {
		u := r.URLResolved
		if u == "" {
			u = r.URL
		}
		name := strings.Join(strings.Fields(cleanText(r.Name)), " ")
		if name == "" || !radiobrowser.Public(u) {
			continue
		}
		if !playable(r.Codec, r.HLS == 1 || isHLSURL(u), mp3Only) {
			continue
		}
		out = append(out, Station{Name: name, URL: u, Codec: r.Codec, HLS: r.HLS == 1 || isHLSURL(u),
			Logo: logoURL(r.Favicon), Country: oneLine(r.Country), Tags: firstTags(r.Tags), Bitrate: max(r.Bitrate, 0)})
	}
	return out, nil
}

// mp3Only is board.MP3Only; a variable for the tests.
var mp3Only = board.MP3Only

// playable is whether this device can decode a station: all of them with ffmpeg, else only plain MP3.
func playable(codec string, hls, mp3Only bool) bool {
	return !mp3Only || (!hls && strings.EqualFold(strings.TrimSpace(codec), "MP3"))
}

// logoURL is a logo address if it is an internet one of at most maxLogoURL bytes, otherwise "".
func logoURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) > maxLogoURL || !radiobrowser.Public(raw) {
		return ""
	}
	return raw
}

// oneLine is untrusted text on one line, its spaces collapsed.
func oneLine(s string) string { return strings.Join(strings.Fields(cleanText(s)), " ") }

// firstTags are the first two of Radio-Browser's comma-separated tags, joined by ", ".
func firstTags(raw string) string {
	var out []string
	for _, t := range strings.Split(raw, ",") {
		if t = oneLine(t); t != "" {
			out = append(out, t)
			if len(out) == 2 {
				break
			}
		}
	}
	return strings.Join(out, ", ")
}

// isHLSURL is whether an address names an HLS playlist by its extension.
func isHLSURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return strings.EqualFold(path.Ext(u.Path), ".m3u8")
}

// umlauts are spelled out, as people type them without the dots.
var umlauts = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss",
	"a\u0308", "ae", "o\u0308", "oe", "u\u0308", "ue")

// normalize makes station names comparable: lower case, umlauts spelled out (composed or with a
// combining diaeresis), only letters and digits, and without a leading "radio" unless that is all.
func normalize(s string) string {
	s = umlauts.Replace(strings.ToLower(s))
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	n := b.String()
	if rest := strings.TrimPrefix(n, "radio"); rest != "" {
		return rest
	}
	return n
}

// SameName reports whether two station names are the same once compared as Find compares them
// (case, umlaut spelling, spaces, punctuation and a leading "Radio" ignored).
func SameName(a, b string) bool {
	na := normalize(a)
	return na != "" && na == normalize(b)
}
