package camera

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

const (
	testUser  = "viewer"
	testPass  = "s3cr3t-P@ss word"
	testRealm = "Login to door"
	testNonce = "dcd98b7102dd2f0e8b11d0f600bfb0c093"
)

func doorJPEG(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/door.jpg")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// digestServer answers snapshot.cgi like a Dahua station: 401 with a Digest challenge, then the
// picture for a correct response. It checks the response itself, independent of the client's code.
func digestServer(t *testing.T, algorithm string, body []byte) (*httptest.Server, *atomic.Int32) {
	return digestServerWith(t, serverOpts{algorithm: algorithm}, body)
}

type serverOpts struct {
	algorithm string
	oneLine   bool // Basic and Digest challenges in one WWW-Authenticate line
	stale     bool // the first correct answer gets 401 stale=true with a fresh nonce
}

const staleNonce = "0000fresh0000nonce"

func digestServerWith(t *testing.T, o serverOpts, body []byte) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	var mu sync.Mutex
	nonce := testNonce
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/cgi-bin/snapshot.cgi" || r.URL.RawQuery != "channel=1" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		mu.Lock()
		cur := nonce
		ok := checkDigest(r.Header.Get("Authorization"), o.algorithm, r.URL.RequestURI(), cur)
		stale := ok && o.stale && cur == testNonce
		if stale {
			nonce = staleNonce
			cur = nonce
		}
		mu.Unlock()
		if !ok || stale {
			digest := `Digest realm="` + testRealm + `", qop="auth", nonce="` + cur + `", opaque="5ccc069c403ebaf9f0171e9517f40e41", algorithm=` + o.algorithm
			if stale {
				digest += `, stale=true`
			}
			if o.oneLine {
				w.Header().Set("WWW-Authenticate", `Basic realm="`+testRealm+`", `+digest)
			} else {
				w.Header().Add("WWW-Authenticate", `Basic realm="`+testRealm+`"`)
				w.Header().Add("WWW-Authenticate", digest)
			}
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// authParam is the test's own reading of an Authorization header's parameters, kept apart from the
// code under test: key="value" or key=value.
var authParam = regexp.MustCompile(`(\w+)=(?:"([^"]*)"|([^,\s]+))`)

func checkDigest(auth, algorithm, uri, nonce string) bool {
	if !strings.HasPrefix(auth, "Digest ") {
		return false
	}
	p := map[string]string{}
	for _, m := range authParam.FindAllStringSubmatch(strings.TrimPrefix(auth, "Digest "), -1) {
		p[m[1]] = m[2] + m[3]
	}
	var h func() hash.Hash
	switch algorithm {
	case "MD5":
		h = md5.New
	case "SHA-256":
		h = sha256.New
	default:
		return false
	}
	sum := func(s string) string {
		x := h()
		x.Write([]byte(s))
		return hex.EncodeToString(x.Sum(nil))
	}
	if p["username"] != testUser || p["realm"] != testRealm || p["nonce"] != nonce || p["uri"] != uri ||
		p["qop"] != "auth" || p["nc"] == "" || p["cnonce"] == "" || p["algorithm"] != algorithm ||
		p["opaque"] != "5ccc069c403ebaf9f0171e9517f40e41" {
		return false
	}
	ha1 := sum(testUser + ":" + testRealm + ":" + testPass)
	ha2 := sum("GET:" + uri)
	want := sum(ha1 + ":" + nonce + ":" + p["nc"] + ":" + p["cnonce"] + ":auth:" + ha2)
	return p["response"] == want
}

func TestSnapshotChallengesInOneLine(t *testing.T) {
	srv, calls := digestServerWith(t, serverOpts{algorithm: "MD5", oneLine: true}, doorJPEG(t))
	if _, err := Snapshot(context.Background(), camFor(srv, testPass)); err != nil {
		t.Fatalf("Snapshot with Basic and Digest in one header line: %v", err)
	}
	if n := calls.Load(); n != 2 {
		t.Fatalf("server saw %d requests, want 2", n)
	}
}

func TestSnapshotStaleNonceRetried(t *testing.T) {
	srv, calls := digestServerWith(t, serverOpts{algorithm: "SHA-256", stale: true}, doorJPEG(t))
	if _, err := Snapshot(context.Background(), camFor(srv, testPass)); err != nil {
		t.Fatalf("Snapshot after a stale nonce: %v", err)
	}
	if n := calls.Load(); n != 3 {
		t.Fatalf("server saw %d requests, want 3 (challenge, stale, answer)", n)
	}
}

func TestSplitChallenges(t *testing.T) {
	got := splitChallenges(`Basic realm="a, b", Digest realm="x", qop="auth,auth-int", nonce=n1, Bearer`)
	want := []string{`Basic realm="a, b"`, `Digest realm="x", qop="auth,auth-int", nonce=n1`, `Bearer`}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func camFor(srv *httptest.Server, pass string) config.Camera {
	return config.Camera{
		Host:     strings.TrimPrefix(srv.URL, "http://"),
		User:     testUser,
		Password: pass,
		Stream:   config.StreamMain,
	}
}

func TestSnapshotDigest(t *testing.T) {
	for _, alg := range []string{"MD5", "SHA-256"} {
		t.Run(alg, func(t *testing.T) {
			srv, calls := digestServer(t, alg, doorJPEG(t))
			img, err := Snapshot(context.Background(), camFor(srv, testPass))
			if err != nil {
				t.Fatalf("Snapshot: %v", err)
			}
			if b := img.Bounds(); b.Dx() != 64 || b.Dy() != 36 {
				t.Fatalf("picture is %v, want 64x36", b)
			}
			if n := calls.Load(); n != 2 {
				t.Fatalf("server saw %d requests, want 2 (challenge, then answer)", n)
			}
		})
	}
}

func TestSnapshotWrongPasswordFailsFast(t *testing.T) {
	srv, calls := digestServer(t, "MD5", doorJPEG(t))
	start := time.Now()
	_, err := Snapshot(context.Background(), camFor(srv, "wrong"))
	if err == nil {
		t.Fatal("Snapshot with a wrong password succeeded")
	}
	if d := time.Since(start); d >= 3*time.Second {
		t.Fatalf("took %v, want < 3 s", d)
	}
	if n := calls.Load(); n != 2 {
		t.Fatalf("server saw %d requests, want 2 (no retry loop)", n)
	}
	if strings.Contains(err.Error(), "wrong") {
		t.Fatalf("error carries the password: %v", err)
	}
}

func TestSnapshotTooLarge(t *testing.T) {
	big := append(doorJPEG(t), bytes.Repeat([]byte{0}, 2<<20)...)
	srv, _ := digestServer(t, "MD5", big)
	if _, err := Snapshot(context.Background(), camFor(srv, testPass)); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("Snapshot of a %d-byte answer: err = %v, want too large", len(big), err)
	}
}

func TestSnapshotTimeout(t *testing.T) {
	old := snapshotTimeout
	snapshotTimeout = 200 * time.Millisecond
	t.Cleanup(func() { snapshotTimeout = old })
	stall := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-stall:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(stall); srv.Close() })
	start := time.Now()
	if _, err := Snapshot(context.Background(), camFor(srv, testPass)); err == nil {
		t.Fatal("Snapshot from a server that never answers succeeded")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("took %v, want about the timeout", d)
	}
}

func TestSnapshotNoDigestOffered(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	if _, err := Snapshot(context.Background(), camFor(srv, testPass)); err == nil {
		t.Fatal("Snapshot accepted a Basic-only challenge (the password must not go out in the clear)")
	}
}

func TestParseParams(t *testing.T) {
	p := parseParams(`realm="a, b", qop="auth,auth-int", nonce=xyz, opaque="q\"x"`)
	want := map[string]string{"realm": "a, b", "qop": "auth,auth-int", "nonce": "xyz", "opaque": `q"x`}
	for k, v := range want {
		if p[k] != v {
			t.Errorf("%s = %q, want %q", k, p[k], v)
		}
	}
}
