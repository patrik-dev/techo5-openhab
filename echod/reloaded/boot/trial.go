package boot

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
)

// An update made by the device itself (package update) is on trial until it has run for 10 minutes: the
// program before it is kept, and the supervisor puts it back when the new one keeps ending. What stands
// is in update.json, so a power cut or a reboot in between changes nothing.
const (
	trialFile = "update.json"
	oldFile   = "reloaded.old"
	// NewFile is where a checked program waits for the supervisor. Not reloaded.new: that is the installer's.
	NewFile = "reloaded.update"

	trialCrashes = 3 // within crashWindow: less than crashLimit, for there is a program to go back to
	trialStarts  = 3 // starts of the supervisor (boots) without 10 minutes in between
)

// The phases of a Trial.
const (
	Staged  = "staged" // NewFile is checked and waits for reloaded to end
	OnTrial = "trial"  // it runs; oldFile is the one before
	Undone  = "undone" // it did not run well: the one before is back
)

// Trial is an update between its download and its first 10 minutes, or one that was undone.
type Trial struct {
	Phase  string `json:"phase"`
	From   string `json:"from"`
	To     string `json:"to"`
	Starts int    `json:"starts,omitempty"`
}

// ErrAgain is what Supervise returns after it changed the program: the caller replaces the process with
// a fresh supervisor from it. The hold stays.
var ErrAgain = errors.New("the program was changed")

// ReadTrial is the update kept in stateDir; without one, or an unreadable one, its Phase is "".
func ReadTrial(stateDir string) Trial {
	var t Trial
	b, err := os.ReadFile(filepath.Join(stateDir, trialFile))
	if err != nil || json.Unmarshal(b, &t) != nil {
		return Trial{}
	}
	return t
}

// Stage hands NewFile in stateDir over to the supervisor, which puts it in place once reloaded ends.
func Stage(stateDir, from, to string) error {
	return writeTrial(stateDir, Trial{Phase: Staged, From: from, To: to})
}

// ClearTrial forgets an undone update (or one that is only staged).
func ClearTrial(stateDir string) error {
	if err := os.Remove(filepath.Join(stateDir, trialFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func writeTrial(stateDir string, t Trial) error {
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(stateDir, trialFile), string(b)+"\n")
}

// activate puts the staged program in place and keeps the one before. At no moment is there no program:
// the old one gets a second name, then the new one takes the first.
func activate(o Options, t Trial) error {
	next, old := filepath.Join(o.StateDir, NewFile), filepath.Join(o.StateDir, oldFile)
	err := func() error {
		if _, err := os.Stat(next); err != nil {
			return err
		}
		if err := os.Remove(old); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.Link(o.Bin, old); err != nil {
			return err
		}
		t.Phase, t.Starts = OnTrial, 0
		if err := writeTrial(o.StateDir, t); err != nil {
			return err
		}
		return os.Rename(next, o.Bin)
	}()
	if err != nil {
		slog.Error("Aufpasser: Update nicht eingesetzt, die bisherige Version läuft weiter", "to", t.To, "err", err)
		t.Phase = Undone
		if werr := writeTrial(o.StateDir, t); werr != nil {
			slog.Error("Aufpasser: Stand des Updates nicht gespeichert", "err", werr)
			_ = ClearTrial(o.StateDir)
		}
		_ = os.Remove(next)
		_ = os.Remove(old)
		return err
	}
	syncDir(filepath.Dir(o.Bin))
	fresh(o)
	slog.Info("Aufpasser: Update eingesetzt, 10 Minuten auf Probe", "from", t.From, "to", t.To)
	return nil
}

// undo puts the program before the update back. false: there is none.
func undo(o Options, t Trial, why string) bool {
	if err := os.Rename(filepath.Join(o.StateDir, oldFile), o.Bin); err != nil {
		slog.Error("Aufpasser: vorige Version nicht zurückgeholt", "err", err)
		return false
	}
	t.Phase, t.Starts = Undone, 0
	if err := writeTrial(o.StateDir, t); err != nil {
		slog.Error("Aufpasser: Stand des Updates nicht gespeichert", "err", err)
		_ = ClearTrial(o.StateDir) // never on trial without a program to go back to
	}
	syncDir(filepath.Dir(o.Bin))
	fresh(o)
	slog.Warn("Aufpasser: Update zurückgenommen", "from", t.To, "to", t.From, "why", why)
	return true
}

// fresh lets the program now in place start without the history of the other one.
func fresh(o Options) {
	writeBoots(o, 0)
	if err := ClearFallback(o.StateDir); err != nil {
		slog.Warn("Aufpasser: fallback nicht gelöscht", "err", err)
	}
}

// begin looks after an update at the supervisor's start. true: the program was changed.
func begin(o Options) bool {
	t := ReadTrial(o.StateDir)
	switch t.Phase {
	case Staged: // the power went before reloaded ended
		return activate(o, t) == nil
	case OnTrial:
		if t.Starts++; t.Starts > trialStarts {
			return undo(o, t, fmt.Sprintf("%d Starts ohne 10 Minuten Laufzeit", t.Starts-1))
		}
		if err := writeTrial(o.StateDir, t); err != nil {
			slog.Error("Aufpasser: Stand des Updates nicht gespeichert", "err", err)
		}
	}
	return false
}

// settleTrial ends the trial: the new program has run for 10 minutes.
func settleTrial(o Options) {
	t := ReadTrial(o.StateDir)
	if t.Phase != OnTrial {
		return
	}
	if err := ClearTrial(o.StateDir); err != nil {
		slog.Error("Aufpasser: Probe des Updates nicht beendet", "err", err)
		return
	}
	if err := os.Remove(filepath.Join(o.StateDir, oldFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("Aufpasser: vorige Version nicht gelöscht", "err", err)
	}
	slog.Info("Aufpasser: Update läuft stabil", "version", t.To)
}
