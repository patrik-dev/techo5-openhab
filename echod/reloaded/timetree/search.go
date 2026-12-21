package timetree

import (
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Direction says which side of now a search looks at.
type Direction int

const (
	Both Direction = iota
	Future
	Past
)

const (
	defaultLimit = 8
	maxRangeDays = 366

	errRangeEmpty   = "Der Zeitraum ist leer."
	errRangeOutside = "Der Kalender reicht nur etwa ein Jahr zurück und voraus."
)

// Query is a search. Without a range (From and To zero) Dir says which side of now; with one the
// hits within it come in time order. To is exclusive. Limit 0 is 8.
type Query struct {
	Text     string
	From, To time.Time
	Dir      Direction
	Limit    int
}

// Result is what a search found, the nearest first, and how the sync is going. Refused is the
// search's own reason for not searching (an empty range, one outside the search window); Error is
// only the sync's status.
type Result struct {
	Hits    []Occurrence
	More    int // hits beyond Hits
	Synced  time.Time
	Error   string
	Loaded  bool
	Refused string
}

// Agenda is what the calendar page shows: the next occurrence, those running, those after the next.
type Agenda struct {
	Next    *Occurrence
	Running []Occurrence
	Later   []Occurrence
	Synced  time.Time
	Error   string
	Loaded  bool
}

var germanFold = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss")

// fold is s in lower case with umlauts as ae, oe, ue and ß as ss, other accents removed and every
// run of anything but letters and digits as one space (P9-R11).
func fold(s string) string {
	s = norm.NFD.String(germanFold.Replace(strings.ToLower(s)))
	var b strings.Builder
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Mn, r):
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

var fillerWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields("termin termine der die das den dem beim bei am im zum zur mit von noch mal unser unsere wir") {
		fillerWords[w] = true
	}
}

// queryWords are the folded words of text that count: at least two runes and no filler word.
func queryWords(text string) []string {
	out := []string{}
	for _, w := range strings.Fields(fold(text)) {
		if utf8.RuneCountInString(w) >= 2 && !fillerWords[w] {
			out = append(out, w)
		}
	}
	return out
}

// matches reports whether every word is in o's folded title; a word of four runes or more ending in
// s also matches without it ("Omas"), and "geburtstag" and "geb" match every birthday.
func matches(words []string, o Occurrence) bool {
	title := fold(o.Title)
	for _, w := range words {
		if (w == "geburtstag" || w == "geb") && o.Birthday {
			continue
		}
		if strings.Contains(title, w) {
			continue
		}
		if utf8.RuneCountInString(w) >= 4 && strings.HasSuffix(w, "s") && strings.Contains(title, w[:len(w)-1]) {
			continue
		}
		return false
	}
	return true
}

// distance is how far o is from now: nothing while it runs.
func distance(o Occurrence, now time.Time) time.Duration {
	switch {
	case o.Start.After(now):
		return o.Start.Sub(now)
	case o.End.After(now):
		return 0
	}
	return now.Sub(o.End)
}

