package boot

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// maxBoots is how many boots in a row reloaded starts at without having run 10 minutes in between;
// at the next one TECHO5 runs instead (until tools/install.ps1 resets the count).
const maxBoots = 3

// Preflight tells whether reloaded may start at this boot: not while TECHO5 tries out a new slot
// (its state is not "good", or not known) or a new kernel (their trial commits only once TECHO5's
// own daemon has run), and not in a boot loop (boots ≥ maxBoots). why is a German sentence for the
// owner when it is no. With o.IgnoreBoots the boot counter is not asked (a deploy is not a boot).
func Preflight(o Options) (ok bool, why string) {
	o = o.withDefaults()
	slot := readLine(o.SlotFile)
	if slot == "" {
		return false, "Welches System gestartet wurde, ist nicht bekannt (" + o.SlotFile + " fehlt) – sicherheitshalber läuft TECHO5."
	}
	if state := readLine(filepath.Join(o.SlotsDir, slot+".state")); state != "good" {
		if state == "" {
			state = "unbekannt"
		}
		return false, fmt.Sprintf("TECHO5 prüft gerade ein neues System (Slot %s: %s) – bis die Probe vorbei ist, läuft TECHO5.", slot, state)
	}
	if strings.HasPrefix(readLine(o.KernelState), "trial") {
		return false, "TECHO5 prüft gerade einen neuen Kernel – bis die Probe vorbei ist, läuft TECHO5."
	}
	if n := readBoots(o); n >= maxBoots && !o.IgnoreBoots {
		return false, fmt.Sprintf("reloaded ist %d-mal hintereinander gestartet worden, ohne 10 Minuten zu laufen (Startschleife) – TECHO5 läuft, bis reloaded neu eingerichtet wird.", n)
	}
	return true, ""
}

// readLine is the first line of a small file, trimmed; "" if it cannot be read.
func readLine(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(b), "\n")
	return strings.TrimSpace(line)
}

func bootsPath(o Options) string { return filepath.Join(o.StateDir, "boots") }

// readBoots is the boot counter; a missing file is 0. A file that is not a number counts as
// maxBoots: the loop guard is never lost to a broken file (tools/install.ps1 deletes it).
func readBoots(o Options) int {
	s := readLine(bootsPath(o))
	if s == "" {
		return 0
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		slog.Warn("boot counter unreadable, counted as a boot loop", "file", bootsPath(o))
		return maxBoots
	}
	return n
}

// writeBoots stores the boot counter (a temp file, then renamed: never half written).
func writeBoots(o Options, n int) {
	if err := writeFile(bootsPath(o), strconv.Itoa(n)+"\n"); err != nil {
		slog.Error("boot counter not written", "err", err)
	}
}

func writeFile(path, s string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(s)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	syncDir(filepath.Dir(path))
	return nil
}

// syncDir makes a rename in dir survive a power cut (the boot counter must count a pulled plug).
// Best effort: not every system can sync a directory.
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}
