package i18n

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	batchTexts = 60   // texts in one request
	batchBytes = 5000 // of German in one request, roughly
	// partBytes is how much of a help page goes into one request; pages are cut before headings.
	partBytes = 5000
	// apart is the pause between two requests: the free quota allows a few a minute.
	apart      = 6 * time.Second
	againAfter = time.Hour
	maxTries   = 3 // times a text whose translation came back damaged is asked for in all
)

// Generate asks the model once: an instruction and a text, answered with text.
type Generate func(ctx context.Context, system, text string) (string, error)

// Job is how far the translation is. Error is a German sentence ("" while all goes well).
type Job struct {
	Running bool   `json:"running"`
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Error   string `json:"error"`
}

// Translator translates what the language in use lacks.
type Translator struct {
	dir   string
	pages map[string]string // the German help pages
	gen   Generate          // nil: Gemini is not set up
	quota func(error) bool  // whether err says the quota is used up
	pause time.Duration
	again time.Duration

	mu  sync.Mutex
	job Job
}

// NewTranslator keeps its translations in dir. pages are the German help pages by name.
func NewTranslator(dir string, pages map[string]string, gen Generate, quota func(error) bool) *Translator {
	return &Translator{dir: dir, pages: pages, gen: gen, quota: quota, pause: apart, again: againAfter}
}

