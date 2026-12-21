package radio

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/radiobrowser"
)

// Reasons a station cannot be played. errNotPublic, errNotAudio and errRefused are final: trying
// again would not help.
var (
	errNotPublic = errors.New("address not on the internet")
	errNotAudio  = errors.New("not an audio stream")
	errRefused   = errors.New("station refused the request")
	errRedirects = errors.New("too many redirects")
)

const (
	maxRedirects     = 5
	maxPlaylistDepth = 3
	maxPlaylistBytes = 64 << 10
	connectTimeout   = 10 * time.Second
)

// playlistReadLimit bounds reading one playlist's body (a .pls/.m3u or an HLS playlist): a server
// that sends it slowly does not hold the start, or the HLS feed, until the station is stopped.
var playlistReadLimit = 10 * time.Second

// errPlaylistSlow: a playlist's body did not arrive within playlistReadLimit.
var errPlaylistSlow = fmt.Errorf("radio: playlist too slow: %w", context.DeadlineExceeded)

// readPlaylist reads and closes resp's body, at most maxPlaylistBytes within playlistReadLimit. The
// request's context is the stream's and must not end, so the body is closed when time is up.
func readPlaylist(resp *http.Response) ([]byte, error) {
	t := time.AfterFunc(playlistReadLimit, func() { _ = resp.Body.Close() })
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxPlaylistBytes))
	if !t.Stop() {
		err = errPlaylistSlow
	}
	_ = resp.Body.Close()
	return data, err
}

// policy decides which addresses may be fetched. Station addresses are untrusted (anyone can add a
// station to Radio-Browser), and the daemon fetching them runs as root, so nothing in the home
// network, on the device or in carrier or VPN ranges is reached: not by name, not by address, not
// after a redirect and not through a playlist or an HLS segment. ffmpeg never gets an address.
type policy struct {
	url  func(raw string) bool   // the address as written
	addr func(a netip.Addr) bool // every address actually dialed
}

var defaultPolicy = policy{url: radiobrowser.Public, addr: radiobrowser.PublicAddr}

// defaultClient fetches streams under defaultPolicy.
var defaultClient = newClient(defaultPolicy)

// newClient returns a client that checks every redirect's address with pol.url and every address it
// dials, after name resolution, with pol.addr. It uses no proxy, and it reads a SHOUTcast "ICY 200 OK"
// answer as HTTP/1.0. It has no overall timeout (a stream has no end); connecting and the response
// headers are bounded.
func newClient(pol policy) *http.Client {
	d := &net.Dialer{
		Timeout:   connectTimeout,
		KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || pol.addr == nil || !pol.addr(ap.Addr()) {
				return errNotPublic
			}
			return nil
		},
	}
	tr := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := d.DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			return &icyConn{Conn: c}, nil
		},
		TLSHandshakeTimeout:   connectTimeout,
		ResponseHeaderTimeout: connectTimeout,
		DisableCompression:    true,
		MaxIdleConns:          2,
		IdleConnTimeout:       30 * time.Second,
	}
	return &http.Client{
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errRedirects
			}
			if pol.url == nil || !pol.url(req.URL.String()) {
				return errNotPublic
			}
			return nil
		},
	}
}

// icyConn reads a SHOUTcast v1 status line ("ICY 200 OK") as "HTTP/1.0 200 OK", which net/http
// understands. Only the very first bytes of a connection are looked at; TLS never starts with them.
type icyConn struct {
	net.Conn
	started bool
	pending []byte
	err     error
}

func (c *icyConn) Read(p []byte) (int, error) {
	if len(c.pending) > 0 {
		n := copy(p, c.pending)
		c.pending = c.pending[n:]
		if len(c.pending) == 0 && c.err != nil {
			return n, c.err
		}
		return n, nil
	}
	if c.err != nil {
		return 0, c.err
	}
	if c.started || len(p) == 0 {
		return c.Conn.Read(p)
	}
	c.started = true
	buf := make([]byte, max(len(p), 512))
	n, err := c.Conn.Read(buf)
	data := buf[:n]
	if bytes.HasPrefix(data, []byte("ICY ")) {
		data = append([]byte("HTTP/1.0"), data[3:]...)
	}
	m := copy(p, data)
	if m < len(data) {
		c.pending, c.err = data[m:], err
		return m, nil
	}
	return m, err
}

// input is what a station address led to: the bytes for ffmpeg's stdin, with their ICY interval
// (0: none, as for HLS).
type input struct {
	body    io.ReadCloser
	metaint int
}

