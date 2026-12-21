// Package gemini is a small standard-library client for the Gemini
// generateContent API: audio in, function calls out, and text to speech.
package gemini

import (
	"bytes"
	"context"
	"encoding/base64"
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
	ErrQuota       = errors.New("gemini quota exhausted") // 429
	ErrUnavailable = errors.New("gemini unavailable")     // network, timeout, 5xx
	ErrEmpty       = errors.New("gemini returned no usable answer")
	// ErrNotConfigured is every call's error while the key is empty: no request is made.
	ErrNotConfigured = errors.New("gemini: not set up (no key)")
)

const (
	defaultBase     = "https://generativelanguage.googleapis.com/v1beta/"
	generateTimeout = 20 * time.Second
	maxErrBody      = 200
	maxStatusBody   = 64 << 10 // read at most this much of a failed answer
)

// Part is one piece of a message. Raw, when set, is the part exactly as the
// model sent it (including fields such as thoughtSignature) and is sent back
// verbatim; the other fields are then only informational.
type Part struct {
	Text   string
	Audio  []byte // WAV
	Call   *Call
	Result *Result
	Raw    json.RawMessage
}

type Call struct {
	ID, Name string
	Args     map[string]any
}

type Result struct {
	ID, Name string
	Response map[string]any
}

// Content is one message; Role is "user" or "model".
type Content struct {
	Role  string
	Parts []Part
}

// Tool is one function declaration; Parameters is a JSON schema.
type Tool struct {
	Name, Description string
	Parameters        map[string]any
}

type Request struct {
	System   string
	Contents []Content
	Tools    []Tool
}

// Reply is the model's answer. Raw is the model content to append unchanged to
// the next request's Contents when sending function results back.
type Reply struct {
	Text  string
	Calls []Call
	Raw   Content
}

// Client talks to the Gemini API with one key.
type Client struct {
	key         string
	model       string
	ttsModel    string
	ttsFallback string
	voice       string
	base        string
	http        *http.Client
}

// New returns a client. The key is only ever sent in the x-goog-api-key header.
func New(apiKey, model, ttsModel, voice string) *Client {
	return &Client{
		key: apiKey, model: model, ttsModel: ttsModel, voice: voice,
		base: defaultBase,
		http: &http.Client{Timeout: generateTimeout},
	}
}

type wirePart struct {
	Text             string        `json:"text,omitempty"`
	InlineData       *wireInline   `json:"inlineData,omitempty"`
	FunctionCall     *wireCall     `json:"functionCall,omitempty"`
	FunctionResponse *wireResponse `json:"functionResponse,omitempty"`
	Thought          bool          `json:"thought,omitempty"`
}

type wireInline struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

type wireCall struct {
	ID   string         `json:"id,omitempty"`
	Name string         `json:"name"`
	Args map[string]any `json:"args,omitempty"`
}

type wireResponse struct {
	ID       string         `json:"id,omitempty"`
	Name     string         `json:"name"`
	Response map[string]any `json:"response"`
}

func encodePart(p Part) (json.RawMessage, error) {
	if len(p.Raw) > 0 {
		return p.Raw, nil
	}
	var w wirePart
	switch {
	case p.Call != nil:
		w.FunctionCall = &wireCall{ID: p.Call.ID, Name: p.Call.Name, Args: p.Call.Args}
	case p.Result != nil:
		w.FunctionResponse = &wireResponse{ID: p.Result.ID, Name: p.Result.Name, Response: p.Result.Response}
	case len(p.Audio) > 0:
		w.InlineData = &wireInline{MimeType: "audio/wav", Data: base64.StdEncoding.EncodeToString(p.Audio)}
	default:
		w.Text = p.Text
	}
	return json.Marshal(w)
}

func encodeRequest(r Request) ([]byte, error) {
	body := map[string]any{}
	if r.System != "" {
		body["systemInstruction"] = map[string]any{"parts": []any{map[string]any{"text": r.System}}}
	}
	contents := make([]any, 0, len(r.Contents))
	for _, c := range r.Contents {
		parts := make([]json.RawMessage, 0, len(c.Parts))
		for _, p := range c.Parts {
			b, err := encodePart(p)
			if err != nil {
				return nil, err
			}
			parts = append(parts, b)
		}
		contents = append(contents, map[string]any{"role": c.Role, "parts": parts})
	}
	body["contents"] = contents
	if len(r.Tools) > 0 {
		decls := make([]any, 0, len(r.Tools))
		for _, t := range r.Tools {
			d := map[string]any{"name": t.Name, "description": t.Description}
			if t.Parameters != nil {
				d["parameters"] = t.Parameters
			}
			decls = append(decls, d)
		}
		body["tools"] = []any{map[string]any{"functionDeclarations": decls}}
	}
	return json.Marshal(body)
}

