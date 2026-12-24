// Package share keeps what is the same on every device of the house (accounts, items, cameras, stations …)
// the same: a change saved on one is taken over by the others. The devices are brought together once with a
// code; from then on they talk directly to each other, encrypted with a key only they have. What belongs to
// one device (name, volume, brightness, night, wake word) is never touched.
package share

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

// Path is where the devices talk to each other.
const Path = "/share"

const (
	bodyMax  = 512 << 10
	codeLife = 10 * time.Minute
	every    = 2 * time.Minute
	soon     = 5 * time.Second // while no other device is known yet, and after a change
	timeout  = 5 * time.Second
	goneFor  = 10 * time.Minute // a device not heard from this long is no longer listed
)

// The code has 20 letters and digits of these, 100 bits: it cannot be guessed, nor found from what is sent.
const (
	letters = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	codeLen = 20
)

var (
	ErrCode   = errors.New("share: no device knows this code")
	ErrNobody = errors.New("share: no other device found")
	ErrForm   = errors.New("share: not a code")
)

// Store is the running configuration (settings.Store).
type Store interface {
	Get() config.Config
	Update(func(*config.Config) error) ([]string, error)
}

// section is a part of the configuration that is shared as one.
type section struct {
	name string
	of   func(c *config.Config) any // a pointer to it, or to a copy that put writes back
	put  func(c *config.Config, v any)
}

type maPart struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

type panelPart struct {
	Columns int                `json:"columns"`
	Rows    int                `json:"rows"`
	Tiles   []config.PanelTile `json:"tiles"`
	Power   []config.PowerItem `json:"power"`
}

const panelName = "panel"

var sections = []section{
	{"language", func(c *config.Config) any { return &c.Language }, nil},
	{"gemini", func(c *config.Config) any { return &c.Gemini }, nil},
	{"openhab", func(c *config.Config) any { return &c.OpenHAB }, nil},
	{"music_assistant", func(c *config.Config) any { return &maPart{c.MusicAssistant.URL, c.MusicAssistant.Token} },
		func(c *config.Config, v any) {
			p := v.(*maPart)
			c.MusicAssistant.URL, c.MusicAssistant.Token = p.URL, p.Token
		}},
	{"timetree", func(c *config.Config) any { return &c.TimeTree }, nil},
	{"weather", func(c *config.Config) any { return &c.Panel.Weather }, nil},
	{panelName, func(c *config.Config) any {
		return &panelPart{c.Panel.Columns, c.Panel.Rows, c.Panel.Tiles, c.Panel.Power}
	}, func(c *config.Config, v any) {
		p := v.(*panelPart)
		c.Panel.Columns, c.Panel.Rows, c.Panel.Tiles, c.Panel.Power = p.Columns, p.Rows, p.Tiles, p.Power
	}},
	{"cameras", func(c *config.Config) any { return &c.Cameras }, nil},
	{"radio", func(c *config.Config) any { return &c.Radio }, nil},
	{"phrases", func(c *config.Config) any { return &c.Announce.Phrases }, nil},
	{"notify", func(c *config.Config) any { return &c.Notify.Item }, nil},
}

// data is the section of c as it is sent. An empty list, map and none are the same.
func (s section) data(c config.Config) []byte {
	b, _ := json.Marshal(s.of(&c))
	if string(b) == "null" || string(b) == "{}" {
		return []byte("[]")
	}
	return b
}

// apply puts what another device sent into c. The section is replaced, not mixed.
func (s section) apply(c *config.Config, b []byte) error {
	var blank config.Config
	v := s.of(&blank)
	if string(b) != "[]" {
		if err := json.Unmarshal(b, v); err != nil {
			return fmt.Errorf("share: %s: %w", s.name, err)
		}
	}
	if s.put != nil {
		s.put(c, v)
		return nil
	}
	b2, _ := json.Marshal(v)
	dst := s.of(c)
	reset(dst)
	return json.Unmarshal(b2, dst)
}

