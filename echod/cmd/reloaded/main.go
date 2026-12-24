// Command reloaded is the slim voice daemon for the Echo Show 5 (cronos).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/boot"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/compat"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/device"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/radio"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/settings"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")
	cfgPath := flag.String("config", config.DefaultPath, "path of the configuration file")
	supervise := flag.Bool("supervise", false, "run reloaded at boot under the supervisor (rc.local), hand back to TECHO5 when it should not run")
	check := flag.Bool("preflight", false, "print why reloaded may not start at this boot; exit 1 if so")
	ignoreBoots := flag.Bool("ignore-boots", false, "with -preflight: leave the boot counter out (a deploy is not a boot)")
	sshCheck := flag.Bool("ssh-check", false, "print why SSH would not come back under the supervisor after a reboot; exit 1 if so")
	compatCheck := flag.Bool("compat-check", false, "print why the TECHO5 on this Show is not one reloaded was tested on; exit 3 if so")
	compatJSON := flag.Bool("compat-json", false, "print the TECHO5 versions reloaded was tested on as JSON and exit")
	defaultCfg := flag.Bool("default-config", false, "print the configuration a Show without one starts with (JSON) and exit")
	checkCfg := flag.String("check-config", "", "check the configuration file at this path as the start would; print why it is refused and exit 2")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return
	}

	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	if *compatJSON {
		b, err := compat.JSON()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(string(b))
		return
	}
	if *checkCfg != "" {
		os.Exit(checkConfig(*checkCfg, os.Stdout))
	}
	if *defaultCfg {
		os.Exit(printDefaultConfig(os.Stdout))
	}
	if *compatCheck {
		os.Exit(checkCompat(compat.ReleasePath, os.Stdout))
	}
	if *check {
		o := boot.DefaultOptions()
		o.IgnoreBoots = *ignoreBoots
		os.Exit(preflight(o, os.Stdout))
	}
	if *sshCheck {
		os.Exit(checkSSH(boot.DefaultOptions(), os.Stdout))
	}
	if *supervise {
		// The supervisor reads no configuration: a broken one only makes reloaded fail, and the
		// supervisor then hands back to TECHO5.
		signal.Ignore(syscall.SIGHUP)
		boot.RotateSuperviseLog()
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		slog.Info("Aufpasser startet", "version", version)
		err := boot.SuperviseGuarded(ctx, boot.DefaultOptions()) // a panic still hands back to TECHO5
		stop()
		if errors.Is(err, boot.ErrAgain) {
			// An update was put in place or taken back: the supervisor goes on from that program.
			bin := boot.DefaultOptions().Bin
			err = syscall.Exec(bin, []string{bin, "-supervise"}, os.Environ())
			boot.Release(boot.DefaultOptions(), "Aufpasser nicht neu gestartet")
		}
		if err != nil {
			slog.Error("Aufpasser", "err", err)
			os.Exit(1)
		}
		return
	}
	closeCrash, err := setupCrashOutput(crashLog)
	if err != nil {
		slog.Warn("crash log not set up; a crash report goes to stderr only", "err", err)
		closeCrash = func() {}
	}
	defer closeCrash()

	// No file yet (a fresh Show): the defaults are written and the daemon starts not set up; its page
	// asks for openHAB and Gemini. A broken file is still an error.
	cfg, created, err := config.LoadOrInit(*cfgPath)
	if err != nil {
		slog.Error("config", "path", *cfgPath, "err", err)
		device.ExitOnError(err) // releases the hold: TECHO5 starts again instead of nothing
	}
	if created {
		slog.Info("config: none found, defaults written; set it up on its page", "path", *cfgPath)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	slog.Info("reloaded starting", "version", version)
	device.Version = version
	radio.UserAgent = "techo-reloaded/" + version
	// On an error: hold released only now that Run has torn down, then exit 1. A panic still ends
	// the process, its value kept out of the crash report.
	store := settings.New(*cfgPath, cfg, config.Save)
	var runErr error
	safego.Crash("reloaded", func() { runErr = device.Run(ctx, store) })
	if errors.Is(runErr, device.ErrRestart) {
		// A saved change needs a fresh start: the same binary again, in this process (the hold stays).
		stop()
		closeCrash()
		if os.Getenv(boot.SupervisedEnv) == "1" && boot.ReadTrial(boot.DefaultOptions().StateDir).Phase == boot.Staged {
			slog.Info("reloaded beendet sich für ein Update")
			return // the supervisor puts the new program in place and starts it
		}
		runErr = restart()
	}
	device.ExitOnError(runErr)
}

// preflight prints why reloaded may not start at this boot and returns the exit code: 0 it may, 1
// it may not.
func preflight(o boot.Options, w io.Writer) int {
	if ok, why := boot.Preflight(o); !ok {
		fmt.Fprintln(w, why)
		return 1
	}
	return 0
}

// checkCompat is -compat-check: exit 0 when the TECHO5 version in the release file at path is one
// reloaded was tested on, else 3 with the message. A file that cannot be read is exit 1: nothing is
// known. Only this flag looks at the version; -preflight and the supervisor never do (a TECHO5 update
// must not make the supervisor hand back to TECHO5).
func checkCompat(path string, w io.Writer) int {
	v, err := compat.ReadTECHO5(path)
	if err != nil {
		fmt.Fprintln(w, err)
		return 1
	}
	if !compat.Supported(v) {
		fmt.Fprintln(w, compat.Message(v))
		return 3
	}
	return 0
}

// printDefaultConfig is -default-config (tools/install.py): the defaults as LoadOrInit writes them.
func printDefaultConfig(w io.Writer) int {
	b, err := config.DefaultJSON()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if _, err := w.Write(b); err != nil {
		return 1
	}
	return 0
}

// checkConfig is -check-config (tools/install.py): exit 0 when the file at path loads as the start
// loads it, else 2 with the reason (the field's English message and its German text). The reasons
// name fields, never their values' secrets.
func checkConfig(path string, w io.Writer) int {
	if _, err := config.Load(path); err != nil {
		var fe *config.FieldError
		if errors.As(err, &fe) {
			fmt.Fprintf(w, "%s: %s\n%s\n", fe.Field, fe.Msg, fe.Text)
		} else {
			fmt.Fprintln(w, err)
		}
		return 2
	}
	return 0
}

// checkSSH is -ssh-check (tools/install.ps1): the reason SSH would not come back, exit 1; else 0.
func checkSSH(o boot.Options, w io.Writer) int {
	if ok, why := boot.SSHComesBack(o); !ok {
		fmt.Fprintln(w, why)
		return 1
	}
	return 0
}

// restart replaces the process with a fresh start of its own executable; it returns only on failure.
func restart() error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("restart: %w", err)
	}
	slog.Info("reloaded startet neu")
	if err := syscall.Exec(exe, os.Args, os.Environ()); err != nil {
		return fmt.Errorf("restart: %w", err)
	}
	return nil
}
