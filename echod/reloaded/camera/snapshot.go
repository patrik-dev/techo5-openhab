// Package camera shows a door station's picture: a snapshot over HTTP Digest first, then the live
// stream decoded by the image's ffmpeg, with snapshots as the fallback. The camera is only read.
package camera

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"image"
	"io"
	"net/http"
	neturl "net/url"
	"strings"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/fastjpeg"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

// snapshotPath is a Dahua station's still picture.
const snapshotPath = "/cgi-bin/snapshot.cgi?channel=1"

// maxSnapshot bounds the picture's size.
const maxSnapshot = 2 << 20

// snapshotTimeout bounds one snapshot, both requests together. A variable for the tests.
var snapshotTimeout = 3 * time.Second

var snapshotClient = &http.Client{
	// The station answers on the LAN; a redirect elsewhere is not followed.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// errUnauthorized is a refused login.
var errUnauthorized = errors.New("camera: login refused")

// Snapshot fetches the camera's still picture with HTTP Digest (RFC 7616: MD5 or SHA-256, qop=auth)
// and decodes it. It gives up after 3 s and refuses answers over 2 MiB. Errors carry no credentials.
func Snapshot(ctx context.Context, c config.Camera) (image.Image, error) {
	ctx, cancel := context.WithTimeout(ctx, snapshotTimeout)
	defer cancel()
	url := "http://" + c.Host + snapshotPath

	resp, err := get(ctx, url, "")
	if err != nil {
		return nil, err
	}
	// One answer to the challenge; one more only when the station says the nonce was stale (RFC 7616
	// 3.3), so a wrong password fails at once.
	for tries := 0; resp.StatusCode == http.StatusUnauthorized && tries < 2; tries++ {
		ch, ok := pickChallenge(resp.Header.Values("WWW-Authenticate"))
		discard(resp)
		if !ok {
			return nil, errors.New("camera: no usable Digest login offered")
		}
		if tries == 1 && !ch.stale {
			return nil, errUnauthorized
		}
		auth, err := ch.authorize(c.User, c.Password, http.MethodGet, snapshotPath)
		if err != nil {
			return nil, err
		}
		if resp, err = get(ctx, url, auth); err != nil {
			return nil, err
		}
	}
	defer discard(resp)
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, errUnauthorized
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("camera: snapshot answered %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxSnapshot+1))
	if err != nil {
		return nil, fmt.Errorf("camera: reading snapshot: %w", err)
	}
	if len(b) > maxSnapshot {
		return nil, fmt.Errorf("camera: snapshot too large (over %d bytes)", maxSnapshot)
	}
	img, err := fastjpeg.Decode(b)
	if err != nil {
		return nil, fmt.Errorf("camera: snapshot is no picture: %w", err)
	}
	return img, nil
}

func get(ctx context.Context, url, auth string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("camera: %w", err)
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := snapshotClient.Do(req)
	if err != nil {
		var ue *neturl.Error
		if errors.As(err, &ue) {
			err = ue.Err // without the URL
		}
		return nil, fmt.Errorf("camera: snapshot: %w", err)
	}
	return resp, nil
}

// discard reads a little of what is left and closes the body, so the connection can be reused.
func discard(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
}

// challenge is a Digest challenge from WWW-Authenticate.
type challenge struct {
	realm, nonce, opaque, algorithm string
	qop                             bool // qop=auth offered
	stale                           bool // the nonce was stale, the login itself was right
}

// pickChallenge picks the strongest Digest challenge offered, in any number of WWW-Authenticate
// headers each holding any number of challenges: SHA-256 before MD5. A Basic challenge is never
// answered: it would send the password in the clear.
func pickChallenge(headers []string) (challenge, bool) {
	var all []string
	for _, h := range headers {
		all = append(all, splitChallenges(h)...)
	}
	var best challenge
	found := false
	for _, h := range all {
		scheme, rest, _ := strings.Cut(strings.TrimSpace(h), " ")
		if !strings.EqualFold(scheme, "Digest") {
			continue
		}
		p := parseParams(rest)
		ch := challenge{realm: p["realm"], nonce: p["nonce"], opaque: p["opaque"], algorithm: p["algorithm"],
			stale: strings.EqualFold(p["stale"], "true")}
		if ch.algorithm == "" {
			ch.algorithm = "MD5"
		}
		if q, ok := p["qop"]; ok {
			for _, v := range strings.Split(q, ",") {
				if strings.TrimSpace(v) == "auth" {
					ch.qop = true
				}
			}
			if !ch.qop {
				continue // only auth-int, which we do not do
			}
		}
		if ch.nonce == "" || hasher(ch.algorithm) == nil {
			continue
		}
		if !found || rank(ch.algorithm) > rank(best.algorithm) {
			best, found = ch, true
		}
	}
	return best, found
}

// splitChallenges splits one WWW-Authenticate value into its challenges ("Basic realm=x, Digest
// realm=y, nonce=z" is two). Commas inside quoted strings do not split. A comma-separated part whose
// first word has no "=" starts a new challenge (that word is its scheme).
func splitChallenges(h string) []string {
	var parts []string
	start, quoted := 0, false
	for i := 0; i < len(h); i++ {
		switch h[i] {
		case '\\':
			if quoted {
				i++
			}
		case '"':
			quoted = !quoted
		case ',':
			if !quoted {
				parts = append(parts, h[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, h[start:])
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		first, _, _ := strings.Cut(p, " ")
		if !strings.Contains(first, "=") || len(out) == 0 {
			out = append(out, p)
			continue
		}
		out[len(out)-1] += ", " + p
	}
	return out
}

func rank(alg string) int {
	if strings.HasPrefix(strings.ToUpper(alg), "SHA-256") {
		return 2
	}
	return 1
}

func hasher(alg string) func() hash.Hash {
	switch strings.ToUpper(alg) {
	case "MD5", "MD5-SESS":
		return md5.New
	case "SHA-256", "SHA-256-SESS":
		return sha256.New
	}
	return nil
}

// authorize answers the challenge for a request of method on uri.
func (ch challenge) authorize(user, pass, method, uri string) (string, error) {
	h := hasher(ch.algorithm)
	sum := func(s string) string {
		x := h()
		x.Write([]byte(s))
		return hex.EncodeToString(x.Sum(nil))
	}
	var cb [16]byte
	if _, err := rand.Read(cb[:]); err != nil {
		return "", fmt.Errorf("camera: %w", err)
	}
	cnonce := hex.EncodeToString(cb[:])
	const nc = "00000001"
	ha1 := sum(user + ":" + ch.realm + ":" + pass)
	if strings.HasSuffix(strings.ToUpper(ch.algorithm), "-SESS") {
		ha1 = sum(ha1 + ":" + ch.nonce + ":" + cnonce)
	}
	ha2 := sum(method + ":" + uri)
	var response string
	if ch.qop {
		response = sum(ha1 + ":" + ch.nonce + ":" + nc + ":" + cnonce + ":auth:" + ha2)
	} else {
		response = sum(ha1 + ":" + ch.nonce + ":" + ha2) // RFC 2069
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, `Digest username=%s, realm=%s, nonce=%s, uri=%s, algorithm=%s, response=%s`,
		quote(user), quote(ch.realm), quote(ch.nonce), quote(uri), ch.algorithm, quote(response))
	if ch.qop {
		fmt.Fprintf(&b, `, qop=auth, nc=%s, cnonce=%s`, nc, quote(cnonce))
	}
	if ch.opaque != "" {
		fmt.Fprintf(&b, `, opaque=%s`, quote(ch.opaque))
	}
	return b.String(), nil
}

func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// parseParams reads auth-params: key=token or key="quoted string", separated by commas. Keys are
// lowercased.
func parseParams(s string) map[string]string {
	p := map[string]string{}
	for {
		s = strings.TrimLeft(s, " \t,")
		if s == "" {
			return p
		}
		eq := strings.IndexByte(s, '=')
		if eq < 0 {
			return p
		}
		key := strings.ToLower(strings.TrimSpace(s[:eq]))
		s = strings.TrimLeft(s[eq+1:], " \t")
		var val strings.Builder
		if strings.HasPrefix(s, `"`) {
			i := 1
			for ; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' && i+1 < len(s) {
					i++
				}
				val.WriteByte(s[i])
			}
			s = s[min(i+1, len(s)):]
		} else {
			end := strings.IndexByte(s, ',')
			if end < 0 {
				end = len(s)
			}
			val.WriteString(strings.TrimSpace(s[:end]))
			s = s[end:]
		}
		p[key] = val.String()
	}
}
