// Package recv supervises the receiver programs (avahi, shairport-sync, nqptp, ...): their
// start as the receiver user, restart with back-off, stop, log lines, leftovers.
//
// Herkunft: TECHO5 feature/streaming/proc.go, avahi.go, Stand fefb1019.
package recv

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Supervision (TECHO5 proc.go): restart after 2 s, doubling to a minute for a program that keeps
// stopping at once; one that ran RanLong starts again after 2 s. Stopping: SIGTERM, KILL after TermWait.
const (
	RestartFirst = 2 * time.Second
	RestartMost  = time.Minute
	RanLong      = 30 * time.Second
	TermWait     = 3 * time.Second
)

// ErrExited is how a program that stopped without an error is reported.
var ErrExited = errors.New("beendet")

// ReceiverUser is who the receivers run as (TECHO5 proc.go receiverUser): a user that owns nothing and
// can only reach the network (group inet).
const ReceiverUser = "streaming"

// Spec is a program to start.
type Spec struct {
	Name, Path     string
	Args, Env      []string  // Env is added to the environment
	Stdout, Stderr io.Writer // nil: discarded
	Receiver       bool      // run as the receiver user (streaming), not root
	// AmbientCaps are capabilities kept for the program across the change of user; only with Receiver.
	AmbientCaps []uintptr
}

func (sp Spec) validate() error {
	if len(sp.AmbientCaps) > 0 && !sp.Receiver {
		return errors.New("AmbientCaps nur zusammen mit Receiver")
	}
	return nil
}

// Start starts sp (Linux only): in its own process group, killed if the daemon dies; with Receiver as
// the receiver user (and AmbientCaps), with the daemon's environment less the owner's own CA (lib/ownca).
func Start(sp Spec) (Process, error) {
	if err := sp.validate(); err != nil {
		return nil, err
	}
	return platformStart(sp)
}

// Process is a started program.
type Process interface {
	Terminate() error        // SIGTERM
	Kill() error             // SIGKILL
	Exited() <-chan struct{} // closed once it has been waited for
	Err() error              // how it ended; valid after Exited
}

// Supervisor starts and restarts programs. The zero value starts real programs on the real clock; the
// fields are replaced in tests.
type Supervisor struct {
	Start func(Spec) (Process, error)          // nil: Start
	After func(time.Duration) <-chan time.Time // nil: time.After
	Now   func() time.Time                     // nil: time.Now; how long a run lasted
}

func (s Supervisor) start(sp Spec) (Process, error) {
	if s.Start != nil {
		return s.Start(sp)
	}
	return Start(sp)
}

func (s Supervisor) after(d time.Duration) <-chan time.Time {
	if s.After != nil {
		return s.After(d)
	}
	return time.After(d)
}

func (s Supervisor) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Run runs sp until ctx ends, starting it again whenever it stops (or fails to start). onExit, if set,
// is called with how each run ended (a start failure, or the program's error, ErrExited if none) before
// the wait; it is not called for the stop at ctx's end.
func (s Supervisor) Run(ctx context.Context, sp Spec, onExit func(error)) {
	s.loop(ctx, sp, 0, onExit)
}

// RunTries is Run, but gives up once sp has stopped within RanLong of its start tries times in a row,
// and says whether it did (TECHO5 superviseTries). A run that lasted longer starts the count over.
func (s Supervisor) RunTries(ctx context.Context, sp Spec, tries int) (failedFast bool) {
	return s.loop(ctx, sp, tries, nil)
}