func reset(v any) {
	switch p := v.(type) {
	case *string:
		*p = ""
	case *config.Gemini:
		*p = config.Gemini{}
	case *config.OpenHAB:
		*p = config.OpenHAB{}
	case *config.TimeTree:
		*p = config.TimeTree{}
	case *config.WeatherCfg:
		*p = config.WeatherCfg{}
	case *map[string]config.Camera:
		*p = nil
	case *config.Radio:
		*p = config.Radio{}
	case *[]string:
		*p = nil
	default:
		panic(fmt.Sprintf("share: no reset for %T", v))
	}
}

func hash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// mark says which state of a section a device has: Rev counts its changes, By is the device that made the
// last one, Hash what it looks like. The higher Rev wins, then the higher By.
type mark struct {
	Rev  int    `json:"rev"`
	By   string `json:"by,omitempty"`
	Hash string `json:"hash,omitempty"`
}

func (m mark) newer(o mark) bool { return m.Rev > o.Rev || m.Rev == o.Rev && m.Rev > 0 && m.By > o.By }

type part struct {
	Rev  int             `json:"rev"`
	By   string          `json:"by"`
	Data json.RawMessage `json:"data"`
}

// file is what is kept over a restart. Without a key this device shares nothing.
type file struct {
	Key   []byte          `json:"key,omitempty"`
	ID    string          `json:"id,omitempty"`
	Marks map[string]mark `json:"marks,omitempty"`
}

// The messages. ID names the code or the group without giving either away; Box is the content, sealed.
type envelope struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Box  []byte `json:"box,omitempty"`
}

type content struct {
	Name  string          `json:"name"`
	Key   []byte          `json:"key,omitempty"` // only in the answer to a code
	Parts map[string]part `json:"parts"`
}

// State is for the page.
type State struct {
	On     bool     `json:"on"`
	Others []string `json:"others"`
	At     string   `json:"at"` // of the last exchange, RFC 3339
}

type heard struct {
	name string
	at   time.Time
}

// Sync is this device among those that share.
type Sync struct {
	path   string
	store  Store
	name   func() string
	addrs  func() []string // host:port of the other devices
	client *http.Client
	now    func() time.Time
	poke   chan struct{}

	version string // SetUpdater
	updater Updater

	mu     sync.Mutex
	f      file
	code   string
	until  time.Time
	others map[string]heard // by address or, for one that called here, by name
	skip   map[string]mark  // what this version could not take over
}

// New reads what path keeps. addrs are the other devices of the home network.
func New(path string, store Store, name func() string, addrs func() []string) *Sync {
	s := &Sync{path: path, store: store, name: name, addrs: addrs, now: time.Now, poke: make(chan struct{}, 1),
		client: &http.Client{Timeout: timeout}, others: map[string]heard{}, skip: map[string]mark{}}
	b, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(b, &s.f)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("share: what is shared cannot be read; this device is on its own", "err", err)
		s.f = file{}
	}
	if len(s.f.Key) != 32 {
		s.f = file{}
	}
	if s.f.Marks == nil {
		s.f.Marks = map[string]mark{}
	}
	return s
}

func (s *Sync) save() error {
	b, err := json.Marshal(s.f)
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// State is how it stands.
func (s *Sync) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := State{On: len(s.f.Key) > 0, Others: []string{}}
	var last time.Time
	for _, o := range s.others {
		if s.now().Sub(o.at) > goneFor {
			continue
		}
		if !slices.Contains(st.Others, o.name) {
			st.Others = append(st.Others, o.name)
		}
		if o.at.After(last) {
			last = o.at
		}
	}
	slices.Sort(st.Others)
	if !last.IsZero() {
		st.At = last.Format(time.RFC3339)
	}
	return st
}