type wireResponseBody struct {
	Candidates []struct {
		Content struct {
			Role  string            `json:"role"`
			Parts []json.RawMessage `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	PromptFeedback struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
}

// Generate sends one generateContent request and parses the first candidate.
func (c *Client) Generate(ctx context.Context, r Request) (Reply, error) {
	body, err := encodeRequest(r)
	if err != nil {
		return Reply{}, fmt.Errorf("gemini: encode request: %w", err)
	}
	data, err := c.post(ctx, c.model, body)
	if err != nil {
		return Reply{}, err
	}
	var resp wireResponseBody
	if err := json.Unmarshal(data, &resp); err != nil {
		return Reply{}, fmt.Errorf("gemini: bad response: %w", err)
	}
	if len(resp.Candidates) == 0 {
		return Reply{}, fmt.Errorf("%w: no candidates, blockReason=%s", ErrEmpty, resp.PromptFeedback.BlockReason)
	}
	cand := resp.Candidates[0]
	reply := Reply{Raw: Content{Role: "model"}}
	var text strings.Builder
	for _, raw := range cand.Content.Parts {
		var w wirePart
		if err := json.Unmarshal(raw, &w); err != nil {
			return Reply{}, fmt.Errorf("gemini: bad part: %w", err)
		}
		p := Part{Text: w.Text, Raw: append(json.RawMessage(nil), raw...)}
		if w.FunctionCall != nil {
			call := Call{ID: w.FunctionCall.ID, Name: w.FunctionCall.Name, Args: w.FunctionCall.Args}
			p.Call = &call
			reply.Calls = append(reply.Calls, call)
		} else if w.Text != "" && !w.Thought {
			text.WriteString(w.Text)
		}
		reply.Raw.Parts = append(reply.Raw.Parts, p)
	}
	reply.Text = text.String()
	if reply.Text == "" && len(reply.Calls) == 0 {
		return Reply{}, fmt.Errorf("%w: finishReason=%s", ErrEmpty, cand.FinishReason)
	}
	return reply, nil
}

// post sends body to models/{model}:generateContent and returns the response
// body of a 200 answer; every failure is classified into the package errors.
func (c *Client) post(ctx context.Context, model string, body []byte) ([]byte, error) {
	resp, err := c.send(ctx, model, "generateContent", body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, c.transportErr(ctx, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, c.statusErr(resp.StatusCode, data)
	}
	return data, nil
}

// send posts body to models/{model}:{method}; method may carry a query.
func (c *Client) send(ctx context.Context, model, method string, body []byte) (*http.Response, error) {
	if c.key == "" {
		return nil, ErrNotConfigured
	}
	u := c.base + "models/" + url.PathEscape(model) + ":" + method
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("gemini: %s", c.redact(err.Error()))
	}
	req.Header.Set("x-goog-api-key", c.key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, c.transportErr(ctx, err)
	}
	return resp, nil
}

// statusErr classifies a non-200 answer.
func (c *Client) statusErr(code int, data []byte) error {
	switch {
	case code == http.StatusTooManyRequests || QuotaMessage(string(data)):
		return fmt.Errorf("%w: %s%s", ErrQuota, quotaDetail(data), c.snippet(data))
	case code >= 500:
		return fmt.Errorf("%w: status %d: %s", ErrUnavailable, code, c.snippet(data))
	default:
		return &statusError{code: code, msg: c.snippet(data), body: strings.ToLower(c.redact(string(data)))}
	}
}

// quotaPhrase is how Google words an exhausted quota in an error message,
// whatever status the error comes with.
const quotaPhrase = "exceeded your current quota"

// QuotaMessage reports whether an error text says that the quota is
// exhausted ("You exceeded your current quota"). Only this wording counts:
// any other mention of "quota" does not.
func QuotaMessage(s string) bool { return strings.Contains(strings.ToLower(s), quotaPhrase) }

// quotaDetail names the exhausted quota of a 429 body and when to retry, as
// "<quotaId> limit <n>, retry in <delay>: ", or "" if the body does not say.
// The long message after it is cut, and these are what tell a per-minute
// limit from a per-day one.
func quotaDetail(data []byte) string {
	var body struct {
		Error struct {
			Details []struct {
				Violations []struct {
					QuotaID    string `json:"quotaId"`
					QuotaValue string `json:"quotaValue"`
				} `json:"violations"`
				RetryDelay string `json:"retryDelay"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &body) != nil {
		return ""
	}
	var parts []string
	for _, d := range body.Error.Details {
		for _, v := range d.Violations {
			if v.QuotaID != "" {
				parts = append(parts, v.QuotaID+" limit "+v.QuotaValue)
			}
		}
		if d.RetryDelay != "" {
			parts = append(parts, "retry in "+d.RetryDelay)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, ", ") + ": "
}

// statusError is an answer the API refused (4xx other than quota).
type statusError struct {
	code int
	msg  string // redacted, truncated
	body string // redacted, lower case, for modelMissing
}

func (e *statusError) Error() string { return fmt.Sprintf("gemini: status %d: %s", e.code, e.msg) }

// modelMissing reports whether err says the model does not exist or cannot
// do what was asked (404, or a 400 that says so).
func modelMissing(err error) bool {
	var se *statusError
	if !errors.As(err, &se) {
		return false
	}
	if se.code == http.StatusNotFound {
		return true
	}
	if se.code != http.StatusBadRequest {
		return false
	}
	for _, s := range []string{"not found", "not supported", "unsupported", "does not support"} {
		if strings.Contains(se.body, s) {
			return true
		}
	}
	return false
}

// transportErr classifies a failed request: the caller's own cancellation is
// reported as such, anything else (network, client timeout) as unavailable.
func (c *Client) transportErr(ctx context.Context, err error) error {
	if cerr := ctx.Err(); cerr != nil {
		return fmt.Errorf("gemini: request aborted: %w", cerr)
	}
	return fmt.Errorf("%w: %s", ErrUnavailable, c.redact(err.Error()))
}

func (c *Client) redact(s string) string {
	if c.key != "" {
		s = strings.ReplaceAll(s, c.key, "<key>")
	}
	return s
}

func (c *Client) snippet(b []byte) string {
	s := c.redact(strings.TrimSpace(string(b)))
	if len(s) > maxErrBody {
		s = s[:maxErrBody] + "..."
	}
	return s
}
