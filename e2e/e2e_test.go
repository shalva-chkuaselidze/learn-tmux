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

// waitForLine is like waitFor but matches a whole screen line (ignoring
// surrounding spaces), so a message can be told from status text that merely
// contains it.
func waitForLine(t *testing.T, outer tmux.Client, want string, absent bool) {
	t.Helper()
	var last string
	ok := testutil.Eventually(timeout, func() bool {
		out, err := outer.Run("capture-pane", "-p", "-t", "e2e:")
		if err != nil {
			return false
		}
		last = out
		found := false
		for _, ln := range strings.Split(out, "\n") {
			if strings.TrimSpace(ln) == want {
				found = true
			}
		}
		return found != absent
	})
	if !ok {
		state := "to appear"
		if absent {
			state = "to disappear"
		}
		t.Fatalf("timed out waiting for the line %q %s; outer screen:\n%s", want, state, last)
	}
}

// waitForPopupLine waits for a screen line that holds want and the popup's
// side border, so status line text that merely contains want does not count.
func waitForPopupLine(t *testing.T, outer tmux.Client, want string) {
	t.Helper()
	var last string
	ok := testutil.Eventually(timeout, func() bool {
		out, err := outer.Run("capture-pane", "-p", "-t", "e2e:")
		if err != nil {
			return false
		}
		last = out
		for _, ln := range strings.Split(out, "\n") {
			if strings.Contains(ln, want) && strings.Contains(ln, "│") {
				return true
			}
		}
		return false
	})
	if !ok {
		t.Fatalf("timed out waiting for %q inside the popup; outer screen:\n%s", want, last)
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
	if _, err := outer.Run("-f", "/dev/null", "new-session", "-d", "-s", "e2e", "-x", "80", "-y", "24", cmd); err != nil {
		t.Fatal(err)
	}

	// The intro popup opens by itself: the lesson title and an intro line that
	// only the popup shows.
	waitForPopupLine(t, outer, "Panes: a first taste")
	waitForPopupLine(t, outer, "A tmux window can be cut into several")

	// Step 1 task is shown in the status area, under the popup.
	waitFor(t, outer, "Split side by side", false)
	waitFor(t, outer, "step 1/4", false)

	// The engine recorded itself and the intro.
	if !testutil.Eventually(timeout, func() bool {
		v, ok, _ := inner.GlobalOption("@ltx_engine_pid")
		return ok && v != ""
	}) {
		t.Fatal("engine pid was not recorded")
	}
	if v, _, _ := inner.GlobalOption("@ltx_intro"); v != "panes-demo" {
		t.Fatalf("@ltx_intro = %q, want panes-demo", v)
	}

	// While the popup is still open, completing step 1 through the inner
	// server shows the done line: the engine did not block on the popup.
	if _, err := inner.Run("split-window", "-h"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, outer, "✓ Split side by side", false)
	waitFor(t, outer, "Every tmux command key starts with the", false)

	// q closes the popup; step 1 is still shown as done, with the whole
	// continue hint visible at 80 columns.
	send(t, outer, "q")
	waitFor(t, outer, "Every tmux command key starts with the", true)
	waitFor(t, outer, "✓ Split side by side", false)
	waitFor(t, outer, "prefix (Ctrl+b), then Enter: continue now", false)

	// The popup does not come back by itself.
	time.Sleep(time.Second)
	if out, _ := outer.Run("capture-pane", "-p", "-t", "e2e:"); strings.Contains(out, "Every tmux command key starts with the") {
		t.Fatalf("the intro popup opened again; outer screen:\n%s", out)
	}

	// prefix T opens the popup by hand: its footer.
	send(t, outer, "C-b", "T")
	waitFor(t, outer, "Enter: next step", false)
	send(t, outer, "q")
	waitFor(t, outer, "Enter: next step", true)

	// prefix Enter on a done step advances to step 2 without the popup.
	send(t, outer, "C-b", "Enter")
	waitFor(t, outer, "▶ Split top/bottom", false)
	waitFor(t, outer, "step 2/4", false)

	// prefix Enter on a step that is not done only shows a hint. tmux shows
	// it for about 750 ms, so poll fast.
	send(t, outer, "C-b", "Enter")
	waitFor(t, outer, "Finish this step first", false)
	waitFor(t, outer, "Finish this step first", true)
	waitFor(t, outer, "step 2/4", false)
	waitFor(t, outer, "▶ Split top/bottom", false)

	// prefix " completes step 2. Then prefix T, Enter in the popup advances
	// to step 3.
	send(t, outer, "C-b", `"`)
	waitFor(t, outer, "✓ Split top/bottom", false)
	send(t, outer, "C-b", "T")
	waitFor(t, outer, "Enter: next step", false)
	send(t, outer, "Enter")
	waitFor(t, outer, "Enter: next step", true)
	waitFor(t, outer, "▶ Zoom the current pane", false)
	waitFor(t, outer, "step 3/4", false)

	// Steps 3 and 4, then prefix Enter after the last step says the lesson is
	// complete.
	send(t, outer, "C-b", "z")
	waitFor(t, outer, "✓ Zoom the current pane", false)
	send(t, outer, "C-b", "Enter")
	waitFor(t, outer, "▶ Unzoom it", false)
	send(t, outer, "C-b", "z")
	waitFor(t, outer, "✓ Unzoom it", false)
	send(t, outer, "C-b", "Enter")
	waitFor(t, outer, "all 4 steps done", false)
	send(t, outer, "C-b", "Enter")
	waitForLine(t, outer, "Lesson complete", false)
	waitForLine(t, outer, "Lesson complete", true)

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
