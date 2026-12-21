package radio

import (
	"bytes"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// ffmpegPath is the image's decoder (32-bit build; cronos runs a 32-bit kernel).
const ffmpegPath = "/usr/local/bin/techo5-ffmpeg"

// shellPath starts the decoder (wrap).
const shellPath = "/bin/sh"

// wrapScript lowers the shell's own address-space limit and niceness and then execs the decoder,
// which reaches it as "$0" "$@": its arguments (a station address among them) are never script text.
const wrapScript = `ulimit -v 262144; exec nice -n 5 "$0" "$@"`

// The output: 48 kHz stereo s16, read in 20 ms blocks.
const (
	sampleRate  = 48000
	channels    = 2
	blockFrames = sampleRate / 50
	blockBytes  = blockFrames * channels * 2
)

// defaultTermWait is how long the decoder has to end after SIGTERM before it is killed (P3-R6).
const defaultTermWait = 2 * time.Second

// ffmpegArgs decodes what Go writes to stdin (format probed: MP3, AAC/ADTS, MPEG-TS) to raw 48 kHz
// stereo s16 on stdout. ffmpeg never gets an address and may open nothing but its pipes; it says only
// errors.
func ffmpegArgs() []string {
	return []string{"-hide_banner", "-nostats", "-loglevel", "error", "-protocol_whitelist", "pipe",
		"-i", "pipe:0", "-vn", "-ac", "2", "-ar", "48000", "-f", "s16le", "pipe:1"}
}

// wrap runs path with args through the shell that limits it.
func wrap(path string, args []string) (string, []string) {
	return shellPath, append([]string{"-c", wrapScript, path}, args...)
}

// process is a started decoder.
type process interface {
	Terminate() error        // SIGTERM to its process group
	Kill() error             // SIGKILL to its process group
	Exited() <-chan struct{} // closed once it has been waited for
}

// decoder is a running ffmpeg: stdin takes the stream, stdout gives PCM, errs returns the last line it wrote on stderr (not yet redacted).
type decoder struct {
	stdin  io.WriteCloser
	stdout io.ReadCloser
	p      process
	errs   func() string
}

// starter starts the decoder with args and pipes on its stdin and stdout.
type starter func(args []string) (*decoder, error)

// stop ends the decoder: SIGTERM, after wait SIGKILL, then waits until it has been reaped.
func (d *decoder) stop(wait time.Duration) {
	_ = d.p.Terminate()
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-d.p.Exited():
	case <-t.C:
		_ = d.p.Kill()
		<-d.p.Exited()
	}
}

// urlPattern matches any URL, which may carry a token in its query or a login.
var urlPattern = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://\S+`)

// maxWhy bounds a logged reason; it is cut only after redaction.
const maxWhy = 300

// redact takes every URL out of s and bounds its length. Everything the radio logs or returns about
// a stream goes through it.
func redact(s string) string {
	s = urlPattern.ReplaceAllString(s, "[url]")
	if len(s) > maxWhy {
		n := maxWhy
		for n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		s = s[:n] + "..."
	}
	return s
}

// maxLine bounds what is kept of the decoder's stderr.
const maxLine = 4096

// lastLine keeps the last non-empty line the decoder wrote on stderr. A line may arrive in several
// writes; it counts once its newline has come (or, at the end, as it stands).
type lastLine struct {
	mu      sync.Mutex
	line    string
	partial []byte
}

func (l *lastLine) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	data := append(l.partial, p...)
	for {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			break
		}
		if s := strings.TrimSpace(string(data[:i])); s != "" {
			l.line = s[:min(len(s), maxLine)]
		}
		data = data[i+1:]
	}
	if len(data) > maxLine {
		data = data[:maxLine]
	}
	l.partial = append([]byte(nil), data...)
	return len(p), nil
}

// last is the last complete line, or an unfinished one written after it. Not yet redacted.
func (l *lastLine) last() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if s := strings.TrimSpace(string(l.partial)); s != "" {
		return s
	}
	return l.line
}
