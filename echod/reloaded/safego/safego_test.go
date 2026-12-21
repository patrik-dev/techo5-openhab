package safego

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestRunRecoversAndLogsWithoutValue(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(old)

	if !Run("test task", func() { panic("token=SECRET123") }) {
		t.Fatal("panic not reported")
	}
	out := buf.String()
	if !strings.Contains(out, "test task") || !strings.Contains(out, "panic_type=string") {
		t.Fatalf("log: %s", out)
	}
	if strings.Contains(out, "SECRET123") {
		t.Fatalf("panic value logged: %s", out)
	}
	ran := false
	if Run("fine", func() { ran = true }) || !ran {
		t.Fatal("normal run")
	}
	done := make(chan struct{})
	Go("goroutine", func() { defer close(done); panic(1) })
	<-done // the test process is still alive
}

// A vital part's panic still ends the process, but the value the runtime prints (stderr, crash
// log) names only the task and the panic's type, with the original stack.
func TestCrashHidesValue(t *testing.T) {
	var v any
	func() {
		defer func() { v = recover() }()
		Crash("microphone", func() { panic("token=SECRET123") })
	}()
	s, ok := v.(string)
	if !ok || !strings.Contains(s, "microphone") || !strings.Contains(s, "string") || !strings.Contains(s, "TestCrashHidesValue") {
		t.Fatalf("re-panic value = %#v", v)
	}
	if strings.Contains(s, "SECRET123") {
		t.Fatalf("panic value kept: %s", s)
	}
	ran := false
	Crash("fine", func() { ran = true })
	if !ran {
		t.Fatal("f not run")
	}
}
