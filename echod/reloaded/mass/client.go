// Package mass is a small client for the Music Assistant HTTP API (POST /api with a bearer token).
package mass

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

const (
	callTimeout = 10 * time.Second
	maxBody     = 4 << 20
)

// Client talks to one Music Assistant server.
type Client struct {
	base  string
	token string
	hc    *http.Client
}

// New returns a client. hc nil means a client that dials only private addresses, times out after
// 10 s and follows no redirect (the token must never be sent elsewhere).
func New(baseURL, token string, hc *http.Client) *Client {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if hc == nil {
		hc = &http.Client{
			Timeout: callTimeout,
			Transport: &http.Transport{
				DialContext:         config.PrivateDialer(&net.Dialer{Timeout: callTimeout}),
				Proxy:               nil,
				TLSHandshakeTimeout: callTimeout,
			},
			CheckRedirect: noRedirect,
		}
		if config.ValidMAURL(base) != nil {
			base = ""
		}
	} else {
		c := *hc
		c.CheckRedirect = noRedirect
		hc = &c
	}
	return &Client{base: base, token: strings.TrimSpace(token), hc: hc}
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// CloseIdleConnections closes the connections kept open for the next call; a client made for one
// question (the connection test) calls it when done.
func (c *Client) CloseIdleConnections() { c.hc.CloseIdleConnections() }

// Configured reports whether address and token are present.
func (c *Client) Configured() bool { return c != nil && c.base != "" && c.token != "" }

// Call sends one command and decodes the answer (the result itself) into out (may be nil).
// An answer of JSON null leaves out untouched and is not an error; callers treat it as not found.
func (c *Client) Call(ctx context.Context, command string, args any, out any) error {
	_, err := c.call(ctx, command, args, out)
	return err
}

// call also reports whether the answer was JSON null.
func (c *Client) call(ctx context.Context, command string, args any, out any) (null bool, err error) {
	if !c.Configured() {
		return false, ErrNotConfigured
	}
	if args == nil {
		args = struct{}{}
	}
	body, err := json.Marshal(struct {
		Command string `json:"command"`
		Args    any    `json:"args"`
	}{command, args})
	if err != nil {
		return false, ErrBadAnswer
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/api", bytes.NewReader(body))
	if err != nil {
		return false, ErrNetwork
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		// err carries the URL; say only that it failed.
		return false, ErrNetwork
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return false, ErrNetwork
	}
	if len(data) > maxBody {
		return false, ErrBadAnswer
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return false, ErrAuth
	case resp.StatusCode >= 300:
		return false, &ServerError{Status: resp.StatusCode, Code: errorCode(data)}
	}
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return true, nil
	}
	if string(data) == "null" {
		return true, nil
	}
	if out == nil {
		return false, nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return false, ErrBadAnswer
	}
	return false, nil
}

func errorCode(data []byte) string {
	var e struct {
		Code string `json:"error_code"`
	}
	if json.Unmarshal(data, &e) != nil {
		return ""
	}
	return plainCode(e.Code)
}

// ServerInfo is the part of the info answer used here.
type ServerInfo struct {
	Version string `json:"server_version"`
}

// Info asks for the server's version.
func (c *Client) Info(ctx context.Context) (ServerInfo, error) {
	var i ServerInfo
	null, err := c.call(ctx, "info", nil, &i)
	if err == nil && (null || i.Version == "") {
		err = ErrBadAnswer
	}
	return i, err
}

// queueErr maps a 404 on a queue command to ErrPlayerMissing.
func queueErr(err error) error {
	var se *ServerError
	if errors.As(err, &se) && se.Status == http.StatusNotFound {
		return ErrPlayerMissing
	}
	return err
}
