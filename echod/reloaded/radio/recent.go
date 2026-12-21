package radio

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/radiobrowser"
)

// recentMax is how many stations "Zuletzt gehört" keeps; recentNameMax how many runes of a name.
const (
	recentMax     = 4
	recentNameMax = 100
	recentFileMax = 1 << 20
)

// Recent is "Zuletzt gehört" (P8-R6): the station started last (a favorite too) and the last 4
// different stations that were not a favorite when they started, newest first, kept in a file so
// they outlast a restart. A station is known by its stream address (P8-R2).
type Recent struct {
	path    string
	changed chan struct{}

	mu     sync.Mutex
	last   *Station
	recent []Station
}

// recentEntry is a station as the file holds it: name, stream address and logo address.
type recentEntry struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Logo string `json:"logo,omitempty"`
}

type recentFile struct {
	Last   *recentEntry  `json:"last,omitempty"`
	Recent []recentEntry `json:"recent"`
}

// OpenRecent reads the store at path. A missing or unreadable file is an empty store, never an
// error; what in it is not a station on the internet is left out, a name cut to 100 runes, a logo
// that is not an internet address dropped, and at most 4 kept.
func OpenRecent(path string) *Recent {
	r := &Recent{path: path, changed: make(chan struct{}, 1)}
	f, err := os.Open(path)
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Warn("radio: recent stations not readable, starting empty", "err", err)
		}
		return r
	}
	defer f.Close()
	var raw recentFile
	if err := json.NewDecoder(io.LimitReader(f, recentFileMax)).Decode(&raw); err != nil {
		slog.Warn("radio: recent stations file broken, starting empty")
		return r
	}
	if raw.Last != nil {
		if st, ok := fromEntry(*raw.Last); ok {
			r.last = &st
		}
	}
	for _, e := range raw.Recent {
		st, ok := fromEntry(e)
		if !ok || r.has(st.URL) {
			continue
		}
		r.recent = append(r.recent, st)
		if len(r.recent) == recentMax {
			break
		}
	}
	return r
}

// fromEntry is the station of an entry, if it is one: a name and an internet address.
func fromEntry(e recentEntry) (Station, bool) {
	st, ok := clean(Station{Name: e.Name, URL: e.URL, Logo: e.Logo})
	return st, ok
}

// clean is a station as the store keeps it, if it may: name on one line and at most 100 runes, an
// internet stream address, a logo only if an internet address. HLS follows the address.
func clean(st Station) (Station, bool) {
	name := oneLine(st.Name)
	if r := []rune(name); len(r) > recentNameMax {
		name = strings.TrimSpace(string(r[:recentNameMax]))
	}
	u := strings.TrimSpace(st.URL)
	if name == "" || !radiobrowser.Public(u) {
		return Station{}, false
	}
	return Station{Name: name, URL: u, Logo: logoURL(st.Logo), HLS: isHLSURL(u)}, true
}

func (r *Recent) has(url string) bool {
	for _, s := range r.recent {
		if s.URL == url {
			return true
		}
	}
	return false
}

// Add records a station that started: it becomes the last one and, unless it is a favorite, the
// newest of the list (once, by address). A station without a name or not on the internet is not
// recorded. The store is written and Changed signalled.
func (r *Recent) Add(st Station, favorite bool) {
	c, ok := clean(st)
	if !ok {
		return
	}
	r.mu.Lock()
	r.last = &c
	if !favorite {
		list := []Station{c}
		for _, s := range r.recent {
			if s.URL != c.URL && len(list) < recentMax {
				list = append(list, s)
			}
		}
		r.recent = list
	}
	r.save()
	r.mu.Unlock()
	select {
	case r.changed <- struct{}{}:
	default:
	}
}

// List is the stations heard last that were not favorites, newest first, at most 4.
func (r *Recent) List() []Station {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Station(nil), r.recent...)
}

// Last is the station started last.
func (r *Recent) Last() (Station, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.last == nil {
		return Station{}, false
	}
	return *r.last, true
}

// Changed signals after each Add (buffered 1, so a slow reader misses none of its last change).
func (r *Recent) Changed() <-chan struct{} { return r.changed }

// save writes the store atomically: a temporary file in the same folder (0600), synced, renamed
// over the old one. A failure is logged (without any address) and the store kept in memory.
// Called with r.mu held.
func (r *Recent) save() {
	f := recentFile{Recent: make([]recentEntry, 0, len(r.recent))}
	if r.last != nil {
		f.Last = &recentEntry{Name: r.last.Name, URL: r.last.URL, Logo: r.last.Logo}
	}
	for _, s := range r.recent {
		f.Recent = append(f.Recent, recentEntry{Name: s.Name, URL: s.URL, Logo: s.Logo})
	}
	b, err := json.Marshal(f)
	if err == nil {
		err = writeAtomic(r.path, b)
	}
	if err != nil {
		slog.Warn("radio: recent stations not saved", "why", why(err))
	}
}

func writeAtomic(path string, b []byte) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	if err = tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err = tmp.Write(b); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