// NewCode is a code another device can join with, once and within ten minutes. The first one makes this
// device the start of the group: what it has is what the others get.
func (s *Sync) NewCode() (string, time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.f.Key) == 0 {
		s.f = file{Key: random(32), ID: hex.EncodeToString(random(8)), Marks: map[string]mark{}}
		s.start(s.store.Get())
		if err := s.save(); err != nil {
			s.f = file{Marks: map[string]mark{}}
			return "", time.Time{}, err
		}
		slog.Info("share: this device starts sharing")
	}
	b := random(codeLen)
	for i := range b {
		b[i] = letters[int(b[i])%len(letters)]
	}
	s.code, s.until = string(b), s.now().Add(codeLife)
	return s.code[:5] + "-" + s.code[5:10] + "-" + s.code[10:15] + "-" + s.code[15:], s.until, nil
}

// start marks every section that has something in it as this device's own first state, and leaves the marks
// that are there.
func (s *Sync) start(c config.Config) {
	var blank config.Config
	blank.ApplyDefaults()
	for _, sec := range sections {
		if s.f.Marks[sec.name].Rev > 0 {
			continue
		}
		d := sec.data(c)
		m := mark{Hash: hash(d)}
		if !bytes.Equal(d, sec.data(blank)) || sec.name == "language" { // the language is always a choice
			m.Rev, m.By = 1, s.f.ID
		}
		s.f.Marks[sec.name] = m
	}
	s.leaveOut(c)
}

// leaveOut forgets the state of what this device keeps for itself: joined again, the others' wins.
func (s *Sync) leaveOut(c config.Config) {
	if c.Share.OwnPanel {
		delete(s.f.Marks, panelName)
	}
}

// Leave ends the sharing on this device. Its settings stay as they are.
func (s *Sync) Leave() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.f, s.code, s.others = file{Marks: map[string]mark{}}, "", map[string]heard{}
	if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	slog.Info("share: this device is on its own again")
	return nil
}

// clean is a code as it was made, whatever was typed around it.
func clean(code string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case 'O':
			r = '0'
		case 'I', 'L':
			r = '1'
		}
		if strings.ContainsRune(letters, r) {
			return r
		}
		return -1
	}, strings.ToUpper(code))
}