// State is how far it is; a nil Translator has nothing to do.
func (t *Translator) State() Job {
	if t == nil {
		return Job{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.job
}

func (t *Translator) update(f func(*Job)) {
	t.mu.Lock()
	f(&t.job)
	t.mu.Unlock()
}

// The sentences of Job.Error.
var (
	msgNoKey = N("Für diese Sprache wird ein Gemini-Schlüssel gebraucht. Bis dahin ist alles Übrige englisch.")
	msgQuota = N("Das Kontingent bei Gemini ist gerade aufgebraucht. Die Übersetzung geht später von selbst weiter.")
	msgFail  = N("Gemini antwortet gerade nicht. Die Übersetzung geht später von selbst weiter.")
)

// Run translates until nothing is missing or ctx ends. What is done is in use and saved after every request.
func (t *Translator) Run(ctx context.Context) {
	lang := Current()
	if BuiltIn(lang.Code) {
		return
	}
	for {
		err := t.round(ctx, lang)
		if err == nil || ctx.Err() != nil {
			return
		}
		msg := msgFail
		switch {
		case t.gen == nil:
			msg = msgNoKey
		case t.quota != nil && t.quota(err):
			msg = msgQuota
		}
		t.update(func(j *Job) { j.Running, j.Error = false, msg })
		slog.Warn("i18n: translation stopped", "language", lang.Code, "err", err)
		if t.gen == nil || !sleep(ctx, t.again) {
			return
		}
	}
}

func (t *Translator) round(ctx context.Context, lang Language) error {
	s := load(t.dir, lang.Code)
	var keys []string
	for k := range english {
		if _, ok := s.Texts[k]; !ok && hasLetters(k) && s.Tries[k] < maxTries {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	type part struct {
		page string
		n    int
		text string
	}
	var parts []part
	for _, page := range sortedKeys(t.pages) {
		for i, p := range split(t.pages[page]) {
			if id := partID(p); s.Parts[id] == "" && s.Tries[id] < maxTries {
				parts = append(parts, part{page, i, p})
			}
		}
	}
	batches := batch(keys)
	total := len(batches) + len(parts)
	t.update(func(j *Job) { *j = Job{Running: total > 0, Total: total} })
	if total == 0 {
		return nil
	}
	if t.gen == nil {
		return errors.New("no key")
	}
	slog.Info("i18n: translating", "language", lang.Code, "texts", len(keys), "help_parts", len(parts), "requests", total)
	done := func() error {
		help := s.helpOf(t.pages)
		if err := s.save(t.dir, lang.Code); err != nil {
			return err
		}
		if Current().Code == lang.Code {
			set(lang, s.texts(), help)
		}
		t.update(func(j *Job) { j.Done++ })
		return nil
	}
	first := true
	ask := func(system, text string) (string, error) {
		if !first && !sleep(ctx, t.pause) {
			return "", ctx.Err()
		}
		first = false
		return t.gen(ctx, system, text)
	}
	for _, b := range batches {
		in := make([]map[string]string, len(b))
		for i, k := range b {
			in[i] = map[string]string{"id": strconv.Itoa(i), "de": k, "en": english[k]}
		}
		q, _ := json.Marshal(in)
		ans, err := ask(fmt.Sprintf(textRules, lang.English), string(q))
		if err != nil {
			return err
		}
		out := parseAnswer(ans)
		bad := 0
		for i, k := range b {
			if v := strings.TrimSpace(out[strconv.Itoa(i)]); v != "" && sameMarks(k, v) {
				s.Texts[k] = v
			} else {
				s.Tries[k]++
				bad++
			}
		}
		if bad > 0 {
			slog.Warn("i18n: translations not usable, English stays", "language", lang.Code, "texts", bad)
		}
		if err := done(); err != nil {
			return err
		}
	}
	for _, p := range parts {
		ans, err := ask(fmt.Sprintf(helpRules, lang.English), p.text)
		if err != nil {
			return err
		}
		id := partID(p.text)
		if v := unfence(ans); sameShape(p.text, v) {
			s.Parts[id] = v
		} else {
			s.Tries[id]++
			slog.Warn("i18n: help part not usable", "language", lang.Code, "page", p.page, "part", p.n)
		}
		if err := done(); err != nil {
			return err
		}
	}
	t.update(func(j *Job) { j.Running = false })
	slog.Info("i18n: translated", "language", lang.Code)
	return nil
}

const textRules = `You translate the user interface of a smart speaker with a small screen into %s.
The input is a JSON list of texts with an id, the German original (de) and an English version (en).
Answer with one JSON object only: the ids as keys, the translations as values, one for every id.
Keep every placeholder exactly (%%s, %%d, %%[1]s, {0}, HH:MM), keep line breaks, quotes in the style of the language, and leading or trailing spaces out.
Never translate product names: Alexa, Echo, Show, Dot, Gemini, openHAB, Music Assistant, AirPlay, Spotify, TimeTree, TECHO5, Home Assistant. "Show" is the device: never use it as a verb.
Keep translations as short as the originals: they are labels and buttons. Address the user informally.`

const helpRules = `Translate this part of a manual from German into %s. It is Markdown.
Answer with the translated Markdown only. Keep the structure line by line: every heading with its level, lists, tables, bold text, code in backticks unchanged. In links [text](target) translate the text and keep the target unchanged.
Never translate product names: Alexa, Echo, Show, Dot, Gemini, openHAB, Music Assistant, AirPlay, Spotify, TimeTree, TECHO5, Home Assistant. Address the user informally.`

// batch cuts the keys into requests.
func batch(keys []string) [][]string {
	var out [][]string
	var cur []string
	n := 0
	for _, k := range keys {
		if len(cur) == batchTexts || len(cur) > 0 && n+len(k) > batchBytes {
			out, cur, n = append(out, cur), nil, 0
		}
		cur = append(cur, k)
		n += len(k)
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

func unfence(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if strings.HasPrefix(s, "```") && strings.HasSuffix(s, "```") {
		if _, rest, ok := strings.Cut(s, "\n"); ok {
			s = strings.TrimSpace(strings.TrimSuffix(rest, "```"))
		}
	}
	return s
}

func parseAnswer(s string) map[string]string {
	m := map[string]string{}
	var raw map[string]any
	if json.Unmarshal([]byte(unfence(s)), &raw) != nil {
		return m
	}
	for k, v := range raw {
		if t, ok := v.(string); ok {
			m[k] = t
		}
	}
	return m
}

var marks = regexp.MustCompile(`%(?:\[\d\])?[sdq%]|\{\d\}|HH:MM|\bShow\b`)

// sameMarks reports whether a and b have the same placeholders. Plain verbs (%s) must keep their order.
func sameMarks(a, b string) bool {
	x, y := marks.FindAllString(a, -1), marks.FindAllString(b, -1)
	if !strings.Contains(strings.Join(x, ""), "%") {
		sort.Strings(x)
		sort.Strings(y)
	}
	return slices.Equal(x, y)
}

var (
	heading = regexp.MustCompile(`(?m)^#{1,4} `)
	target  = regexp.MustCompile(`\]\([^)]*\)`)
)

// sameShape reports whether a translated part still has the headings and links of the original.
func sameShape(a, b string) bool {
	return b != "" && slices.Equal(heading.FindAllString(a, -1), heading.FindAllString(b, -1)) &&
		slices.Equal(sorted(target.FindAllString(a, -1)), sorted(target.FindAllString(b, -1)))
}

func sorted(s []string) []string { sort.Strings(s); return s }

// split cuts a help page before headings into parts of at most partBytes where that is possible.
func split(page string) []string {
	page = strings.ReplaceAll(page, "\r\n", "\n")
	at := heading.FindAllStringIndex(page, -1)
	var out []string
	start, last := 0, 0
	for _, a := range at {
		if a[0]-start > partBytes && last > start {
			out = append(out, strings.TrimSpace(page[start:last]))
			start = last
		}
		last = a[0]
	}
	if len(page)-start > partBytes && last > start {
		out = append(out, strings.TrimSpace(page[start:last]))
		start = last
	}
	return append(out, strings.TrimSpace(page[start:]))
}

func partID(p string) string {
	h := fnv.New64a()
	h.Write([]byte(p))
	return "help-" + strconv.FormatUint(h.Sum64(), 16)
}

// stored is a language's file: Texts by the German text, Parts of help pages by the German part's hash, Pages
// the finished help pages, Tries how often something came back damaged.
type stored struct {
	Texts map[string]string `json:"texts"`
	Parts map[string]string `json:"parts"`
	Pages map[string]string `json:"pages"`
	Tries map[string]int    `json:"tries"`
}

func file(dir, code string) string { return filepath.Join(dir, code+".json") }

func load(dir, code string) *stored {
	s := &stored{}
	b, err := os.ReadFile(file(dir, code))
	if err == nil {
		err = json.Unmarshal(b, s)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("i18n: translation not read", "language", code, "err", err)
		s = &stored{}
	}
	for _, m := range []*map[string]string{&s.Texts, &s.Parts, &s.Pages} {
		if *m == nil {
			*m = map[string]string{}
		}
	}
	if s.Tries == nil {
		s.Tries = map[string]int{}
	}
	return s
}

// save drops what no text of this version needs any more and writes the file.
func (s *stored) save(dir, code string) error {
	for k := range s.Texts {
		if _, ok := english[k]; !ok {
			delete(s.Texts, k)
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp := file(dir, code) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file(dir, code))
}

// texts is a copy for the catalog in use: the translation goes on writing into s.
func (s *stored) texts() map[string]string {
	m := make(map[string]string, len(s.Texts))
	for k, v := range s.Texts {
		m[k] = v
	}
	return m
}

func (s *stored) helpPages() map[string]string {
	m := make(map[string]string, len(s.Pages))
	for k, v := range s.Pages {
		m[k] = v
	}
	return m
}

// helpOf puts the pages together whose parts are all there.
func (s *stored) helpOf(pages map[string]string) map[string]string {
	s.Pages = map[string]string{}
next:
	for name, page := range pages {
		var out []string
		for _, p := range split(page) {
			v := s.Parts[partID(p)]
			if v == "" {
				continue next
			}
			out = append(out, v)
		}
		s.Pages[name] = strings.Join(out, "\n\n") + "\n"
	}
	return s.helpPages()
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
