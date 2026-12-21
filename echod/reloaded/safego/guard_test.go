package safego

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// unguarded are the files under echod/reloaded that may start a goroutine with a bare go statement,
// each with the reason. Everything else starts its background work through Go, so a panic there is
// logged and swallowed instead of ending the daemon.
var unguarded = map[string]string{
	// The daemon's vital parts (speaker, microphone, voice loop): a panic in one of them is meant to
	// end the process, so the supervisor (Plan 5 Task 4) starts it again instead of leaving a Show
	// that runs on without one of them.
	"device/supervise.go": "lebenswichtige Teile stürzen absichtlich ab, der Aufpasser aus Task 4 startet neu",
}

func TestEveryGoStatementGuarded(t *testing.T) {
	root, err := filepath.Abs("..") // echod/reloaded
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	fset := token.NewFileSet()
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if strings.HasPrefix(rel, "safego/") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			g, ok := n.(*ast.GoStmt)
			if !ok {
				return true
			}
			if _, ok := unguarded[rel]; ok {
				used[rel] = true
				return true
			}
			t.Errorf("%s:%d: bare go statement; start it with safego.Go (or add the file to unguarded with a reason)",
				rel, fset.Position(g.Pos()).Line)
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for f := range unguarded {
		if !used[f] {
			t.Errorf("%s is in unguarded but has no go statement any more: take it out", f)
		}
	}
}

func TestGoRecovers(t *testing.T) {
	var buf syncBuffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(old)

	done := make(chan struct{})
	Go("guarded worker", func() {
		defer close(done) // a deferred call in f runs on the panic too
		panic("house data")
	})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the goroutine did not end")
	}
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(buf.String(), "guarded worker") {
		if time.Now().After(deadline) {
			t.Fatalf("log without the task's name: %s", buf.String())
		}
		time.Sleep(time.Millisecond)
	}
	if strings.Contains(buf.String(), "house data") {
		t.Fatalf("panic value logged: %s", buf.String())
	}
}

// syncBuffer is a bytes.Buffer safe for the logging goroutine and the test.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