// Search finds the occurrences matching q (P9-R10, P9-R11): at most Limit of them and how many more
// there were.
func (s *Service) Search(q Query, now time.Time) Result {
	occ, st := s.occurrences()
	r := Result{Synced: st.Synced, Error: st.Error, Loaded: st.Loaded}
	limit := q.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	wfrom, wto := searchWindow(now, s.o.Loc)
	ranged := !q.From.IsZero() || !q.To.IsZero()
	from, to := q.From, q.To
	if ranged {
		n := now.In(s.o.Loc)
		today := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, s.o.Loc)
		switch {
		case from.IsZero() && to.After(today):
			from = today // "bis Ende Januar": from today on
		case from.IsZero():
			from = to.AddDate(0, 0, -maxRangeDays) // up to a past day: the year before it
		case to.IsZero():
			to = from.AddDate(0, 0, maxRangeDays)
		}
		if !from.Before(to) {
			r.Refused = errRangeEmpty
			return r
		}
		// Cut to the search window first, then to at most 366 days around now: a range reaching far
		// beyond the window on both sides finds past and coming events alike.
		if from.Before(wfrom) {
			from = wfrom
		}
		if to.After(wto) {
			to = wto
		}
		if !from.Before(to) {
			r.Refused = errRangeOutside
			return r
		}
		if to.After(from.AddDate(0, 0, maxRangeDays)) {
			// Half a year back from today, but no earlier than from and no later than leaves 366 days
			// before to: the cut holds now whenever the range does, else the part nearest now.
			start := today.AddDate(0, 0, -maxRangeDays/2)
			if last := to.AddDate(0, 0, -maxRangeDays); start.After(last) {
				start = last
			}
			if start.Before(from) {
				start = from
			}
			from, to = start, start.AddDate(0, 0, maxRangeDays)
		}
	}
	words := queryWords(q.Text)
	var hits []Occurrence
	for _, o := range occ {
		if !matches(words, o) {
			continue
		}
		switch {
		case ranged:
			if !o.Start.Before(to) || !o.End.After(from) {
				continue
			}
		case q.Dir == Future:
			if !o.End.After(now) {
				continue
			}
		case q.Dir == Past:
			if !o.Start.Before(now) {
				continue
			}
		}
		hits = append(hits, o)
	}
	byStart := func(a, b Occurrence) int {
		if c := a.Start.Compare(b.Start); c != 0 {
			return c
		}
		return strings.Compare(a.Title, b.Title)
	}
	switch {
	case ranged || q.Dir == Future:
		slices.SortStableFunc(hits, byStart)
	case q.Dir == Past:
		slices.SortStableFunc(hits, func(a, b Occurrence) int { return byStart(b, a) })
	default:
		slices.SortStableFunc(hits, func(a, b Occurrence) int {
			if c := distance(a, now) - distance(b, now); c != 0 {
				if c < 0 {
					return -1
				}
				return 1
			}
			return byStart(a, b)
		})
	}
	if len(hits) > limit {
		r.More = len(hits) - limit
		hits = hits[:limit]
	}
	r.Hits = hits
	return r
}

// Agenda is the next occurrence (the earliest starting after now), those running (by end) and the
// ones after the next (by start); Running and Later together are at most n.
func (s *Service) Agenda(now time.Time, n int) Agenda {
	if !s.Available() {
		return Agenda{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a := Agenda{Synced: s.status.Synced, Error: s.status.Error, Loaded: s.status.Loaded}
	n = max(n, 0)
	// s.occ is in start order (sync, cache and recut keep it so): walk it under the lock and copy
	// only what the page gets, so a draw costs no copy of every occurrence.
	occ := s.occ
	split, _ := slices.BinarySearchFunc(occ, now, func(o Occurrence, t time.Time) int {
		if o.Start.After(t) {
			return 1
		}
		return -1
	})
	for _, o := range occ[:split] {
		if !o.End.After(now) || n == 0 {
			continue
		}
		// The n ending first, in end order (equal ends in start order).
		i := len(a.Running)
		for i > 0 && a.Running[i-1].End.After(o.End) {
			i--
		}
		if i >= n {
			continue
		}
		if len(a.Running) < n {
			a.Running = append(a.Running, Occurrence{})
		}
		copy(a.Running[i+1:], a.Running[i:])
		a.Running[i] = o
	}
	ahead := occ[split:]
	if len(ahead) == 0 {
		return a
	}
	// The next and up to n-len(Running) after it, by start and then end: take those and any
	// further ones starting at the same time as the last taken, and order just them.
	want := 1 + n - len(a.Running)
	k := min(want, len(ahead))
	for k < len(ahead) && ahead[k].Start.Equal(ahead[k-1].Start) {
		k++
	}
	head := slices.Clone(ahead[:k])
	slices.SortStableFunc(head, func(x, y Occurrence) int {
		if c := x.Start.Compare(y.Start); c != 0 {
			return c
		}
		return x.End.Compare(y.End)
	})
	head = head[:min(want, len(head))]
	a.Next = &head[0]
	a.Later = head[1:]
	return a
}
