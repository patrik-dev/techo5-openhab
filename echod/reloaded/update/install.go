package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/boot"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

const (
	loadWithin  = 30 * time.Minute // the whole program over a slow line
	stallWithin = time.Minute      // without a single byte
	runWithin   = 30 * time.Second // each check by the new program
	programMax  = 128 << 20
	spare       = 1 << 20 // left free for logs and settings
)

// The phases of a State.
const (
	Loading    = "load"
	Checking   = "check"
	Restarting = "restart"
)

// What can go wrong, for the page.
const (
	msgBusy     = "Es läuft schon ein Update."
	msgAlone    = "Dieses Gerät kann sich nicht selbst aktualisieren, weil reloaded nicht mit dem Installer eingerichtet ist."
	msgUnknown  = "GitHub ist gerade nicht erreichbar. Bitte später noch einmal versuchen."
	msgNothing  = "Diese Version ist schon installiert oder noch nicht veröffentlicht."
	msgTrial    = "Das letzte Update wird noch beobachtet. Bitte in 10 Minuten noch einmal versuchen."
	msgLoad     = "Das Laden ist abgebrochen. Es wurde nichts geändert."
	msgSum      = "Die geladene Datei ist beschädigt (Prüfsumme). Es wurde nichts geändert."
	msgSpace    = "Auf dem Gerät ist zu wenig Platz frei. Es wurde nichts geändert."
	msgTECHO5   = "Die neue Version ist mit dem TECHO5 auf diesem Gerät nicht getestet. Es wurde nichts geändert."
	msgRefuses  = "Die neue Version startet auf diesem Gerät nicht. Es wurde nichts geändert."
	msgNotSaved = "Das Update ließ sich nicht speichern. Es wurde nichts geändert."
	msgUndone   = "Das letzte Update lief nicht stabil. Die vorige Version ist wieder da."
	msgPeer     = "Ein anderes Gerät hat nicht geantwortet. Die übrigen wurden nicht aktualisiert."
	msgPeerFail = "Das Update eines anderen Geräts ist fehlgeschlagen. Die übrigen wurden nicht aktualisiert."
)

// State is how an update of this device stands. Error is a German text to be translated.
type State struct {
	Phase  string `json:"phase"`
	Target string `json:"target,omitempty"`
	Done   int64  `json:"done,omitempty"`
	Total  int64  `json:"total,omitempty"`
	Error  string `json:"error,omitempty"`
}

// Installer puts a published version on this device: it downloads and checks the program, and the boot
// supervisor puts it in place (boot/trial.go).
type Installer struct {
	Checker *Checker
	Dir     string // the supervisor's state directory
	Asset   string // this device's program in a release
	Compat  string // and its list of tested TECHO5 versions
	TECHO5  func() (string, error)
	Config  string // the configuration the new program must accept
	Restart func() // ends reloaded once nothing speaks

	Supervised bool

	client *http.Client
	run    func(ctx context.Context, bin string, args ...string) (int, string, error)
	free   func(dir string) (uint64, error)

	mu    sync.Mutex
	state State
	busy  bool

	house
}

// Init fills in what is left open and removes what a broken download left behind.
func (in *Installer) Init() *Installer {
	in.client = &http.Client{CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 5 || r.URL.Scheme != "https" {
			return errors.New("update: redirect refused")
		}
		return nil
	}}
	in.run, in.free = runProgram, freeSpace
	if t := boot.ReadTrial(in.Dir); t.Phase != boot.Staged {
		_ = os.Remove(in.file())
		if t.Phase == boot.Undone {
			in.state = State{Target: t.To, Error: msgUndone}
		}
	}
	return in
}

func (in *Installer) file() string { return filepath.Join(in.Dir, boot.NewFile) }

func (in *Installer) State() State {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.state
}

func (in *Installer) set(f func(*State)) {
	in.mu.Lock()
	defer in.mu.Unlock()
	f(&in.state)
}

// Start begins the update to the newest version; tag, if given, must be that. What stands is told by State.
func (in *Installer) Start(ctx context.Context, tag string) error {
	in.hmu.Lock()
	in.herr = "" // of an earlier update of all
	in.hmu.Unlock()
	return in.start(ctx, tag)
}

func (in *Installer) start(ctx context.Context, tag string) (err error) {
	if !in.Supervised {
		return errors.New(msgAlone)
	}
	in.mu.Lock()
	if in.busy {
		in.mu.Unlock()
		return errors.New(msgBusy)
	}
	in.busy = true
	in.mu.Unlock()
	defer func() {
		if err != nil {
			in.mu.Lock()
			in.busy = false
			in.mu.Unlock()
		}
	}()
	if boot.ReadTrial(in.Dir).Phase == boot.OnTrial {
		return errors.New(msgTrial) // the program before is still needed
	}
	info, lerr := in.Checker.Look(ctx)
	if lerr != nil {
		slog.Warn("update: newest version not known", "err", lerr)
		return errors.New(msgUnknown)
	}
	if !Fits(info.Latest, info.Current) || tag != "" && tag != info.Latest {
		return errors.New(msgNothing)
	}
	if err := boot.ClearTrial(in.Dir); err != nil {
		slog.Warn("update: old state not removed", "err", err)
		return errors.New(msgNotSaved)
	}
	in.set(func(s *State) { *s = State{Phase: Loading, Target: info.Latest} })
	slog.Info("update: starts", "from", info.Current, "to", info.Latest)
	safego.Go("update", func() {
		msg := msgNotSaved // a panic below
		defer func() {
			if msg == "" {
				return // it stays busy until the process ends
			}
			_ = os.Remove(in.file())
			in.mu.Lock()
			in.busy, in.state = false, State{Target: info.Latest, Error: msg}
			in.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), loadWithin)
		defer cancel()
		var err error
		if msg, err = in.install(ctx, info.Current, info.Latest); msg != "" {
			slog.Error("update: failed", "to", info.Latest, "why", msg, "err", err)
		}
	})
	return nil
}