// Join takes this device into the group of the one that shows code, with all it shares.
func (s *Sync) Join(ctx context.Context, code string) error {
	code = clean(code)
	if len(code) != codeLen {
		return ErrForm
	}
	addrs := s.addrs()
	if len(addrs) == 0 {
		return ErrNobody
	}
	key := derive("key", code)
	for _, a := range addrs {
		ans, err := s.post(ctx, a, envelope{Kind: "join", ID: name("code", []byte(code))})
		if err != nil {
			continue
		}
		var c content
		if open(key, "join", ans.Box, &c) != nil || len(c.Key) != 32 {
			continue
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.f = file{Key: c.Key, ID: hex.EncodeToString(random(8)), Marks: map[string]mark{}}
		s.skip = map[string]mark{}
		if err := s.merge(c.Parts); err != nil {
			s.f = file{Marks: map[string]mark{}}
			return err
		}
		s.start(s.store.Get()) // what only this device has goes to the others
		s.others[a] = heard{c.Name, s.now()}
		s.wake()
		slog.Info("share: joined")
		return s.save()
	}
	return ErrCode
}

// note takes changes made on this device since the last look. Under mu.
func (s *Sync) note(c config.Config) (changed bool) {
	for _, sec := range sections {
		if sec.name == panelName && c.Share.OwnPanel {
			continue
		}
		h, m := hash(sec.data(c)), s.f.Marks[sec.name]
		switch {
		case m.Hash == h:
			continue
		case m.Hash != "":
			m.Rev, m.By = m.Rev+1, s.f.ID
			slog.Info("share: changed here", "section", sec.name)
		}
		m.Hash = h
		s.f.Marks[sec.name] = m
		changed = true
	}
	if _, has := s.f.Marks[panelName]; has && c.Share.OwnPanel {
		s.leaveOut(c)
		changed = true
	}
	return changed
}

// parts is what this device has. Under mu, after note.
func (s *Sync) parts(c config.Config) map[string]part {
	out := map[string]part{}
	for _, sec := range sections {
		if m := s.f.Marks[sec.name]; m.Rev > 0 {
			out[sec.name] = part{Rev: m.Rev, By: m.By, Data: sec.data(c)}
		}
	}
	return out
}

// merge takes over what is newer. Under mu.
func (s *Sync) merge(in map[string]part) error {
	own := s.store.Get().Share.OwnPanel
	var take []section
	for _, sec := range sections {
		p, ok := in[sec.name]
		m := mark{Rev: p.Rev, By: p.By}
		if !ok || !m.newer(s.f.Marks[sec.name]) || s.skip[sec.name] == m || own && sec.name == panelName {
			continue
		}
		if hash(p.Data) == s.f.Marks[sec.name].Hash { // the same made on both
			m.Hash = s.f.Marks[sec.name].Hash
			s.f.Marks[sec.name] = m
			continue
		}
		take = append(take, sec)
	}
	if len(take) == 0 {
		return nil
	}
	put := func(secs ...section) error {
		_, err := s.store.Update(func(c *config.Config) error {
			for _, sec := range secs {
				if err := sec.apply(c, in[sec.name].Data); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		c := s.store.Get()
		for _, sec := range secs {
			p := in[sec.name]
			s.f.Marks[sec.name] = mark{Rev: p.Rev, By: p.By, Hash: hash(sec.data(c))}
			slog.Info("share: taken over from another device", "section", sec.name)
		}
		return nil
	}
	if put(take...) == nil {
		return nil
	}
	// One of them does not fit this version: the others are taken all the same.
	for _, sec := range take {
		if err := put(sec); err != nil {
			var fe *config.FieldError
			if !errors.As(err, &fe) && !errors.As(err, new(*json.UnmarshalTypeError)) {
				return err // not saved
			}
			s.skip[sec.name] = mark{Rev: in[sec.name].Rev, By: in[sec.name].By}
			slog.Warn("share: a section of another device does not fit here", "section", sec.name)
		}
	}
	return nil
}

func (s *Sync) wake() {
	select {
	case s.poke <- struct{}{}:
	default:
	}
}

// Run exchanges with the others until ctx ends: at the start, after each change (changes signals one) and
// every two minutes.
func (s *Sync) Run(ctx context.Context, changes <-chan config.Config) error {
	wait := soon
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-changes:
			wait = time.Second // a restart may follow: tell the others before
			s.mu.Lock()
			if len(s.f.Key) > 0 && s.note(s.store.Get()) {
				if err := s.save(); err != nil {
					slog.Warn("share: not saved", "err", err)
				}
			} else {
				wait = every
			}
			s.mu.Unlock()
			if wait == every {
				continue
			}
		case <-s.poke:
		case <-time.After(wait):
		}
		wait = every
		if s.round(ctx) == 0 && s.State().On {
			wait = 3 * soon
		}
	}
}

// round exchanges with every device known now and says with how many it worked.
func (s *Sync) round(ctx context.Context) (n int) {
	s.mu.Lock()
	on := len(s.f.Key) > 0
	s.mu.Unlock()
	if !on {
		return 0
	}
	for _, a := range s.addrs() {
		if s.exchange(ctx, a) == nil {
			n++
		}
	}
	return n
}

func (s *Sync) exchange(ctx context.Context, addr string) error {
	s.mu.Lock()
	c := s.store.Get()
	if s.note(c) {
		if err := s.save(); err != nil {
			slog.Warn("share: not saved", "err", err)
		}
	}
	key := s.f.Key
	mine := content{Name: s.name(), Parts: s.parts(c)}
	s.mu.Unlock()
	box, err := seal(key, "ask", mine)
	if err != nil {
		return err
	}
	ans, err := s.post(ctx, addr, envelope{Kind: "sync", ID: name("group", key), Box: box})
	if err != nil {
		return err
	}
	var theirs content
	if err := open(key, "answer", ans.Box, &theirs); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !bytes.Equal(key, s.f.Key) {
		return nil // left or joined another group meanwhile
	}
	return s.take(addr, theirs)
}

// take is what came from another device of the group. Under mu.
func (s *Sync) take(from string, c content) error {
	s.others[from] = heard{c.Name, s.now()}
	if err := s.merge(c.Parts); err != nil {
		return err
	}
	return s.save()
}

func (s *Sync) post(ctx context.Context, addr string, e envelope) (envelope, error) {
	var ans envelope
	b, _ := json.Marshal(e)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+Path, bytes.NewReader(b))
	if err != nil {
		return ans, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return ans, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ans, fmt.Errorf("share: status %d", resp.StatusCode)
	}
	return ans, json.NewDecoder(io.LimitReader(resp.Body, bodyMax)).Decode(&ans)
}

// ServeHTTP answers another device: one that joins with the code shown here, or one of the group. Anything
// else gets the same refusal, without a reason.
func (s *Sync) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	var e envelope
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, bodyMax)).Decode(&e) != nil {
		http.Error(w, "message", http.StatusBadRequest)
		return
	}
	ask := s.answer
	if e.Kind == "update" {
		ask = func(e envelope) (envelope, bool) { return s.answerUpdate(r.Context(), e) }
	}
	ans, ok := ask(e)
	if !ok {
		http.Error(w, "unknown", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(ans)
}

func (s *Sync) answer(e envelope) (envelope, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var no envelope
	if len(s.f.Key) == 0 {
		return no, false
	}
	switch e.Kind {
	case "join":
		if s.code == "" || s.now().After(s.until) || e.ID != name("code", []byte(s.code)) {
			return no, false
		}
		key := derive("key", s.code)
		s.code = "" // once
		c := s.store.Get()
		s.note(c)
		box, err := seal(key, "join", content{Name: s.name(), Key: s.f.Key, Parts: s.parts(c)})
		slog.Info("share: another device joined with the code")
		return envelope{Kind: "join", Box: box}, err == nil
	case "sync":
		var c content
		if e.ID != name("group", s.f.Key) || open(s.f.Key, "ask", e.Box, &c) != nil {
			return no, false
		}
		s.note(s.store.Get()) // before it is compared: a change here must not be lost
		if err := s.take(c.Name, c); err != nil {
			slog.Warn("share: not taken over", "err", err)
		}
		box, err := seal(s.f.Key, "answer", content{Name: s.name(), Parts: s.parts(s.store.Get())})
		return envelope{Kind: "sync", Box: box}, err == nil
	}
	return no, false
}

func random(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

func derive(what, code string) []byte {
	h := sha256.Sum256([]byte("techo-reloaded " + what + "\x00" + code))
	return h[:]
}

// name is a public name for something secret.
func name(what string, secret []byte) string {
	h := sha256.Sum256(append([]byte("techo-reloaded name of the "+what+"\x00"), secret...))
	return hex.EncodeToString(h[:16])
}

// seal encrypts v with AES-256-GCM; use keeps a message from being taken for another kind.
func seal(key []byte, use string, v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	g, err := gcm(key)
	if err != nil {
		return nil, err
	}
	nonce := random(g.NonceSize())
	return g.Seal(nonce, nonce, b, []byte(use)), nil
}

func open(key []byte, use string, box []byte, v any) error {
	g, err := gcm(key)
	if err != nil {
		return err
	}
	if len(box) < g.NonceSize() {
		return errors.New("share: short message")
	}
	b, err := g.Open(nil, box[:g.NonceSize()], box[g.NonceSize():], []byte(use))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func gcm(key []byte) (cipher.AEAD, error) {
	c, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(c)
}
