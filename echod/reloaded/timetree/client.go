// Package timetree reads calendars from TimeTree through its (unofficial) web interface:
// sign-in with e-mail and password, the calendar list, label colours and the event sync pages.
// It only reads; nothing is ever written to TimeTree.
package timetree

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image/color"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Errors of the client. Their texts never name an address, an e-mail, a password, a session or
// anything TimeTree answered; errors from the network are replaced, never wrapped.
var (
	ErrCredentials = errors.New("timetree: wrong e-mail or password")               // error code -702
	ErrLocked      = errors.New("timetree: too many sign-ins")                      // error code -495
	ErrLogin       = errors.New("timetree: sign-in failed")                         // other code, no session cookie
	ErrSession     = errors.New("timetree: session no longer valid")                // 401/403
	ErrUnreachable = errors.New("timetree: unreachable")                            // network, timeout, 5xx, 429
	ErrAPIChanged  = errors.New("timetree: unexpected answer (interface changed?)") // other JSON, missing fields, page loop
)

const (
	defaultBaseV1  = "https://timetreeapp.com/api/v1"
	timeTreeHost   = "timetreeapp.com"
	requestTimeout = 30 * time.Second
	maxPage        = 8 << 20 // bytes of one answer
	maxFollowPages = 100     // event pages after the first
	maxEvents      = 20000   // raw events of one calendar in one call
	sessionCookie  = "_session_id"
	clientHeader   = "web/2.1.0/en"
)

// errForeignHost refuses a request (or a redirect) that would leave https://timetreeapp.com.
var errForeignHost = errors.New("timetree: not timetreeapp.com over https")

// ClientOptions configures a Client.
type ClientOptions struct {
	BaseV1 string       // "" = https://timetreeapp.com/api/v1
	HTTP   *http.Client // nil = an own client: 30 s, https to timetreeapp.com only (redirects too)
}

// Client talks to TimeTree's web interface. It keeps no state between calls: the session is the
// caller's. It never logs.
type Client struct {
	base string
	http *http.Client
	// onlyTimeTree: every request and every redirect must go to https://timetreeapp.com
	// (set for the own client, i.e. in production).
	onlyTimeTree bool
}

// NewClient returns a client for o.
func NewClient(o ClientOptions) *Client {
	c := &Client{base: strings.TrimRight(o.BaseV1, "/"), http: o.HTTP}
	if c.base == "" {
		c.base = defaultBaseV1
	}
	if c.http == nil {
		c.onlyTimeTree = true
		c.http = &http.Client{
			Timeout: requestTimeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if !isTimeTree(req.URL) {
					return errForeignHost
				}
				if len(via) >= 10 {
					return errors.New("timetree: too many redirects")
				}
				return nil
			},
		}
	}
	return c
}

func isTimeTree(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || u.User != nil {
		return false
	}
	return strings.EqualFold(u.Hostname(), timeTreeHost) && (u.Port() == "" || u.Port() == "443")
}

// Calendar is one active calendar of the account.
type Calendar struct{ ID, Name string }

// RawEvent is one event as the sync pages carry it. StartAt/EndAt are milliseconds since 1970;
// Type 1 is a birthday, Category 2 a memo; Deleted comes from a non-null deactivated_at.
type RawEvent struct {
	UUID, Title, StartTZ, EndTZ, LabelID string
	AllDay                               bool
	StartAt, EndAt                       int64
	Recurrences                          []string
	Type, Category                       int
	Deleted                              bool
}

