package radio

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

func rst(n int) Station {
	return Station{Name: fmt.Sprintf("Sender %d", n), URL: fmt.Sprintf("https://s%d.invalid/live", n), Logo: fmt.Sprintf("https://s%d.invalid/l.png", n)}
}

func recentPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "radio-recent.json")
}

func TestRecentKeepsFourDistinctNewestFirst(t *testing.T) {
	r := OpenRecent(recentPath(t))
	if len(r.List()) != 0 {
		t.Fatalf("new store lists %+v", r.List())
	}
	if _, ok := r.Last(); ok {
		t.Fatal("new store has a last station")
	}
	for _, n := range []int{1, 2, 3, 2, 4, 5} {
		r.Add(rst(n), false)
	}
	select {
	case <-r.Changed():
	default:
		t.Fatal("Changed did not signal")
	}
	got := r.List()
	want := []Station{rst(5), rst(4), rst(2), rst(3)}
	if len(got) != len(want) {
		t.Fatalf("List = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("List[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
	if last, ok := r.Last(); !ok || last != rst(5) {
		t.Fatalf("Last = %+v %v", last, ok)
	}
}

// A favorite is the last station but does not go into the list.
func TestRecentFavoriteOnlyLast(t *testing.T) {
	r := OpenRecent(recentPath(t))
	r.Add(rst(1), false)
	r.Add(rst(2), false)
	before := r.List()
	fav := Station{Name: "SWR3", URL: "https://swr3.invalid/live", Favorite: true}
	r.Add(fav, true)
	if last, ok := r.Last(); !ok || last.URL != fav.URL || last.Name != fav.Name {
		t.Fatalf("Last = %+v %v, want the favorite", last, ok)
	}
	after := r.List()
	if len(after) != len(before) || after[0] != before[0] || after[1] != before[1] {
		t.Fatalf("List changed: %+v -> %+v", before, after)
	}
}

func TestRecentSurvivesReopen(t *testing.T) {
	p := recentPath(t)
	r := OpenRecent(p)
	r.Add(rst(1), false)
	r.Add(rst(2), false)
	r.Add(Station{Name: "Fav", URL: "https://fav.invalid/live"}, true)
	q := OpenRecent(p)
	if a, b := r.List(), q.List(); len(a) != 2 || len(b) != 2 || a[0] != b[0] || a[1] != b[1] {
		t.Fatalf("reopened List = %+v, want %+v", b, a)
	}
	la, _ := r.Last()
	lb, ok := q.Last()
	if !ok || la != lb {
		t.Fatalf("reopened Last = %+v %v, want %+v", lb, ok, la)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if m := fi.Mode().Perm(); m != 0o600 {
			t.Errorf("mode %o, want 600", m)
		}
	}
	// No temporary files are left beside it.
	es, _ := os.ReadDir(filepath.Dir(p))
	if len(es) != 1 {
		t.Errorf("folder holds %d files, want 1", len(es))
	}
}

func TestRecentBadFile(t *testing.T) {
	write := func(t *testing.T, body string) string {
		t.Helper()
		p := recentPath(t)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// Garbage is an empty store.
	for _, body := range []string{"nicht json", `{"last": 5, "recent": "x"}`, ""} {
		r := OpenRecent(write(t, body))
		if _, ok := r.Last(); ok || len(r.List()) != 0 {
			t.Errorf("%q: List %+v", body, r.List())
		}
	}
	// A missing file too.
	if r := OpenRecent(filepath.Join(t.TempDir(), "none.json")); len(r.List()) != 0 {
		t.Errorf("missing file: %+v", r.List())
	}

	type rec struct {
		Name string `json:"name"`
		URL  string `json:"url"`
		Logo string `json:"logo,omitempty"`
	}
	var many []rec
	for i := 0; i < 50; i++ {
		many = append(many, rec{Name: fmt.Sprintf("S%d", i), URL: fmt.Sprintf("https://s%d.invalid/x", i)})
	}
	b, _ := json.Marshal(map[string]any{"recent": many})
	if r := OpenRecent(write(t, string(b))); len(r.List()) != 4 || r.List()[0].Name != "S0" {
		t.Errorf("50 entries: %+v", r.List())
	}

	long := strings.Repeat("ä", 5000)
	b, _ = json.Marshal(map[string]any{
		"last":   rec{Name: long, URL: "https://long.invalid/x"},
		"recent": []rec{{Name: long, URL: "https://long.invalid/x"}, {Name: "Home", URL: "http://192.168.1.9/x"}, {Name: "Ok", URL: "https://ok.invalid/x", Logo: "http://192.168.1.9/l.png"}},
	})
	r := OpenRecent(write(t, string(b)))
	got := r.List()
	if len(got) != 2 || got[1].Name != "Ok" || got[1].Logo != "" {
		t.Fatalf("List = %.200v", got)
	}
	if n := utf8.RuneCountInString(got[0].Name); n != 100 {
		t.Errorf("name has %d runes, want 100", n)
	}
	if last, ok := r.Last(); !ok || utf8.RuneCountInString(last.Name) != 100 {
		t.Errorf("Last = %.120v %v", last, ok)
	}
}

// A station that is not on the internet or has no name is not recorded.
func TestRecentRefusesBadStation(t *testing.T) {
	r := OpenRecent(recentPath(t))
	r.Add(Station{Name: "Home", URL: "http://192.168.1.9/x"}, false)
	r.Add(Station{Name: "  ", URL: "https://a.invalid/x"}, false)
	if _, ok := r.Last(); ok || len(r.List()) != 0 {
		t.Fatalf("recorded: %+v", r.List())
	}
}
