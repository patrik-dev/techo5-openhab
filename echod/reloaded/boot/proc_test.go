package boot

import (
	"bytes"
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
)

// The test binary stands in for reloaded: with BOOT_TEST_EXIT set it prints its environment's
// supervised flag and exits with that code.
func TestMain(m *testing.M) {
	if s := os.Getenv("BOOT_TEST_EXIT"); s != "" {
		os.Stdout.WriteString("supervised=" + os.Getenv(SupervisedEnv) + "\n")
		n, _ := strconv.Atoi(s)
		os.Exit(n)
	}
	os.Exit(m.Run())
}

func TestStartRunsAndReportsExitCode(t *testing.T) {
	for _, code := range []int{0, 3} {
		var out bytes.Buffer
		env := append(os.Environ(), "BOOT_TEST_EXIT="+strconv.Itoa(code), SupervisedEnv+"=1")
		c, err := start(context.Background(), os.Args[0], env, &out)
		if err != nil {
			t.Fatal(err)
		}
		got, err := c.Wait()
		if got != code || (code == 0) != (err == nil) {
			t.Errorf("Wait = %d, %v; want %d", got, err, code)
		}
		if !strings.Contains(out.String(), "supervised=1") {
			t.Errorf("output %q, want the child's output with its environment", out.String())
		}
	}
}
