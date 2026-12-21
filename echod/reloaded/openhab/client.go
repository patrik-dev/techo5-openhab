// Package openhab is a small REST client for the openHAB items API.
package openhab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var (
	ErrUnreachable  = errors.New("openhab unreachable")   // network, timeout, 5xx
	ErrUnauthorized = errors.New("openhab refused token") // 401/403
	ErrNoItem       = errors.New("openhab: no such item") // 404
	// ErrNotConfigured is every call's error while the address is empty: no request is made.
	ErrNotConfigured = errors.New("openhab: not set up (no address)")
)

// Item is the subset of an openHAB item the daemon needs.
type Item struct {
	Name, Label, Type, State string
	GroupType                string // for a Group: the type of its members, e.g. "Switch"
	Groups, Tags             []string
}

type wireItem struct {
	Name       string   `json:"name"`
	Label      string   `json:"label"`
	Type       string   `json:"type"`
	State      string   `json:"state"`
	GroupType  string   `json:"groupType"`
	GroupNames []string `json:"groupNames"`
	Tags       []string `json:"tags"`
}

func (w wireItem) item() Item {
	return Item{Name: w.Name, Label: w.Label, Type: w.Type, State: w.State, GroupType: w.GroupType, Groups: w.GroupNames, Tags: w.Tags}
}

// Client talks to one openHAB server.
type Client struct {
	base  string
	token string
	http  *http.Client
	// events streams without an overall timeout; eventIdle (default 5 min) ends a stream that
	// delivered nothing.
	events    *http.Client
	eventIdle time.Duration
}

// New returns a client for baseURL (e.g. http://host:8080) using a bearer token.
func New(baseURL, token string) *Client {
	return &Client{
		base:   strings.TrimRight(baseURL, "/"),
		token:  token,
		http:   &http.Client{Timeout: 5 * time.Second},
		events: newEventsClient(),
	}
}

// Configured reports whether the client has an address; without one every call is ErrNotConfigured.
func (c *Client) Configured() bool { return c.base != "" }

// newRequest builds a request with the token and the headers every call carries. The token
// never leaves the Authorization header. Without an address it is ErrNotConfigured.
func (c *Client) newRequest(ctx context.Context, method, path, query, contentType, body, accept string) (*http.Request, error) {
	if c.base == "" {
		return nil, ErrNotConfigured
	}
	u := c.base + path
	if query != "" {
		u += "?" + query
	}
	req, err := http.NewRequestWithContext(ctx, method, u, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return req, nil
}

func (c *Client) do(ctx context.Context, method, path, query, contentType, body, accept string) ([]byte, error) {
	req, err := c.newRequest(ctx, method, path, query, contentType, body, accept)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, transportErr(ctx, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, transportErr(ctx, err)
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, ErrUnauthorized
	case resp.StatusCode == http.StatusNotFound:
		return nil, ErrNoItem
	case resp.StatusCode >= 500:
		return nil, fmt.Errorf("%w: status %d", ErrUnreachable, resp.StatusCode)
	case resp.StatusCode >= 400:
		return nil, fmt.Errorf("openhab: unexpected status %d", resp.StatusCode)
	}
	return data, nil
}

// transportErr classifies a failed request: the caller's own cancellation is
// reported as such, anything else (network, client timeout) as unreachable.
func transportErr(ctx context.Context, err error) error {
	if cerr := ctx.Err(); cerr != nil {
		return fmt.Errorf("openhab: request aborted: %w", cerr)
	}
	return fmt.Errorf("%w: %w", ErrUnreachable, err)
}

func checkName(name string) error {
	if name == "" || name == "." || name == ".." {
		return fmt.Errorf("openhab: invalid item name %q", name)
	}
	return nil
}

// Items lists all items (non-recursive) with the fields the daemon uses.
func (c *Client) Items(ctx context.Context) ([]Item, error) {
	data, err := c.do(ctx, http.MethodGet, "/rest/items", "recursive=false&fields=name,label,type,groupType,state,groupNames,tags", "", "", "application/json")
	if err != nil {
		return nil, err
	}
	var wire []wireItem
	if err := json.Unmarshal(data, &wire); err != nil {
		return nil, fmt.Errorf("openhab: bad items response: %w", err)
	}
	items := make([]Item, len(wire))
	for i, w := range wire {
		items[i] = w.item()
	}
	return items, nil
}

// Item fetches a single item by name.
func (c *Client) Item(ctx context.Context, name string) (Item, error) {
	if err := checkName(name); err != nil {
		return Item{}, err
	}
	data, err := c.do(ctx, http.MethodGet, "/rest/items/"+url.PathEscape(name), "", "", "", "application/json")
	if err != nil {
		return Item{}, err
	}
	var w wireItem
	if err := json.Unmarshal(data, &w); err != nil {
		return Item{}, fmt.Errorf("openhab: bad item response: %w", err)
	}
	return w.item(), nil
}

// Send posts a command (e.g. "ON") to an item as text/plain.
func (c *Client) Send(ctx context.Context, name, command string) error {
	if err := checkName(name); err != nil {
		return err
	}
	_, err := c.do(ctx, http.MethodPost, "/rest/items/"+url.PathEscape(name), "", "text/plain", command, "")
	return err
}
