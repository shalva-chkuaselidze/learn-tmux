// Package e2e runs the built binary inside a real (outer) tmux server and
// drives it with keys, the way a learner would.
package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cptnprice/learn-tmux/internal/testutil"
	"github.com/Cptnprice/learn-tmux/internal/tmux"
)

const timeout = 5 * time.Second

func build(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "learn-tmux")
	out, err := exec.Command("go", "build", "-o", bin, "github.com/Cptnprice/learn-tmux/cmd/learn-tmux").CombinedOutput()
	if err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

// waitFor polls the outer pane until its text contains want (or, with
// absent=true, no longer contains it).
func waitFor(t *testing.T, outer tmux.Client, want string, absent bool) {
	t.Helper()
	var last string
	ok := testutil.Eventually(timeout, func() bool {
		out, err := outer.Run("capture-pane", "-p", "-t", "e2e:")
		if err != nil {
			return false
		}
		last = out
		return strings.Contains(out, want) != absent
	})
	if !ok {
		state := "to appear"
		if absent {
			state = "to disappear"
		}
		t.Fatalf("timed out waiting for %q %s; outer screen:\n%s", want, state, last)
	}
}

func send(t *testing.T, outer tmux.Client, keys ...string) {
	t.Helper()
	if _, err := outer.Run(append([]string{"send-keys", "-t", "e2e:"}, keys...)...); err != nil {
		t.Fatal(err)
	}
}

func pgrep(pattern string) bool {
	err := exec.Command("pgrep", "-f", "--", pattern).Run()
	return err == nil
}

func TestFullExperience(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end test skipped under -short")
	}
	testutil.RequireTmux(t)
	if _, err := exec.LookPath("pgrep"); err != nil {
		t.Skip("pgrep not on PATH; skipping")
	}
	bin := build(t)

	innerSock := testutil.UniqueSocket("ltx-e2e-in")
	outerSock := testutil.UniqueSocket("ltx-e2e-out")
	inner := tmux.Client{Socket: innerSock}
	outer := tmux.Client{Socket: outerSock}
	cache := t.TempDir()

	shutdown := func() {
		testutil.KillServer(innerSock)
		testutil.KillServer(outerSock)
	}
	t.Cleanup(shutdown)

	// The launcher runs as the outer pane's command, with TMUX unset and an
	// isolated cache directory so the learner's own files are never touched.
	cmd := "env -u TMUX XDG_CACHE_HOME='" + cache + "' '" + bin + "' --socket " + innerSock
	if _, err := outer.Run("-f", "/dev/null", "new-session", "-d", "-s", "e2e", "-x", "120", "-y", "40", cmd); err != nil {
		t.Fatal(err)
	}

	// Step 1 task is shown in the status area.
	waitFor(t, outer, "Split the window side by side", false)
	waitFor(t, outer, "step 1/4", false)

	// The engine recorded itself.
	if !testutil.Eventually(timeout, func() bool {
		v, ok, _ := inner.GlobalOption("@ltx_engine_pid")
		return ok && v != ""
	}) {
		t.Fatal("engine pid was not recorded")
	}

	// prefix % completes step 1.
	send(t, outer, "C-b", "%")
	waitFor(t, outer, "✓ Split the window side by side", false)
	waitFor(t, outer, "next step in", false)

	// prefix T opens the popup: its footer and an intro line that only the
	// popup shows (the status lines never contain them).
	send(t, outer, "C-b", "T")
	waitFor(t, outer, "Enter: next step", false)
	waitFor(t, outer, "Every tmux key starts with the", false)

	// q closes it; step 1 is still shown as done.
	send(t, outer, "q")
	waitFor(t, outer, "Enter: next step", true)
	waitFor(t, outer, "✓ Split the window side by side", false)

	// prefix T, then Enter advances to step 2.
	send(t, outer, "C-b", "T")
	waitFor(t, outer, "Enter: next step", false)
	send(t, outer, "Enter")
	waitFor(t, outer, "Enter: next step", true)
	waitFor(t, outer, "▶ Split the current pane top and bottom", false)
	waitFor(t, outer, "step 2/4", false)

	// Clean up and prove nothing is left running.
	shutdown()
	if !testutil.Eventually(10*time.Second, func() bool {
		return !pgrep(innerSock) && !pgrep(outerSock)
	}) {
		out, _ := exec.Command("pgrep", "-af", "--", "ltx-e2e").CombinedOutput()
		t.Fatalf("processes still running after cleanup:\n%s", out)
	}
	_ = os.RemoveAll(cache)
}