// Login signs in with e-mail and password and returns the session (the _session_id cookie).
func (c *Client) Login(ctx context.Context, email, password string) (string, error) {
	id, err := newDeviceUUID()
	if err != nil {
		return "", ErrLogin
	}
	body, err := json.Marshal(struct {
		UID      string `json:"uid"`
		Password string `json:"password"`
		UUID     string `json:"uuid"`
	}{email, password, id})
	if err != nil {
		return "", ErrLogin
	}
	status, header, data, err := c.do(ctx, http.MethodPut, "/auth/email/signin", "", "", body)
	if err != nil {
		return "", err
	}
	if status == http.StatusTooManyRequests || status >= 500 {
		return "", ErrUnreachable
	}
	var answer struct {
		Error *struct {
			Code flexInt `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &answer) == nil && answer.Error != nil {
		switch answer.Error.Code {
		case -702:
			return "", ErrCredentials
		case -495:
			return "", ErrLocked
		}
		return "", ErrLogin
	}
	if status < 200 || status > 299 {
		return "", ErrLogin
	}
	for _, ck := range (&http.Response{Header: header}).Cookies() {
		if ck.Name == sessionCookie && ck.Value != "" {
			return ck.Value, nil
		}
	}
	return "", ErrLogin
}

// newDeviceUUID returns 32 random hex characters, new for every sign-in.
func newDeviceUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// Calendars lists the account's calendars, without deactivated ones.
func (c *Client) Calendars(ctx context.Context, session string) ([]Calendar, error) {
	data, err := c.get(ctx, session, "/calendars", "since=0")
	if err != nil {
		return nil, err
	}
	var page struct {
		Calendars *[]json.RawMessage `json:"calendars"`
	}
	if json.Unmarshal(data, &page) != nil || page.Calendars == nil {
		return nil, ErrAPIChanged
	}
	cals := []Calendar{}
	for _, raw := range *page.Calendars {
		var w struct {
			ID            flexString      `json:"id"`
			Name          string          `json:"name"`
			DeactivatedAt json.RawMessage `json:"deactivated_at"`
		}
		if json.Unmarshal(raw, &w) != nil || w.ID == "" || present(w.DeactivatedAt) {
			continue
		}
		cals = append(cals, Calendar{ID: string(w.ID), Name: w.Name})
	}
	return cals, nil
}

// Labels returns the colour of each label of a calendar by label ID. Labels whose colour is
// neither "#rrggbb" nor a number 0xRRGGBB are left out.
func (c *Client) Labels(ctx context.Context, session, calID string) (map[string]color.NRGBA, error) {
	data, err := c.get(ctx, session, "/calendar/"+url.PathEscape(calID)+"/labels", "")
	if err != nil {
		return nil, err
	}
	var page struct {
		CalendarLabels *[]json.RawMessage `json:"calendar_labels"`
		Labels         *[]json.RawMessage `json:"labels"`
	}
	if json.Unmarshal(data, &page) != nil {
		return nil, ErrAPIChanged
	}
	list := page.CalendarLabels
	if list == nil {
		list = page.Labels
	}
	if list == nil {
		return nil, ErrAPIChanged
	}
	out := map[string]color.NRGBA{}
	for _, raw := range *list {
		var w struct {
			ID    flexString      `json:"id"`
			Color json.RawMessage `json:"color"`
		}
		if json.Unmarshal(raw, &w) != nil || w.ID == "" {
			continue
		}
		if col, ok := parseColor(w.Color); ok {
			out[string(w.ID)] = col
		}
	}
	return out, nil
}

func parseColor(raw json.RawMessage) (color.NRGBA, bool) {
	var v uint64
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if len(s) != 7 || s[0] != '#' {
			return color.NRGBA{}, false
		}
		n, err := strconv.ParseUint(s[1:], 16, 32)
		if err != nil {
			return color.NRGBA{}, false
		}
		v = n
	} else if json.Unmarshal(raw, &v) != nil || v > 0xffffff {
		return color.NRGBA{}, false
	}
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 0xff}, true
}

// Events reads the event sync pages of a calendar from cursor since (0 = everything), following
// chunk until it is false (at most 100 further pages), and returns the events and the cursor for
// the next call. A page that does not move the cursor, more than 100 further pages or more than
// 20 000 events are ErrAPIChanged. Events without uuid or start_at are skipped.
func (c *Client) Events(ctx context.Context, session, calID string, since int64) ([]RawEvent, int64, error) {
	path := "/calendar/" + url.PathEscape(calID) + "/events/sync"
	var events []RawEvent
	cur := since
	for page := 0; ; page++ {
		if page > maxFollowPages {
			return nil, 0, ErrAPIChanged
		}
		query := ""
		if cur != 0 {
			query = "since=" + strconv.FormatInt(cur, 10)
		}
		data, err := c.get(ctx, session, path, query)
		if err != nil {
			return nil, 0, err
		}
		var p struct {
			Events *json.RawMessage `json:"events"`
			Since  *flexInt         `json:"since"`
			Chunk  *bool            `json:"chunk"`
		}
		if json.Unmarshal(data, &p) != nil || p.Events == nil {
			return nil, 0, ErrAPIChanged
		}
		var raws []json.RawMessage
		if json.Unmarshal(*p.Events, &raws) != nil {
			return nil, 0, ErrAPIChanged
		}
		for _, raw := range raws {
			if e, ok := decodeEvent(raw); ok {
				events = append(events, e)
			}
		}
		if len(events) > maxEvents {
			return nil, 0, ErrAPIChanged
		}
		if p.Chunk == nil || !*p.Chunk {
			if p.Since != nil {
				cur = int64(*p.Since)
			}
			return events, cur, nil
		}
		if p.Since == nil || int64(*p.Since) == cur {
			return nil, 0, ErrAPIChanged
		}
		cur = int64(*p.Since)
	}
}

func decodeEvent(raw json.RawMessage) (RawEvent, bool) {
	var w struct {
		UUID          flexString      `json:"uuid"`
		Title         string          `json:"title"`
		AllDay        bool            `json:"all_day"`
		StartAt       *flexInt        `json:"start_at"`
		EndAt         flexInt         `json:"end_at"`
		StartTZ       string          `json:"start_timezone"`
		EndTZ         string          `json:"end_timezone"`
		Recurrences   []string        `json:"recurrences"`
		LabelID       flexString      `json:"label_id"`
		Type          flexInt         `json:"type"`
		Category      flexInt         `json:"category"`
		DeactivatedAt json.RawMessage `json:"deactivated_at"`
	}
	if json.Unmarshal(raw, &w) != nil || w.UUID == "" || w.StartAt == nil {
		return RawEvent{}, false
	}
	return RawEvent{
		UUID: string(w.UUID), Title: w.Title, StartTZ: w.StartTZ, EndTZ: w.EndTZ, LabelID: string(w.LabelID),
		AllDay: w.AllDay, StartAt: int64(*w.StartAt), EndAt: int64(w.EndAt), Recurrences: w.Recurrences,
		Type: int(w.Type), Category: int(w.Category), Deleted: present(w.DeactivatedAt),
	}, true
}

// present reports whether a JSON value is there and not null.
func present(raw json.RawMessage) bool {
	s := bytes.TrimSpace(raw)
	return len(s) > 0 && !bytes.Equal(s, []byte("null"))
}

// get makes a GET with the session and maps the status: 401/403 ErrSession, 429/5xx
// ErrUnreachable, any other non-2xx ErrAPIChanged.
func (c *Client) get(ctx context.Context, session, path, query string) ([]byte, error) {
	status, _, data, err := c.do(ctx, http.MethodGet, path, query, session, nil)
	if err != nil {
		return nil, err
	}
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return nil, ErrSession
	case status == http.StatusTooManyRequests || status >= 500:
		return nil, ErrUnreachable
	case status < 200 || status > 299:
		return nil, ErrAPIChanged
	}
	return data, nil
}

// do sends one request (30 s at most) and reads at most maxPage bytes of the answer; a longer
// answer is ErrAPIChanged. Errors are this package's own (or the caller's context error).
func (c *Client) do(ctx context.Context, method, path, query, session string, body []byte) (int, http.Header, []byte, error) {
	rctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	u, err := url.Parse(c.base + path)
	if err != nil {
		return 0, nil, nil, ErrUnreachable
	}
	u.RawQuery = query
	if c.onlyTimeTree && !isTimeTree(u) {
		return 0, nil, nil, ErrUnreachable
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(rctx, method, u.String(), rd)
	if err != nil {
		return 0, nil, nil, ErrUnreachable
	}
	req.Header.Set("X-Timetreea", clientHeader)
	req.Header.Set("Content-Type", "application/json")
	if session != "" {
		req.Header.Set("Cookie", sessionCookie+"="+session)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, nil, c.netErr(ctx, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxPage+1))
	if err != nil {
		return 0, nil, nil, c.netErr(ctx, err)
	}
	if len(data) > maxPage {
		return 0, nil, nil, ErrAPIChanged
	}
	return resp.StatusCode, resp.Header, data, nil
}

// netErr replaces a transport error (which may name the URL) with a sentinel.
func (c *Client) netErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, errForeignHost) {
		return ErrAPIChanged
	}
	return ErrUnreachable
}

// flexString accepts a JSON string or number (IDs arrive as either); null is "".
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if bytes.Equal(b, []byte("null")) {
		return nil
	}
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*f = flexString(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*f = flexString(n.String())
	return nil
}

// flexInt accepts a JSON integer or a string holding one; null is 0.
type flexInt int64

func (f *flexInt) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if bytes.Equal(b, []byte("null")) {
		return nil
	}
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		b = []byte(s)
	}
	n, err := strconv.ParseInt(string(b), 10, 64)
	if err != nil {
		return errors.New("timetree: not an integer")
	}
	*f = flexInt(n)
	return nil
}
