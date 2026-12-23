package config

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

// tempFile is the part of *os.File that Save writes through; replaced in tests.
type tempFile interface {
	Write(b []byte) (int, error)
	Sync() error
	Close() error
	Chmod(mode os.FileMode) error
	Name() string
}

func defaultCreateTemp(dir, pattern string) (tempFile, error) { return os.CreateTemp(dir, pattern) }

var createTemp = defaultCreateTemp

// Save writes c to path so that the file is always either the old or the new one, complete: the
// JSON goes to a temporary file in the same folder (mode 0600), is synced to disk and then renamed
// over path; the folder is synced afterwards (a failure there is only logged). The old quiet time
// (announce.quiet_from, quiet_to) is written empty: the night section holds it.
func Save(path string, c Config) (err error) {
	b, err := marshal(c)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	f, err := createTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()
	if err = f.Chmod(0o600); err != nil {
		return err
	}
	if _, err = f.Write(b); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp, path); err != nil {
		return err
	}
	syncDir(dir)
	return nil
}

// marshal is the file content Save writes for c.
func marshal(c Config) ([]byte, error) {
	c.Announce.QuietFrom, c.Announce.QuietTo = "", ""
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// DefaultJSON is the file a Show without configuration writes for itself (LoadOrInit), printed by
// reloaded -default-config for the installer's setup questions.
func DefaultJSON() ([]byte, error) { return marshal(defaultConfig()) }

// syncDir makes the rename durable; a failure is logged (the file itself is complete either way).
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err == nil {
		err = d.Sync()
		_ = d.Close()
	}
	if err != nil {
		slog.Warn("config: folder not synced after saving", "err", err)
	}
}

// Sections that take effect without a restart; of music only the volume does.
var liveSections = map[string]bool{"display": true, "night": true, "radio": true, "timetree": true, "share": true}

// LiveOnly compares two configurations section by section. restart lists the sections (by their
// JSON names, in file order) whose change needs the daemon to start again; live is true when there
// is none. display, night, radio (the favorites, P8-R1), timetree (the calendar reader picks up
// the account on its next fetch) and music.volume take effect while it runs.
// An empty list and none are the same.
func LiveOnly(old, new Config) (live bool, restart []string) {
	old.Web.UpdateCheck = new.Web.UpdateCheck // read when the page asks
	ov, nv := reflect.ValueOf(old), reflect.ValueOf(new)
	t := ov.Type()
	for i := 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if liveSections[name] {
			continue
		}
		a, b := ov.Field(i), nv.Field(i)
		if name == "music" {
			om, nm := old.Music, new.Music
			om.Volume, nm.Volume = 0, 0
			a, b = reflect.ValueOf(om), reflect.ValueOf(nm)
		}
		if !same(a, b) {
			restart = append(restart, name)
		}
	}
	return len(restart) == 0, restart
}

// same is reflect.DeepEqual except that a nil and an empty slice or map are equal.
func same(a, b reflect.Value) bool {
	switch a.Kind() {
	case reflect.Slice:
		if a.Len() != b.Len() {
			return false
		}
		for i := 0; i < a.Len(); i++ {
			if !same(a.Index(i), b.Index(i)) {
				return false
			}
		}
		return true
	case reflect.Map:
		if a.Len() != b.Len() {
			return false
		}
		it := a.MapRange()
		for it.Next() {
			bv := b.MapIndex(it.Key())
			if !bv.IsValid() || !same(it.Value(), bv) {
				return false
			}
		}
		return true
	case reflect.Pointer:
		if a.IsNil() || b.IsNil() {
			return a.IsNil() == b.IsNil()
		}
		return same(a.Elem(), b.Elem())
	case reflect.Struct:
		for i := 0; i < a.NumField(); i++ {
			if !same(a.Field(i), b.Field(i)) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(a.Interface(), b.Interface())
	}
}
