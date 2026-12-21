package settings

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

// newStore writes a synthetic configuration and opens a store on it that saves with config.Save.
func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	body := `{"gemini":{"api_key":"k"},"openhab":{"url":"http://oh:8080","token":"t"},"panel":{"tiles":[{"item":"A"}]}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return New(path, c, config.Save), path
}

func fileHash(t *testing.T, path string) [32]byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(b)
}

func TestUpdateInvalidChangesNothing(t *testing.T) {
	s, path := newStore(t)
	before, hash := s.Get(), fileHash(t, path)
	sub := s.Subscribe()

	_, err := s.Update(func(c *config.Config) error {
		c.Display.Brightness = 10
		c.Night.Screen = "dark"
		return nil
	})
	var fe *config.FieldError
	if !errors.As(err, &fe) || fe.Field != "night.screen" {
		t.Fatalf("err = %v, want a FieldError for night.screen", err)
	}
	_, err = s.Update(func(c *config.Config) error {
		c.Display.Brightness = 10
		return errors.New("form broken")
	})
	if err == nil {
		t.Fatal("error from f: want it back")
	}
	saveErr := errors.New("disk full")
	s.save = func(string, config.Config) error { return saveErr }
	if _, err = s.Update(func(c *config.Config) error { c.Display.Brightness = 10; return nil }); !errors.Is(err, saveErr) {
		t.Fatalf("save failure: err = %v", err)
	}
	if got := s.Get(); !reflect.DeepEqual(got, before) {
		t.Errorf("Get changed: %+v", got)
	}
	if fileHash(t, path) != hash {
		t.Error("file changed")
	}
	select {
	case c := <-sub:
		t.Errorf("subscriber told about %+v", c.Display)
	default:
	}
}

func TestUpdateConcurrent(t *testing.T) {
	s, path := newStore(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := s.Update(func(c *config.Config) error {
				c.Panel.Tiles = append(c.Panel.Tiles, config.PanelTile{Item: fmt.Sprintf("T%d", i)})
				return nil
			}); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	check := func(what string, c config.Config) {
		seen := map[string]bool{}
		for _, tl := range c.Panel.Tiles {
			seen[tl.Item] = true
		}
		for i := 0; i < 20; i++ {
			if !seen[fmt.Sprintf("T%d", i)] {
				t.Errorf("%s: tile T%d lost", what, i)
			}
		}
		if len(c.Panel.Tiles) != 21 {
			t.Errorf("%s: %d tiles", what, len(c.Panel.Tiles))
		}
	}
	check("Get", s.Get())
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	check("file", loaded)
}

func TestGetIsACopy(t *testing.T) {
	s, _ := newStore(t)
	c := s.Get()
	c.Panel.Tiles[0].Item = "X"
	if s.Get().Panel.Tiles[0].Item != "A" {
		t.Error("changing Get's result changed the store")
	}
}

func TestSubscribeLatestWins(t *testing.T) {
	s, _ := newStore(t)
	sub := s.Subscribe()
	for _, v := range []int{11, 22} {
		if _, err := s.Update(func(c *config.Config) error { c.Display.Brightness = v; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case c := <-sub:
		if c.Display.Brightness != 22 {
			t.Errorf("got brightness %d, want the latest 22", c.Display.Brightness)
		}
	case <-time.After(time.Second):
		t.Fatal("no notification")
	}
	select {
	case c := <-sub:
		t.Errorf("second notification %d", c.Display.Brightness)
	default:
	}
}

func TestRestartRequestedOnlyForRestartFields(t *testing.T) {
	s, path := newStore(t)
	restart, err := s.Update(func(c *config.Config) error { c.Display.Brightness = 50; return nil })
	if err != nil || len(restart) != 0 {
		t.Fatalf("display: restart %v err %v", restart, err)
	}
	select {
	case <-s.RestartRequested():
		t.Fatal("restart requested for display.brightness")
	default:
	}
	restart, err = s.Update(func(c *config.Config) error { c.Panel.Columns = 5; return nil })
	if err != nil || !reflect.DeepEqual(restart, []string{"panel"}) {
		t.Fatalf("panel: restart %v err %v", restart, err)
	}
	select {
	case <-s.RestartRequested():
	default:
		t.Fatal("no restart requested for panel.columns")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte(`"columns": 5`)) {
		t.Error("panel.columns not saved")
	}
}

// A form saved on top of a configuration that changed since it was read is refused: nothing is
// saved, the other change stays (no lost update).
func TestUpdateIfStaleRefused(t *testing.T) {
	s, path := newStore(t)
	_, rev := s.Current()
	if rev == "" || rev != s.Revision() {
		t.Fatalf("revision %q / %q", rev, s.Revision())
	}
	if _, err := s.Update(func(c *config.Config) error { c.Display.Brightness = 50; return nil }); err != nil {
		t.Fatal(err)
	}
	if s.Revision() == rev {
		t.Fatal("revision unchanged after a save")
	}
	hash := fileHash(t, path)
	_, _, err := s.UpdateIf(rev, func(c *config.Config) error { c.Display.Brightness = 99; return nil })
	if !errors.Is(err, ErrStale) {
		t.Fatalf("err = %v, want ErrStale", err)
	}
	if fileHash(t, path) != hash || s.Get().Display.Brightness != 50 {
		t.Fatal("a stale form changed the configuration")
	}
	if _, _, err := s.UpdateIf("", func(c *config.Config) error { return nil }); !errors.Is(err, ErrStale) {
		t.Fatalf("empty revision: %v", err)
	}
	cur := s.Revision()
	_, next, err := s.UpdateIf(cur, func(c *config.Config) error { c.Display.Brightness = 99; return nil })
	if err != nil || next == cur || next != s.Revision() || s.Get().Display.Brightness != 99 {
		t.Fatalf("current revision: err=%v next=%q", err, next)
	}
}

// A refused change keeps the revision, so the form that sent it can be corrected and sent again.
func TestRevisionKeptOnInvalid(t *testing.T) {
	s, _ := newStore(t)
	rev := s.Revision()
	if _, _, err := s.UpdateIf(rev, func(c *config.Config) error { c.Panel.Columns = 9; return nil }); err == nil {
		t.Fatal("invalid accepted")
	}
	if s.Revision() != rev {
		t.Fatal("revision changed by a refused change")
	}
}

// Revisions differ between stores (and so between daemon starts): a form from before a restart is stale.
func TestRevisionDiffersPerStore(t *testing.T) {
	a, _ := newStore(t)
	b, _ := newStore(t)
	if a.Revision() == b.Revision() {
		t.Fatal("two stores share a revision")
	}
}

func TestRequestRestart(t *testing.T) {
	s, _ := newStore(t)
	s.RequestRestart()
	s.RequestRestart() // does not block
	select {
	case <-s.RestartRequested():
	default:
		t.Fatal("no restart signalled")
	}
}

// A configuration file replaced from outside while the daemon runs (a deploy pushing a new one) is
// not overwritten by the next change: Update and UpdateIf refuse with ErrChangedOutside (also an
// ErrStale), nothing changes, the log does not carry the file's content, and a restart is
// requested so that the new file is loaded.
func TestExternalChangeRefusedAndRestarts(t *testing.T) {
	for _, viaIf := range []bool{false, true} {
		s, path := newStore(t)
		// An own change first: the file written by the store itself is not "from outside".
		if _, err := s.Update(func(c *config.Config) error { c.Display.Brightness = 40; return nil }); err != nil {
			t.Fatalf("own save: %v", err)
		}
		select {
		case <-s.RestartRequested():
		default:
		}
		before := s.Get()
		sub := s.Subscribe()
		pushed := `{"gemini":{"api_key":"PUSHED-SECRET"},"openhab":{"url":"http://oh:8080","token":"t"},"panel":{"tiles":[{"item":"B"}]}}`
		if err := os.WriteFile(path, []byte(pushed), 0o600); err != nil {
			t.Fatal(err)
		}
		var logBuf bytes.Buffer
		old := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
		var err error
		if viaIf {
			_, _, err = s.UpdateIf(s.Revision(), func(c *config.Config) error { c.Display.Brightness = 99; return nil })
		} else {
			_, err = s.Update(func(c *config.Config) error { c.Display.Brightness = 99; return nil })
		}
		slog.SetDefault(old)
		if !errors.Is(err, ErrChangedOutside) || !errors.Is(err, ErrStale) {
			t.Fatalf("viaIf=%v: err = %v, want ErrChangedOutside", viaIf, err)
		}
		if b, _ := os.ReadFile(path); string(b) != pushed {
			t.Fatalf("viaIf=%v: the pushed file was overwritten", viaIf)
		}
		if got := s.Get(); !reflect.DeepEqual(got, before) {
			t.Errorf("viaIf=%v: Get changed", viaIf)
		}
		select {
		case <-sub:
			t.Errorf("viaIf=%v: subscriber told", viaIf)
		default:
		}
		select {
		case <-s.RestartRequested():
		default:
			t.Errorf("viaIf=%v: no restart requested", viaIf)
		}
		if logBuf.Len() == 0 {
			t.Errorf("viaIf=%v: nothing logged", viaIf)
		}
		if bytes.Contains(logBuf.Bytes(), []byte("PUSHED-SECRET")) || bytes.Contains(logBuf.Bytes(), []byte(`"B"`)) {
			t.Errorf("viaIf=%v: log carries the file content: %s", viaIf, logBuf.String())
		}
	}
}

// Several own saves in a row are never mistaken for a change from outside.
func TestOwnSavesNotExternal(t *testing.T) {
	s, _ := newStore(t)
	for i := 1; i <= 3; i++ {
		if _, err := s.Update(func(c *config.Config) error { c.Display.Brightness = 10 * i; return nil }); err != nil {
			t.Fatalf("save %d: %v", i, err)
		}
	}
}