// open follows the station's address (through playlists) to its stream.
func (s *source) open(ctx context.Context) (input, error) {
	u := s.st.URL
	for depth := 0; ; depth++ {
		if !s.pol.url(u) {
			return input{}, errNotPublic
		}
		if (depth == 0 && s.st.HLS) || isHLSURL(u) {
			return s.openHLS(ctx, u, nil, nil)
		}
		resp, err := s.get(ctx, u, true)
		if err != nil {
			return input{}, err
		}
		switch classify(resp) {
		case kindAudio:
			metaint, _ := strconv.Atoi(strings.TrimSpace(resp.Header.Get("icy-metaint")))
			return input{body: resp.Body, metaint: metaint}, nil
		case kindList:
			data, err := readPlaylist(resp)
			if err != nil {
				return input{}, err
			}
			if bytes.Contains(data, []byte("#EXT-X-")) {
				return s.openHLS(ctx, "", resp.Request.URL, data)
			}
			next := playlistEntry(string(data))
			if next == "" || depth >= maxPlaylistDepth {
				return input{}, errNotAudio
			}
			u = next
		default:
			resp.Body.Close()
			return input{}, errNotAudio
		}
	}
}

// get fetches u through the checked client, naming this daemon; icy asks for ICY titles.
func (s *source) get(ctx context.Context, u string, icy bool) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, errNotPublic // an address that does not parse is not one to fetch
	}
	req.Header.Set("User-Agent", UserAgent)
	if icy {
		req.Header.Set("Icy-MetaData", "1")
	}
	req.Header.Set("Accept", "*/*")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		code := resp.StatusCode
		if code >= 400 && code < 500 && code != http.StatusRequestTimeout && code != http.StatusTooManyRequests {
			return nil, fmt.Errorf("%w (%d)", errRefused, code)
		}
		return nil, fmt.Errorf("station answered %d", code)
	}
	return resp, nil
}

type kind int

const (
	kindAudio kind = iota
	kindList
	kindOther
)

var playlistTypes = map[string]bool{
	"audio/x-scpls": true, "audio/scpls": true, "application/pls+xml": true,
	"audio/x-mpegurl": true, "audio/mpegurl": true, "application/x-mpegurl": true,
	"application/vnd.apple.mpegurl": true,
}

// classify tells audio from a playlist and from anything else (a web page, an error document).
func classify(resp *http.Response) kind {
	ct, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	ct = strings.ToLower(ct)
	if playlistTypes[ct] {
		return kindList
	}
	switch strings.ToLower(path.Ext(resp.Request.URL.Path)) {
	case ".pls", ".m3u", ".m3u8":
		if !strings.HasPrefix(ct, "audio/") {
			return kindList
		}
	}
	if strings.HasPrefix(ct, "text/") || strings.HasSuffix(ct, "html") || strings.HasSuffix(ct, "xml") ||
		strings.HasSuffix(ct, "json") || strings.HasPrefix(ct, "image/") {
		return kindOther
	}
	return kindAudio
}

// playlistEntry is the first http or https address of a PLS or M3U playlist.
func playlistEntry(list string) string {
	for _, line := range strings.Split(list, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok && strings.HasPrefix(strings.ToLower(k), "file") {
			line = strings.TrimSpace(v)
		}
		l := strings.ToLower(line)
		if strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://") {
			return line
		}
	}
	return ""
}

// final is whether trying again cannot help.
func final(err error) bool {
	for _, e := range []error{errNotPublic, errNotAudio, errRefused, errRedirects, errNoDecoder, errUnsupportedHLS, errOutput} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// why is an error as it may be logged or returned: a fixed phrase for the network's errors, which
// name hosts and addresses, and redacted text for the rest (our own, and the decoder's).
func why(err error) string {
	for _, e := range []error{errNotPublic, errNotAudio, errRefused, errRedirects, errNoDecoder, errUnsupportedHLS, errOutput} {
		if errors.Is(err, e) {
			var ue *url.Error
			if errors.As(err, &ue) {
				return e.Error() // without the address url.Error puts in front
			}
			return redact(err.Error())
		}
	}
	var dnsErr *net.DNSError
	var opErr *net.OpError
	var netErr net.Error
	var ue *url.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()):
		return "timed out"
	case errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
		return "stream ended"
	case errors.As(err, &dnsErr):
		return "name not resolved"
	case errors.As(err, &opErr):
		return "connection failed"
	case errors.As(err, &ue):
		return "request failed"
	}
	return redact(err.Error())
}