func (s Supervisor) loop(ctx context.Context, sp Spec, tries int, onExit func(error)) bool {
	var wait time.Duration
	quick := 0
	for ctx.Err() == nil {
		begin := s.now()
		p, err := s.start(sp)
		if err == nil {
			select {
			case <-ctx.Done():
				s.stop(p)
				return false
			case <-p.Exited():
				if err = p.Err(); err == nil {
					err = ErrExited
				}
			}
		}
		if ctx.Err() != nil {
			return false
		}
		ran := s.now().Sub(begin)
		if onExit != nil {
			onExit(err)
		}
		if ran > RanLong {
			wait, quick = RestartFirst, 0
		} else {
			wait, quick = min(max(wait, RestartFirst/2)*2, RestartMost), quick+1
		}
		if tries > 0 && quick >= tries {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-s.after(wait):
		}
	}
	return false
}

// stop ends p: SIGTERM, after TermWait SIGKILL, then waits until it has been reaped.
func (s Supervisor) stop(p Process) {
	_ = p.Terminate()
	select {
	case <-p.Exited():
	case <-s.after(TermWait):
		_ = p.Kill()
		<-p.Exited()
	}
}

// LogLines is a program's stderr in the daemon's log, a line at a time (trimmed from TECHO5 proc.go
// logLines): the lines keep says to keep (nil: Worth), each once in keptEvery and at most keptPerMinute a
// minute, IDs and quoted names removed (Scrub). prefix starts the log message.
func LogLines(prefix string, keep func(string) bool) io.Writer {
	if keep == nil {
		keep = Worth
	}
	return &logLines{prefix: prefix, keep: keep}
}

type logLines struct {
	prefix string
	keep   func(string) bool

	mu     sync.Mutex
	part   []byte
	seen   map[string]time.Time
	minute time.Time
	logged int
}

const (
	keptEvery     = 30 * time.Second
	keptPerMinute = 20
)

func (l *logLines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.part = append(l.part, p...)
	for {
		i := bytes.IndexByte(l.part, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimRight(string(l.part[:i]), "\r")
		l.part = l.part[i+1:]
		if line != "" && l.keep(line) {
			l.log(line, time.Now())
		}
	}
	if len(l.part) > 4096 {
		l.part = l.part[:0]
	}
	return len(p), nil
}

func (l *logLines) log(line string, now time.Time) {
	key := digitsRE.ReplaceAllString(stampRE.ReplaceAllString(line, ""), "#")
	if at, ok := l.seen[key]; ok && now.Sub(at) < keptEvery {
		return
	}
	if l.seen == nil || len(l.seen) > 64 {
		l.seen = map[string]time.Time{}
	}
	l.seen[key] = now
	if l.minute.IsZero() || now.Sub(l.minute) >= time.Minute {
		l.minute, l.logged = now, 0
	}
	if l.logged >= keptPerMinute {
		return
	}
	l.logged++
	slog.Warn(l.prefix+": program says", "line", Scrub(line))
}

// Worth keeps warnings, errors and start failures; the rest (which may name the account) is dropped.
func Worth(line string) bool {
	return ContainsAny(line, " WARN ", " ERROR ", "panicked", "error:", "Usage:")
}

var (
	stampRE  = regexp.MustCompile(`^(?:\[[^\]]*\]\s*)+`)
	digitsRE = regexp.MustCompile(`[0-9]+`)
	// Hex IDs (device and session IDs), and anything quoted (user names).
	hexRE   = regexp.MustCompile(`\b(?:0x)?[0-9A-Fa-f]{12,}\b`)
	quoteRE = regexp.MustCompile(`"[^"]*"|'[^']*'`)
)

// Scrub removes hex IDs and quoted strings from s and cuts it to 300 bytes.
func Scrub(s string) string {
	s = quoteRE.ReplaceAllString(s, `"…"`)
	s = hexRE.ReplaceAllStringFunc(s, func(w string) string {
		if strings.ContainsAny(w, "0123456789") {
			return "<id>"
		}
		return w
	})
	if len(s) > 300 {
		s = strings.ToValidUTF8(s[:300], "") + "…"
	}
	return s
}

// ContainsAny is whether s contains any of subs.
func ContainsAny(s string, subs ...string) bool {
	for _, x := range subs {
		if strings.Contains(s, x) {
			return true
		}
	}
	return false
}
