//go:build linux

package device

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/feature/vendorwake"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

const (
	// amazonStore holds our copy of the engine, apart from TECHO5's own.
	amazonStore = "/data/techo-reloaded/amazon"
	// amazonResources is where Fire OS keeps the models it downloaded (the Dot 5 has some; the older
	// devices' data partition was made anew).
	amazonResources = "/data/davs/resources"
	// amazonRoom has to be free before the copy (it is about 30 MB, and the copy is staged first).
	amazonRoom = 45 << 20
	adoptLimit = 3 * time.Minute
	// Right after an update the old program still takes room for a moment: with too little room the copy
	// is tried again, amazonTries times in all.
	amazonAgain = time.Minute
	amazonTries = 5
	// amazonStop bounds the wait for the engine at the end.
	amazonStop = 3 * time.Second
)

var errNoRoom = errors.New("too little room for Amazon's engine")

// amazonOffered is whether the page offers Amazon's engine: the image brings TECHO5's helpers and either
// the script that copies the engine from Fire OS (the Dots) or a copy made before.
func amazonOffered() bool {
	for _, p := range []string{vendorwake.DefaultHelperPath, vendorwake.DefaultExecPath} {
		if fi, err := os.Stat(p); err != nil || !fi.Mode().IsRegular() {
			return false
		}
	}
	if vendorwake.Adopted(amazonStore, vendorwake.Locale) {
		return true
	}
	fi, err := os.Stat(vendorwake.AdoptScript)
	return err == nil && fi.Mode().IsRegular()
}

// startAmazonWake prepares and starts the engine in the background; our own model listens meanwhile.
func startAmazonWake(ctx context.Context) *amazonWake {
	w := newAmazonWake()
	safego.Go("amazon wake", func() {
		err := prepareAmazon(ctx)
		for i := 1; errors.Is(err, errNoRoom) && i < amazonTries && ctx.Err() == nil; i++ {
			slog.Info("wake: Amazon's engine waits for room", "err", err)
			sleepCtx(ctx, amazonAgain)
			err = prepareAmazon(ctx)
		}
		if err != nil {
			if ctx.Err() == nil {
				w.fail(err)
			}
			return
		}
		if ctx.Err() == nil {
			w.start(vendorwake.Start(amazonStore, vendorwake.Locale, []string{amazonWord}, nil))
		}
	})
	return w
}

// prepareAmazon copies the engine from the unit's own Fire OS if there is no copy yet, and puts the
// newest model Amazon had downloaded to the unit in place of the factory's.
func prepareAmazon(ctx context.Context) error {
	if !vendorwake.Adopted(amazonStore, vendorwake.Locale) {
		if err := adoptAmazon(ctx); err != nil {
			return err
		}
	}
	src := newestModel(amazonResources)
	if src == "" {
		return nil
	}
	copyDir := filepath.Join(amazonStore, vendorwake.DirName)
	dst := filepath.Join(copyDir, "system", "local", "models", "keyword", vendorwake.Locale, amazonWord)
	changed, err := useModel(src, dst, filepath.Join(amazonStore, modelSource))
	switch {
	case err != nil:
		slog.Warn("wake: the newer model could not be used, the factory's stays", "err", err)
	case changed:
		slog.Info("wake: Amazon's newest model is in use", "from", src)
	}
	return nil
}

func adoptAmazon(ctx context.Context) error {
	// A Dot 5 made TECHO5's alone has no Fire OS there any more (the script looks for this in its store).
	if _, err := os.Stat("/store/techo5/slot-volumes"); err == nil {
		return errors.New("no Fire OS left on this device")
	}
	b, err := os.ReadFile(vendorwake.AdoptScript)
	if err != nil {
		return err
	}
	script, err := adoptScriptFor(string(b), amazonStore)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(amazonStore, 0o755); err != nil {
		return err
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(amazonStore, &fs); err != nil {
		return err
	}
	if free := int64(fs.Bavail) * int64(fs.Bsize); free < amazonRoom {
		return fmt.Errorf("%w: %d MB free", errNoRoom, free>>20)
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, adoptLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-s", "--", "--locales", vendorwake.Locale)
	cmd.Stdin = strings.NewReader(script)
	// One process group, ended by SIGTERM: the script's trap takes the Fire OS mount off again.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 20 * time.Second
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(out.String())
		if len(msg) > 300 {
			msg = msg[len(msg)-300:]
		}
		return fmt.Errorf("copy from Fire OS: %w: %s", err, msg)
	}
	if !vendorwake.Adopted(amazonStore, vendorwake.Locale) {
		return errors.New("the copy from Fire OS has no Alexa model")
	}
	slog.Info("wake: Amazon's engine copied from this device's Fire OS", "ms", time.Since(start).Milliseconds())
	return nil
}