// install does the work and answers what went wrong ("": nothing, reloaded is about to end).
func (in *Installer) install(ctx context.Context, from, to string) (msg string, err error) {
	sums, err := in.small(ctx, to, "SHA256SUMS")
	if err != nil {
		return msgLoad, err
	}
	want := parseSums(sums)
	if want[in.Asset] == "" || want[in.Compat] == "" {
		return msgLoad, errors.New("not in SHA256SUMS")
	}
	// TECHO5 first: a program that does not fit is not downloaded.
	list, err := in.small(ctx, to, in.Compat)
	if err != nil {
		return msgLoad, err
	}
	if h := sha256.Sum256(list); hex.EncodeToString(h[:]) != want[in.Compat] {
		return msgSum, errors.New(in.Compat)
	}
	var c struct {
		TECHO5 []string `json:"techo5"`
	}
	if err := json.Unmarshal(list, &c); err != nil {
		return msgLoad, err
	}
	if v, err := in.TECHO5(); err != nil || !slices.Contains(c.TECHO5, v) {
		return msgTECHO5, fmt.Errorf("%q: %v", v, err)
	}
	if msg, err := in.load(ctx, to, want[in.Asset]); err != nil {
		return msg, err
	}
	in.set(func(s *State) { s.Phase = Checking })
	if msg, err := in.try(ctx, to); err != nil {
		return msg, err
	}
	if err := boot.Stage(in.Dir, from, to); err != nil {
		return msgNotSaved, err
	}
	in.set(func(s *State) { s.Phase = Restarting })
	slog.Info("update: checked, reloaded ends for it", "to", to)
	in.Restart()
	return "", nil
}

// get asks for a file of the release.
func (in *Installer) get(ctx context.Context, tag, name string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releases+"/download/"+tag+"/"+name, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "techo-reloaded")
	resp, err := in.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("%s: status %d", name, resp.StatusCode)
	}
	return resp, nil
}

func (in *Installer) small(ctx context.Context, tag, name string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, stallWithin)
	defer cancel()
	resp, err := in.get(ctx, tag, name)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, 64<<10))
}

// load writes the program to NewFile, checked against sum.
func (in *Installer) load(ctx context.Context, tag, sum string) (msg string, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stall := time.AfterFunc(stallWithin, cancel)
	defer stall.Stop()
	resp, err := in.get(ctx, tag, in.Asset)
	if err != nil {
		return msgLoad, err
	}
	defer resp.Body.Close()
	size := resp.ContentLength
	if size <= 0 || size > programMax {
		return msgLoad, fmt.Errorf("size %d", size)
	}
	if free, err := in.free(in.Dir); err != nil || free < uint64(size)+spare {
		return msgSpace, fmt.Errorf("%d bytes free of %d: %v", free, size+spare, err)
	}
	in.set(func(s *State) { s.Total = size })
	f, err := os.OpenFile(in.file(), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o700)
	if err != nil {
		return msgNotSaved, err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 128<<10)
	var done int64
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			stall.Reset(stallWithin)
			h.Write(buf[:n])
			if _, err := f.Write(buf[:n]); err != nil {
				if errors.Is(err, syscall.ENOSPC) {
					return msgSpace, err
				}
				return msgNotSaved, err
			}
			done += int64(n)
			in.set(func(s *State) { s.Done = done })
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return msgLoad, rerr
		}
	}
	if hex.EncodeToString(h.Sum(nil)) != sum {
		return msgSum, errors.New(in.Asset)
	}
	if err := f.Sync(); err != nil {
		return msgNotSaved, err
	}
	return "", f.Close()
}

// try has the new program itself say that it is the right one and would start here: the installer's checks.
func (in *Installer) try(ctx context.Context, tag string) (msg string, err error) {
	ask := func(want string, args ...string) error {
		ctx, cancel := context.WithTimeout(ctx, runWithin)
		defer cancel()
		code, out, err := in.run(ctx, in.file(), args...)
		if err != nil || code != 0 || want != "" && strings.TrimSpace(out) != want {
			return fmt.Errorf("%s: code %d, %q, %w", args[0], code, out, errors.Join(err, errors.New("refused")))
		}
		return nil
	}
	if err := ask(tag, "-version"); err != nil {
		return msgRefuses, err
	}
	if err := ask("", "-compat-check"); err != nil {
		return msgTECHO5, err
	}
	for _, args := range [][]string{{"-preflight", "-ignore-boots"}, {"-ssh-check"}, {"-check-config", in.Config}} {
		if err := ask("", args...); err != nil {
			return msgRefuses, err
		}
	}
	return "", nil
}

// parseSums reads what sha256sum writes.
func parseSums(b []byte) map[string]string {
	m := map[string]string{}
	for l := range strings.Lines(string(b)) {
		if f := strings.Fields(l); len(f) == 2 && len(f[0]) == 64 {
			m[strings.TrimPrefix(f[1], "*")] = strings.ToLower(f[0])
		}
	}
	return m
}

func runProgram(ctx context.Context, bin string, args ...string) (int, string, error) {
	out, err := exec.CommandContext(ctx, bin, args...).Output()
	if len(out) > 500 {
		out = out[:500]
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), string(out), nil
	}
	return 0, string(out), err
}
