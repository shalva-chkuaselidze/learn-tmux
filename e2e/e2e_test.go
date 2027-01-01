// Package e2e runs the built binary inside a real (outer) tmux server and
// drives it with keys, the way a learner would.
package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shalva-chkuaselidze/learn-tmux/internal/engine"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/launcher"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/lesson"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/testutil"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/tmux"
	"github.com/shalva-chkuaselidze/learn-tmux/lessons"
)

const timeout = 5 * time.Second

func build(t *testing.T, flags ...string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "learn-tmux")
	args := append([]string{"build", "-o", bin}, flags...)
	out, err := exec.Command("go", append(args, "github.com/shalva-chkuaselidze/learn-tmux/cmd/learn-tmux")...).CombinedOutput()
	if err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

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

// Keys that tmux reads together with the one that opens a prompt are routed
// before the prompt exists and go to the pane, so type only once it shows.
func runAtPrompt(t *testing.T, outer tmux.Client, command string) {
	t.Helper()
	waitForLine(t, outer, ":", true)
	send(t, outer, "C-b", ":")
	waitForLine(t, outer, ":", false)
	send(t, outer, "-l", command)
	send(t, outer, "Enter")
}

// The popup's text vanishes as soon as the reader leaves its alternate screen,
// slightly before tmux removes the popup, and keys sent in between are lost.
// The popup's top-left corner is on the screen exactly while the popup is.
func closePopup(t *testing.T, outer tmux.Client) {
	t.Helper()
	waitFor(t, outer, "┌", false)
	send(t, outer, "q")
	waitFor(t, outer, "┌", true)
}

func pgrep(pattern string) bool {
	err := exec.Command("pgrep", "-f", "--", pattern).Run()
	return err == nil
}

// TMUX is unset, and the cache, state and config directories are isolated so the
// learner's own files are never touched. env holds further assignments, which
// win over those.
func startLauncher(t *testing.T, outer tmux.Client, bin, innerSock, cache, state string, env ...string) {
	t.Helper()
	cmd := launcherCommand(bin, innerSock, cache, state, env...)
	if _, err := outer.Run("-f", "/dev/null", "new-session", "-d", "-s", "e2e", "-x", "80", "-y", "24", cmd); err != nil {
		t.Fatal(err)
	}
	// A busy machine lets tmux read several send-keys at once. It takes keys
	// that arrive together for a paste and skips their bindings, so turn that
	// off. An attached client shows the server is the one that stays: a
	// launcher from another build replaces it before attaching.
	inner := tmux.Client{Socket: innerSock}
	if !testutil.Eventually(timeout, func() bool {
		out, err := inner.Run("list-clients")
		return err == nil && out != ""
	}) {
		t.Fatal("the launcher did not attach")
	}
	if err := inner.SetGlobalOption("assume-paste-time", "0"); err != nil {
		t.Fatal(err)
	}
}

func launcherCommand(bin, innerSock, cache, state string, env ...string) string {
	return "env -u TMUX XDG_CACHE_HOME='" + cache + "' XDG_STATE_HOME='" + state + "' XDG_CONFIG_HOME='" + configHome(state) + "' " +
		strings.Join(env, " ") + " '" + bin + "' --socket " + innerSock
}

// configHome is the XDG_CONFIG_HOME of a run whose state directory is state.
func configHome(state string) string { return filepath.Join(state, "config") }

func progressFile(state, innerSock string) string {
	data, err := os.ReadFile(filepath.Join(state, "learn-tmux", "progress-"+innerSock+".json"))
	if err != nil {
		return ""
	}
	return string(data)
}

func progressLesson(state, innerSock string) string {
	data, err := os.ReadFile(filepath.Join(state, "learn-tmux", "progress-"+innerSock+".json"))
	if err != nil {
		return ""
	}
	var p struct{ Lesson string }
	if json.Unmarshal(data, &p) != nil {
		return ""
	}
	return p.Lesson
}

// lessonOneKeys drives the five steps of lesson 1 with real keys, from the
// state "lesson 1 step 1 shown, no popup open" to the lesson-complete status.
func lessonOneKeys(t *testing.T, outer tmux.Client) {
	t.Helper()
	send(t, outer, "C-b", "t")
	waitFor(t, outer, "✓ Show a big clock", false)
	send(t, outer, "q")
	send(t, outer, "C-b", "Enter")
	waitFor(t, outer, "▶ List all key bindings", false)

	send(t, outer, "C-b", "?")
	waitFor(t, outer, "✓ List all key bindings", false)
	send(t, outer, "q")
	send(t, outer, "C-b", "Enter")
	waitFor(t, outer, "▶ Rename: prefix", false)

	runAtPrompt(t, outer, "rename-window lab")
	waitFor(t, outer, "✓ Rename: prefix", false)
	send(t, outer, "C-b", "Enter")
	waitFor(t, outer, "▶ New window: prefix", false)

	runAtPrompt(t, outer, "new-window -n notes")
	waitFor(t, outer, "✓ New window: prefix", false)
	send(t, outer, "C-b", "Enter")
	waitFor(t, outer, "▶ Close it: prefix", false)

	runAtPrompt(t, outer, "kill-window")
	waitFor(t, outer, "✓ Close it: prefix", false)
	send(t, outer, "C-b", "Enter")
	waitFor(t, outer, "Lesson complete", false)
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
	state := t.TempDir()

	shutdown := func() {
		testutil.KillServer(innerSock)
		testutil.KillServer(outerSock)
	}
	t.Cleanup(shutdown)

	startLauncher(t, outer, bin, innerSock, cache, state)

	waitForPopupLine(t, outer, "Tour: how this tutorial works")
	waitForPopupLine(t, outer, "A tmux window can be cut into several")

	waitFor(t, outer, "Split side by side", false)
	waitFor(t, outer, "step 1/4", false)

	if !testutil.Eventually(timeout, func() bool {
		v, ok, _ := inner.GlobalOption("@ltx_engine_pid")
		return ok && v != "" && v != "0"
	}) {
		t.Fatal("engine pid was not recorded")
	}
	if v, _, _ := inner.GlobalOption("@ltx_intro"); v != "tour" {
		t.Fatalf("@ltx_intro = %q, want tour", v)
	}

	// While the popup is still open, completing step 1 through the inner
	// server shows the done line: the engine did not block on the popup.
	if _, err := inner.Run("split-window", "-h"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, outer, "✓ Split side by side", false)
	waitFor(t, outer, "Every tmux command key starts with the", false)

	// The whole continue hint is visible at 80 columns.
	closePopup(t, outer)
	waitFor(t, outer, "Every tmux command key starts with the", true)
	waitFor(t, outer, "✓ Split side by side", false)
	waitFor(t, outer, "prefix (Ctrl+b), then Enter: continue now", false)

	time.Sleep(time.Second)
	if out, _ := outer.Run("capture-pane", "-p", "-t", "e2e:"); strings.Contains(out, "Every tmux command key starts with the") {
		t.Fatalf("the intro popup opened again; outer screen:\n%s", out)
	}

	send(t, outer, "C-b", "T")
	waitFor(t, outer, "Enter next step", false)
	closePopup(t, outer)
	waitFor(t, outer, "Enter next step", true)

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

	send(t, outer, "C-b", `"`)
	waitFor(t, outer, "✓ Split top/bottom", false)
	send(t, outer, "C-b", "T")
	waitFor(t, outer, "Enter next step", false)
	send(t, outer, "Enter")
	waitFor(t, outer, "Enter next step", true)
	waitFor(t, outer, "┌", true)
	waitFor(t, outer, "▶ Zoom the current pane", false)
	waitFor(t, outer, "step 3/4", false)

	send(t, outer, "C-b", "z")
	waitFor(t, outer, "✓ Zoom the current pane", false)
	send(t, outer, "C-b", "Enter")
	waitFor(t, outer, "▶ Unzoom it", false)
	send(t, outer, "C-b", "z")
	waitFor(t, outer, "✓ Unzoom it", false)
	send(t, outer, "C-b", "Enter")
	waitFor(t, outer, "then Enter: next lesson", false)

	send(t, outer, "C-b", "Enter")
	waitForPopupLine(t, outer, "Lesson 1: Prefix, help and the command prompt")
	waitFor(t, outer, "Show a big clock", false)
	if v, _, _ := inner.GlobalOption("@ltx_intro"); v != "prefix-and-prompt" {
		t.Fatalf("@ltx_intro = %q, want prefix-and-prompt", v)
	}
	if !testutil.Eventually(timeout, func() bool { return progressLesson(state, innerSock) == "prefix-and-prompt" }) {
		t.Fatalf("progress file names %q, want prefix-and-prompt", progressLesson(state, innerSock))
	}
	if out, err := inner.Display("learn-tmux:", "#{session_windows} #{window_panes}"); err != nil || out != "1 1" {
		t.Fatalf("windows and panes = %q (err %v), want \"1 1\"", out, err)
	}
	closePopup(t, outer)
	waitFor(t, outer, "q close", true)

	lessonOneKeys(t, outer)

	waitFor(t, outer, "then Enter: next lesson", false)
	waitFor(t, outer, "next: Lesson 2: Create and move", false)
	if out, _ := outer.Run("capture-pane", "-p", "-t", "e2e:"); strings.Contains(out, "all lessons done") {
		t.Fatalf("status says all lessons are done although lesson 2 exists; outer screen:\n%s", out)
	}

	send(t, outer, "C-b", "T")
	waitForPopupLine(t, outer, "m menu")
	send(t, outer, "m")
	waitForPopupLine(t, outer, "Restart the last step")
	send(t, outer, "Down")
	waitForPopupLine(t, outer, "> 2 Restart this lesson")
	send(t, outer, "Enter")
	waitForPopupLine(t, outer, "Restart this lesson?")
	if got := progressFile(state, innerSock); !strings.Contains(got, `"complete":true`) {
		t.Fatalf("progress file = %q before the restart, want complete:true", got)
	}
	send(t, outer, "y")
	waitFor(t, outer, "┌", true)
	waitFor(t, outer, "▶ Show a big clock", false)
	waitFor(t, outer, "step 1/5", false)
	if !testutil.Eventually(timeout, func() bool {
		return strings.Contains(progressFile(state, innerSock), `"complete":false`)
	}) {
		t.Fatalf("progress file = %q, want complete:false", progressFile(state, innerSock))
	}
	time.Sleep(time.Second)
	if out, _ := outer.Run("capture-pane", "-p", "-t", "e2e:"); strings.Contains(out, "┌") {
		t.Fatalf("a popup opened after the restart; outer screen:\n%s", out)
	}

	lessonOneKeys(t, outer)
	waitFor(t, outer, "then Enter: next lesson", false)
	send(t, outer, "C-b", "Enter")
	waitForPopupLine(t, outer, "Lesson 2: Create and move between panes")
	waitFor(t, outer, "Split side by side", false)
	waitFor(t, outer, "step 1/9", false)
	if v, _, _ := inner.GlobalOption("@ltx_intro"); v != "panes-create-move" {
		t.Fatalf("@ltx_intro = %q, want panes-create-move", v)
	}
	if !testutil.Eventually(timeout, func() bool { return progressLesson(state, innerSock) == "panes-create-move" }) {
		t.Fatalf("progress file names %q, want panes-create-move", progressLesson(state, innerSock))
	}
	if out, err := inner.Display("learn-tmux:", "#{session_windows} #{window_panes}"); err != nil || out != "1 1" {
		t.Fatalf("windows and panes = %q (err %v), want \"1 1\"", out, err)
	}
	closePopup(t, outer)

	shutdown()
	if !testutil.Eventually(10*time.Second, func() bool {
		return !pgrep(innerSock) && !pgrep(outerSock)
	}) {
		out, _ := exec.Command("pgrep", "-af", "--", "ltx-e2e").CombinedOutput()
		t.Fatalf("processes still running after cleanup:\n%s", out)
	}
	_ = os.RemoveAll(cache)
}

func TestSkipAndResume(t *testing.T) {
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
	state := t.TempDir()

	shutdown := func() {
		testutil.KillServer(innerSock)
		testutil.KillServer(outerSock)
	}
	t.Cleanup(shutdown)

	startLauncher(t, outer, bin, innerSock, cache, state)
	waitForPopupLine(t, outer, "Tour: how this tutorial works")
	waitFor(t, outer, "s skip", false)

	send(t, outer, "s")
	waitForPopupLine(t, outer, "Lesson 1: Prefix, help and the command prompt")
	waitFor(t, outer, "Show a big clock", false)
	if !testutil.Eventually(timeout, func() bool { return progressLesson(state, innerSock) == "prefix-and-prompt" }) {
		t.Fatalf("progress file names %q, want prefix-and-prompt", progressLesson(state, innerSock))
	}
	closePopup(t, outer)
	waitFor(t, outer, "q close", true)

	send(t, outer, "C-b", "t")
	waitFor(t, outer, "✓ Show a big clock", false)
	send(t, outer, "q")
	send(t, outer, "C-b", "Enter")
	waitFor(t, outer, "▶ List all key bindings", false)

	send(t, outer, "C-b", "?")
	waitFor(t, outer, "✓ List all key bindings", false)
	send(t, outer, "q")
	send(t, outer, "C-b", "Enter")
	waitFor(t, outer, "▶ Rename: prefix", false)

	runAtPrompt(t, outer, "rename-window lab")
	waitFor(t, outer, "✓ Rename: prefix", false)
	send(t, outer, "C-b", "Enter")
	waitFor(t, outer, "▶ New window: prefix", false)
	waitFor(t, outer, "step 4/5", false)
	if !testutil.Eventually(timeout, func() bool {
		return strings.Contains(progressFile(state, innerSock), `"step":3`)
	}) {
		t.Fatalf("progress file = %q, want step 3", progressFile(state, innerSock))
	}

	// The pane is in no mode now. `exit` ends its shell, with it the only
	// session and so the tmux server.
	if !testutil.Eventually(timeout, func() bool {
		out, err := inner.Display("learn-tmux:", "#{pane_mode}")
		return err == nil && out == ""
	}) {
		t.Fatal("the pane is still in a mode before exit")
	}
	send(t, outer, "-l", "exit")
	send(t, outer, "Enter")

	if !testutil.Eventually(10*time.Second, func() bool {
		_, err := inner.Run("has-session", "-t", "=learn-tmux")
		return tmux.ServerGone(err)
	}) {
		t.Fatal("the inner tmux server is still running after exit")
	}
	if !testutil.Eventually(10*time.Second, func() bool { return !pgrep(innerSock) }) {
		out, _ := exec.Command("pgrep", "-af", "--", innerSock).CombinedOutput()
		t.Fatalf("processes of the first run still running:\n%s", out)
	}
	testutil.KillServer(innerSock)
	testutil.KillServer(outerSock)

	startLauncher(t, outer, bin, innerSock, cache, state)
	waitFor(t, outer, "step 4/5", false)
	waitFor(t, outer, "New window", false)
	if out, err := inner.Display("learn-tmux:", "#{window_name}"); err != nil || out != "lab" {
		t.Fatalf("current window = %q (err %v), want lab", out, err)
	}

	// Nothing of step 1 (the clock) or step 2 (the key list) is replayed: the
	// current pane of window lab is in no mode.
	if out, err := inner.Display("learn-tmux:", "#{pane_mode}"); err != nil || out != "" {
		t.Fatalf("pane mode after the resume = %q (err %v), want none", out, err)
	}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if out, _ := outer.Run("capture-pane", "-p", "-t", "e2e:"); strings.Contains(out, "┌") {
			t.Fatalf("a popup opened after the resume; outer screen:\n%s", out)
		}
		time.Sleep(50 * time.Millisecond)
	}

	shutdown()
	if !testutil.Eventually(10*time.Second, func() bool {
		return !pgrep(innerSock) && !pgrep(outerSock)
	}) {
		out, _ := exec.Command("pgrep", "-af", "--", "ltx-e2e").CombinedOutput()
		t.Fatalf("processes still running after cleanup:\n%s", out)
	}
}

// restartStepWithKeys runs in lesson 2 at step 5, with three panes and the left
// one active. The caller then completes the step with prefix o.
func restartStepWithKeys(t *testing.T, outer, inner tmux.Client) {
	t.Helper()
	layout := func(want string) {
		t.Helper()
		var last string
		if !testutil.Eventually(timeout, func() bool {
			out, err := inner.Display("learn-tmux:", "#{window_panes} #{pane_at_left} #{pane_at_right}")
			last = out
			return err == nil && out == want
		}) {
			t.Fatalf("panes, left, right = %q, want %q", last, want)
		}
	}
	layout("3 1 0")
	send(t, outer, "C-b", "%")
	if !testutil.Eventually(timeout, func() bool {
		out, err := inner.Display("learn-tmux:", "#{window_panes}")
		return err == nil && out == "4"
	}) {
		t.Fatal("the extra split did not give four panes")
	}

	send(t, outer, "C-b", "T")
	waitForPopupLine(t, outer, "m menu")
	send(t, outer, "m")
	waitForPopupLine(t, outer, "> 1 Restart this step")
	send(t, outer, "Enter")
	waitForPopupLine(t, outer, "Restart step 5?")
	waitForPopupLine(t, outer, "steps 1 to 4 are set up again")
	send(t, outer, "y")
	waitFor(t, outer, "┌", true)
	layout("3 1 0")
	waitFor(t, outer, "step 5/9", false)
	waitFor(t, outer, "▶ Next pane by number", false)

	time.Sleep(time.Second)
	if out, _ := outer.Run("capture-pane", "-p", "-t", "e2e:"); strings.Contains(out, "┌") {
		t.Fatalf("a popup opened after the restart; outer screen:\n%s", out)
	}
}

func TestLessonTwoWithKeys(t *testing.T) {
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
	state := t.TempDir()

	shutdown := func() {
		testutil.KillServer(innerSock)
		testutil.KillServer(outerSock)
	}
	t.Cleanup(shutdown)

	dir := filepath.Join(state, "learn-tmux")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	seed := `{"lesson":"panes-create-move","step":0,"complete":false}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "progress-"+innerSock+".json"), []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}

	startLauncher(t, outer, bin, innerSock, cache, state)
	waitForPopupLine(t, outer, "Lesson 2: Create and move between panes")
	waitFor(t, outer, "Split side by side", false)
	waitFor(t, outer, "step 1/9", false)
	closePopup(t, outer)

	steps := []struct {
		done string
		next string
		keys func()
	}{
		{"✓ Split side by side", "▶ Split this pane", func() { send(t, outer, "C-b", "%") }},
		{"✓ Split this pane", "▶ Move up", func() { send(t, outer, "C-b", `"`) }},
		{"✓ Move up", "▶ Move left", func() { send(t, outer, "C-b", "Up") }},
		{"✓ Move left", "▶ Next pane by number", func() { send(t, outer, "C-b", "Left") }},
		{"✓ Next pane by number", "▶ Back to the last pane", func() { send(t, outer, "C-b", "o") }},
		// A lone ; would end the send-keys command, so it is escaped.
		{"✓ Back to the last pane", "▶ Jump by number", func() { send(t, outer, "C-b", `\;`) }},
		// The pane numbers show for one second, and a 2 sent before they are up
		// reaches the shell. While they show, each pane has its size written in
		// it.
		{"✓ Jump by number", "▶ Close this pane", func() {
			size, err := inner.Display("learn-tmux:", "#{pane_width}x#{pane_height}")
			if err != nil {
				t.Fatal(err)
			}
			waitFor(t, outer, size, true)
			send(t, outer, "C-b", "q")
			waitFor(t, outer, size, false)
			send(t, outer, "2")
		}},
		{"✓ Close this pane", "▶ Close a pane by key", func() {
			send(t, outer, "-l", "exit")
			send(t, outer, "Enter")
		}},
		{"✓ Close a pane by key", "", func() {
			send(t, outer, "C-b", "x")
			waitFor(t, outer, "kill-pane", false)
			send(t, outer, "y")
		}},
	}
	for _, st := range steps {
		st.keys()
		waitFor(t, outer, st.done, false)
		if st.next != "" {
			send(t, outer, "C-b", "Enter")
			waitFor(t, outer, st.next, false)
		}
		// At step 5, restart the step through the actions menu first.
		if st.next == "▶ Next pane by number" {
			restartStepWithKeys(t, outer, inner)
		}
	}

	send(t, outer, "C-b", "Enter")
	waitFor(t, outer, "then Enter: next lesson", false)
	waitFor(t, outer, "next: Lesson 3: Resize", false)
	if out, _ := outer.Run("capture-pane", "-p", "-t", "e2e:"); strings.Contains(out, "all lessons done") {
		t.Fatalf("status says all lessons are done although lesson 3 exists; outer screen:\n%s", out)
	}

	send(t, outer, "C-b", "Enter")
	waitForPopupLine(t, outer, "Lesson 3: Resize and arrange panes")
	waitFor(t, outer, "Split % then", false)
	waitFor(t, outer, "step 1/6", false)
	if v, _, _ := inner.GlobalOption("@ltx_intro"); v != "panes-arrange" {
		t.Fatalf("@ltx_intro = %q, want panes-arrange", v)
	}
	if !testutil.Eventually(timeout, func() bool { return progressLesson(state, innerSock) == "panes-arrange" }) {
		t.Fatalf("progress file names %q, want panes-arrange", progressLesson(state, innerSock))
	}
	if out, err := inner.Display("learn-tmux:", "#{session_windows} #{window_panes}"); err != nil || out != "1 1" {
		t.Fatalf("windows and panes = %q (err %v), want \"1 1\"", out, err)
	}
	closePopup(t, outer)

	shutdown()
	if !testutil.Eventually(10*time.Second, func() bool {
		return !pgrep(innerSock) && !pgrep(outerSock)
	}) {
		out, _ := exec.Command("pgrep", "-af", "--", "ltx-e2e").CombinedOutput()
		t.Fatalf("processes still running after cleanup:\n%s", out)
	}
}

// pressUntil sends first, then sends again until the screen shows done: the
// way a learner taps a repeatable key or presses a key again until the
// layout is right. Each again is sent at once, well inside tmux's repeat time
// of 500 ms.
func pressUntil(t *testing.T, outer tmux.Client, done string, first, again []string) {
	t.Helper()
	send(t, outer, first...)
	for i := 0; i < 10; i++ {
		if out, err := outer.Run("capture-pane", "-p", "-t", "e2e:"); err == nil && strings.Contains(out, done) {
			return
		}
		send(t, outer, again...)
		time.Sleep(50 * time.Millisecond)
	}
	waitFor(t, outer, done, false)
}

func TestLessonThreeWithKeys(t *testing.T) {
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
	state := t.TempDir()

	shutdown := func() {
		testutil.KillServer(innerSock)
		testutil.KillServer(outerSock)
	}
	t.Cleanup(shutdown)

	dir := filepath.Join(state, "learn-tmux")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	seed := `{"lesson":"panes-arrange","step":0,"complete":false}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "progress-"+innerSock+".json"), []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}

	startLauncher(t, outer, bin, innerSock, cache, state)
	waitForPopupLine(t, outer, "Lesson 3: Resize and arrange panes")
	waitFor(t, outer, "Split % then", false)
	waitFor(t, outer, "step 1/6", false)
	closePopup(t, outer)

	steps := []struct {
		done string
		next string
		keys func()
	}{
		// The repeatable Ctrl+Left: the prefix once, then the arrow tapped until
		// the step is done.
		{"✓ Split % then", "▶ Shrink it", func() {
			send(t, outer, "C-b", "%")
			send(t, outer, "C-b", `"`)
			pressUntil(t, outer, "✓ Split % then", []string{"C-b", "C-Left"}, []string{"C-Left"})
		}},
		{"✓ Shrink it", "▶ Swap it up", func() {
			pressUntil(t, outer, "✓ Shrink it", []string{"C-b", "M-Right"}, []string{"M-Right"})
		}},
		{"✓ Swap it up", "▶ Even columns", func() { send(t, outer, "C-b", "{") }},
		// Space does not repeat: the prefix goes before every press.
		{"✓ Even columns", "▶ Tile them", func() {
			pressUntil(t, outer, "✓ Even columns", []string{"C-b", "Space"}, []string{"C-b", "Space"})
		}},
		{"✓ Tile them", "▶ Break this pane out", func() { send(t, outer, "C-b", "M-5") }},
		{"✓ Break this pane out", "", func() { send(t, outer, "C-b", "!") }},
	}
	for _, st := range steps {
		st.keys()
		waitFor(t, outer, st.done, false)
		if st.next != "" {
			send(t, outer, "C-b", "Enter")
			waitFor(t, outer, st.next, false)
		}
	}

	send(t, outer, "C-b", "Enter")
	waitFor(t, outer, "then Enter: next lesson", false)
	waitFor(t, outer, "next: Lesson 4: Windows", false)
	if out, err := inner.Display("learn-tmux:", "#{session_windows} #{window_panes}"); err != nil || out != "2 1" {
		t.Fatalf("windows and panes = %q (err %v), want \"2 1\"", out, err)
	}

	send(t, outer, "C-b", "Enter")
	waitForPopupLine(t, outer, "Lesson 4: Windows")
	waitFor(t, outer, "Make two windows", false)
	waitFor(t, outer, "step 1/8", false)
	if out, err := inner.Display("learn-tmux:", "#{session_windows} #{window_panes} #{window_index}"); err != nil || out != "1 1 0" {
		t.Fatalf("windows, panes and index = %q (err %v), want \"1 1 0\"", out, err)
	}
	closePopup(t, outer)

	shutdown()
	if !testutil.Eventually(10*time.Second, func() bool {
		return !pgrep(innerSock) && !pgrep(outerSock)
	}) {
		out, _ := exec.Command("pgrep", "-af", "--", "ltx-e2e").CombinedOutput()
		t.Fatalf("processes still running after cleanup:\n%s", out)
	}
}

func TestLessonFourWithKeys(t *testing.T) {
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
	state := t.TempDir()

	shutdown := func() {
		testutil.KillServer(innerSock)
		testutil.KillServer(outerSock)
	}
	t.Cleanup(shutdown)

	dir := filepath.Join(state, "learn-tmux")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	seed := `{"lesson":"windows","step":0,"complete":false}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "progress-"+innerSock+".json"), []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}

	startLauncher(t, outer, bin, innerSock, cache, state)
	waitForPopupLine(t, outer, "Lesson 4: Windows")
	waitFor(t, outer, "Make two windows", false)
	waitFor(t, outer, "step 1/8", false)
	closePopup(t, outer)

	steps := []struct {
		done string
		next string
		keys func()
	}{
		{"✓ Make two windows", "▶ Rename it to notes", func() {
			send(t, outer, "C-b", "c")
			send(t, outer, "C-b", "c")
		}},
		// The prompt starts with the current name, which C-u clears.
		{"✓ Rename it to notes", "▶ Jump to window 0", func() {
			send(t, outer, "C-b", ",")
			waitFor(t, outer, "(rename-window)", false)
			send(t, outer, "C-u")
			send(t, outer, "-l", "notes")
			send(t, outer, "Enter")
		}},
		{"✓ Jump to window 0", "▶ Back to notes", func() { send(t, outer, "C-b", "0") }},
		{"✓ Back to notes", "▶ Previous window", func() { send(t, outer, "C-b", "l") }},
		{"✓ Previous window", "▶ Pick notes from the list", func() { send(t, outer, "C-b", "p") }},
		// The list starts on the current window, 1, and notes is the line
		// below it.
		{"✓ Pick notes from the list", "▶ Put notes first", func() {
			send(t, outer, "C-b", "w")
			waitFor(t, outer, "(sort: index)", false)
			send(t, outer, "Down")
			waitFor(t, outer, "2 (sort: index)", false)
			send(t, outer, "Enter")
		}},
		{"✓ Put notes first", "▶ Close this window", func() {
			runAtPrompt(t, outer, "swap-window -t 0")
		}},
		{"✓ Close this window", "", func() {
			send(t, outer, "C-b", "&")
			waitFor(t, outer, "kill-window", false)
			send(t, outer, "y")
		}},
	}
	for _, st := range steps {
		st.keys()
		waitFor(t, outer, st.done, false)
		if st.next != "" {
			send(t, outer, "C-b", "Enter")
			waitFor(t, outer, st.next, false)
		}
	}

	send(t, outer, "C-b", "Enter")
	waitFor(t, outer, "Lesson complete", false)
	waitFor(t, outer, "next: Lesson 5: Sessions", false)
	out, err := inner.Run("list-windows", "-t", "learn-tmux:", "-F", "#{window_index} #{window_name}")
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(out, "\n"); len(lines) != 2 || lines[0] != "0 notes" {
		t.Fatalf("windows = %q, want two with \"0 notes\" first", out)
	}

	send(t, outer, "C-b", "Enter")
	waitForPopupLine(t, outer, "Lesson 5: Sessions and the server")
	waitFor(t, outer, "New session", false)
	waitFor(t, outer, "step 1/6", false)
	if out, err := inner.Display("learn-tmux:", "#{server_sessions} #{session_windows} #{window_panes}"); err != nil || out != "1 1 1" {
		t.Fatalf("sessions, windows and panes = %q (err %v), want \"1 1 1\"", out, err)
	}
	closePopup(t, outer)

	shutdown()
	if !testutil.Eventually(10*time.Second, func() bool {
		return !pgrep(innerSock) && !pgrep(outerSock)
	}) {
		out, _ := exec.Command("pgrep", "-af", "--", "ltx-e2e").CombinedOutput()
		t.Fatalf("processes still running after cleanup:\n%s", out)
	}
}

func TestLessonFiveWithKeys(t *testing.T) {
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
	state := t.TempDir()

	shutdown := func() {
		testutil.KillServer(innerSock)
		testutil.KillServer(outerSock)
	}
	t.Cleanup(shutdown)

	dir := filepath.Join(state, "learn-tmux")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	seed := `{"lesson":"sessions","step":0,"complete":false}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "progress-"+innerSock+".json"), []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}

	startLauncher(t, outer, bin, innerSock, cache, state)
	waitForPopupLine(t, outer, "Lesson 5: Sessions and the server")
	waitFor(t, outer, "New session", false)
	waitFor(t, outer, "step 1/6", false)
	closePopup(t, outer)

	// The launcher ends when its client detaches. The outer pane must stay, so
	// that the launcher can be started in it again.
	if _, err := outer.Run("set-option", "-g", "remain-on-exit", "on"); err != nil {
		t.Fatal(err)
	}
	// client waits until the learner's terminal is in the named session.
	client := func(want string) {
		t.Helper()
		var last string
		if !testutil.Eventually(timeout, func() bool {
			out, err := inner.Run("list-clients", "-F", "#{client_session}")
			last = out
			return err == nil && out == want
		}) {
			t.Fatalf("client session = %q, want %q", last, want)
		}
	}

	steps := []struct {
		done string
		next string
		keys func()
	}{
		{"✓ New session", "▶ Rename it to work", func() {
			runAtPrompt(t, outer, "new")
		}},
		// The prompt starts with the current name, which C-u clears.
		{"✓ Rename it to work", "▶ Back to learn-tmux", func() {
			send(t, outer, "C-b", "$")
			waitFor(t, outer, "(rename-session)", false)
			send(t, outer, "C-u")
			send(t, outer, "-l", "work")
			send(t, outer, "Enter")
		}},
		{"✓ Back to learn-tmux", "▶ Pick work from the list", func() {
			send(t, outer, "C-b", "(")
			client("learn-tmux")
		}},
		// The list starts on the current session, and work is the line below it.
		{"✓ Pick work from the list", "▶ Detach", func() {
			send(t, outer, "C-b", "s")
			waitFor(t, outer, "(sort: index)", false)
			send(t, outer, "Down")
			waitFor(t, outer, "work (sort: index)", false)
			send(t, outer, "Enter")
			client("work")
		}},
		{"✓ Detach", "▶ Close work", func() {
			send(t, outer, "C-b", "d")
			if !testutil.Eventually(timeout, func() bool {
				out, err := outer.Display("e2e:", "#{pane_dead}")
				return err == nil && out == "1"
			}) {
				t.Fatal("the launcher did not end after the detach")
			}
			time.Sleep(time.Second)
			if v, _, _ := inner.GlobalOption("@ltx_done"); v != "0" {
				t.Fatalf("@ltx_done = %q while detached, want 0", v)
			}
			if _, err := outer.Run("respawn-pane", "-t", "e2e:", launcherCommand(bin, innerSock, cache, state)); err != nil {
				t.Fatal(err)
			}
			client("learn-tmux")
		}},
		{"✓ Close work", "", func() {
			runAtPrompt(t, outer, "kill-session -t work")
		}},
	}
	for _, st := range steps {
		st.keys()
		waitFor(t, outer, st.done, false)
		if st.next != "" {
			send(t, outer, "C-b", "Enter")
			waitFor(t, outer, st.next, false)
		}
	}

	send(t, outer, "C-b", "Enter")
	waitFor(t, outer, "Lesson complete", false)
	if out, err := inner.Run("list-sessions", "-F", "#{session_name}"); err != nil || out != "learn-tmux" {
		t.Fatalf("sessions = %q (err %v), want only learn-tmux", out, err)
	}

	shutdown()
	if !testutil.Eventually(10*time.Second, func() bool {
		return !pgrep(innerSock) && !pgrep(outerSock)
	}) {
		out, _ := exec.Command("pgrep", "-af", "--", "ltx-e2e").CombinedOutput()
		t.Fatalf("processes still running after cleanup:\n%s", out)
	}
}

// startLessonSix launches the tutorial with lesson 6 saved at the given 0-based
// step. The caller ends with shutdown.
func startLessonSix(t *testing.T, step int) (outer, inner tmux.Client, shutdown func()) {
	t.Helper()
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
	inner = tmux.Client{Socket: innerSock}
	outer = tmux.Client{Socket: outerSock}
	cache := t.TempDir()
	state := t.TempDir()

	kill := func() {
		testutil.KillServer(innerSock)
		testutil.KillServer(outerSock)
	}
	t.Cleanup(kill)
	shutdown = func() {
		t.Helper()
		kill()
		if !testutil.Eventually(10*time.Second, func() bool {
			return !pgrep(innerSock) && !pgrep(outerSock)
		}) {
			out, _ := exec.Command("pgrep", "-af", "--", "ltx-e2e").CombinedOutput()
			t.Fatalf("processes still running after cleanup:\n%s", out)
		}
	}

	dir := filepath.Join(state, "learn-tmux")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	seed := fmt.Sprintf(`{"lesson":"copy-mode","step":%d,"complete":false}`+"\n", step)
	if err := os.WriteFile(filepath.Join(dir, "progress-"+innerSock+".json"), []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}

	startLauncher(t, outer, bin, innerSock, cache, state)
	return outer, inner, shutdown
}

// wantBuffers checks for two paste buffers, the older one being 500.
func wantBuffers(t *testing.T, inner tmux.Client) {
	t.Helper()
	out, err := inner.Run("list-buffers", "-F", "#{buffer_sample}")
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(out, "\n"); len(lines) != 2 || lines[1] != "500" {
		t.Fatalf("buffers, newest first = %q, want two with 500 second", lines)
	}
}

// pasteFromList picks the second line of the buffer list.
func pasteFromList(t *testing.T, outer tmux.Client) {
	t.Helper()
	send(t, outer, "C-b", "=")
	waitFor(t, outer, "(sort: time)", false)
	send(t, outer, "Down", "Enter")
}

func TestLessonSixWithKeys(t *testing.T) {
	outer, inner, shutdown := startLessonSix(t, 0)
	waitForPopupLine(t, outer, "Lesson 6: Copy mode")
	waitFor(t, outer, "Run seq 1000", false)
	waitFor(t, outer, "step 1/7", false)
	closePopup(t, outer)

	steps := []struct {
		done string
		next string
		keys func()
	}{
		{"✓ Run seq 1000", "▶ Find 500", func() {
			send(t, outer, "-l", "seq 1000")
			send(t, outer, "Enter")
			waitForLine(t, outer, "1000", false)
			send(t, outer, "C-b", "[")
			send(t, outer, "PageUp")
		}},
		{"✓ Find 500", "▶ Select it", func() {
			send(t, outer, "C-r")
			waitFor(t, outer, "(search up)", false)
			send(t, outer, "-l", "500")
			send(t, outer, "Enter")
		}},
		{"✓ Select it", "▶ Copy it", func() { send(t, outer, "C-Space", "C-e") }},
		{"✓ Copy it", "▶ Paste it", func() { send(t, outer, "C-w") }},
		{"✓ Paste it", "▶ Copy a line", func() { send(t, outer, "C-b", "]") }},
		{"✓ Copy a line", "▶ Paste 500 from the list", func() {
			send(t, outer, "C-b", "PageUp")
			send(t, outer, "C-a", "C-k")
		}},
		{"✓ Paste 500 from the list", "", func() { pasteFromList(t, outer) }},
	}
	for _, st := range steps {
		st.keys()
		waitFor(t, outer, st.done, false)
		if st.next != "" {
			send(t, outer, "C-b", "Enter")
			waitFor(t, outer, st.next, false)
		}
	}

	send(t, outer, "C-b", "Enter")
	waitFor(t, outer, "Lesson complete", false)
	wantBuffers(t, inner)
	// The paste of step 5, and the one from the list right after it.
	var screen string
	if !testutil.Eventually(timeout, func() bool {
		out, err := inner.Run("capture-pane", "-p", "-t", "learn-tmux:")
		screen = out
		return err == nil && strings.Contains(out, "500500")
	}) {
		t.Fatalf("the pasted text is not on the command line; pane:\n%s", screen)
	}
	shutdown()
}

// Resuming at step 6 replays real copies, whose hooks set marks that the resume
// must clear.
func TestLessonSixResume(t *testing.T) {
	outer, inner, shutdown := startLessonSix(t, 5)
	waitFor(t, outer, "step 6/7", false)
	// The restore of step 4 copies; no later restore overwrites its mark.
	if v, set, err := inner.GlobalOption("@ltx_copied"); err != nil || set {
		t.Fatalf("@ltx_copied = %q (err %v) after the resume, want it unset", v, err)
	}
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		out, err := outer.Run("capture-pane", "-p", "-t", "e2e:")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, "✓ Copy a line") {
			t.Fatalf("step 6 passed by itself after the resume; outer screen:\n%s", out)
		}
		if v, _, err := inner.GlobalOption("@ltx_done"); err != nil || v != "0" {
			t.Fatalf("@ltx_done = %q (err %v) after the resume, want 0", v, err)
		}
	}

	send(t, outer, "C-b", "PageUp")
	send(t, outer, "C-a", "C-k")
	waitFor(t, outer, "✓ Copy a line", false)
	send(t, outer, "C-b", "Enter")
	waitFor(t, outer, "▶ Paste 500 from the list", false)
	pasteFromList(t, outer)
	waitFor(t, outer, "✓ Paste 500 from the list", false)
	wantBuffers(t, inner)
	shutdown()
}

// The test reads the last lesson from the embedded files, so it keeps working
// as lessons are added.
func TestLastLessonHasNoNext(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end test skipped under -short")
	}
	testutil.RequireTmux(t)
	if _, err := exec.LookPath("pgrep"); err != nil {
		t.Skip("pgrep not on PATH; skipping")
	}
	all, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	last := all[len(all)-1]
	bin := build(t)

	innerSock := testutil.UniqueSocket("ltx-e2e-in")
	outerSock := testutil.UniqueSocket("ltx-e2e-out")
	outer := tmux.Client{Socket: outerSock}
	cache := t.TempDir()
	state := t.TempDir()

	shutdown := func() {
		testutil.KillServer(innerSock)
		testutil.KillServer(outerSock)
	}
	t.Cleanup(shutdown)

	dir := filepath.Join(state, "learn-tmux")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	seed := fmt.Sprintf(`{"lesson":%q,"step":%d,"complete":true}`+"\n", last.ID, len(last.Steps))
	if err := os.WriteFile(filepath.Join(dir, "progress-"+innerSock+".json"), []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}

	startLauncher(t, outer, bin, innerSock, cache, state)
	waitFor(t, outer, "all lessons done", false)
	send(t, outer, "C-b", "Enter")
	waitForLine(t, outer, "No more lessons yet", false)
	waitForLine(t, outer, "No more lessons yet", true)

	shutdown()
	if !testutil.Eventually(10*time.Second, func() bool {
		return !pgrep(innerSock) && !pgrep(outerSock)
	}) {
		out, _ := exec.Command("pgrep", "-af", "--", "ltx-e2e").CombinedOutput()
		t.Fatalf("processes still running after cleanup:\n%s", out)
	}
}

// The progress file is in the old format (no per-lesson states): lesson 2 at
// step 3, the lessons before it done.
func TestLessonMenu(t *testing.T) {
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
	state := t.TempDir()

	shutdown := func() {
		testutil.KillServer(innerSock)
		testutil.KillServer(outerSock)
	}
	t.Cleanup(shutdown)

	dir := filepath.Join(state, "learn-tmux")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	seed := `{"lesson":"panes-create-move","step":2,"complete":false}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "progress-"+innerSock+".json"), []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}

	panes := func(want string) {
		t.Helper()
		var last string
		if !testutil.Eventually(timeout, func() bool {
			out, err := inner.Display("learn-tmux:", "#{window_panes}")
			last = out
			return err == nil && out == want
		}) {
			t.Fatalf("panes = %q, want %q", last, want)
		}
	}
	openList := func() {
		t.Helper()
		send(t, outer, "C-b", "T")
		waitForPopupLine(t, outer, "m menu")
		send(t, outer, "m")
		waitForPopupLine(t, outer, "> 1 Restart this step")
		send(t, outer, "Down", "Down")
		waitForPopupLine(t, outer, "> 3 Go to a lesson")
		send(t, outer, "Enter")
		waitForPopupLine(t, outer, "Lessons")
	}

	startLauncher(t, outer, bin, innerSock, cache, state)
	waitFor(t, outer, "step 3/9", false)
	panes("3")

	openList()
	waitForPopupLine(t, outer, "  0 ✓ Tour: how this tutorial works")
	waitForPopupLine(t, outer, "  1 ✓ Prefix, help and the command prompt")
	waitForPopupLine(t, outer, "> 2 ▶ Create and move between panes · step 3 of 9")
	waitForPopupLine(t, outer, "  3 ○ Resize and arrange panes")
	waitForPopupLine(t, outer, "  4 ○ Windows")
	waitForPopupLine(t, outer, "  5 ○ Sessions and the server")

	send(t, outer, "Up", "Enter")
	waitForPopupLine(t, outer, "Go to this lesson?")
	waitForPopupLine(t, outer, "It starts at step 1.")
	waitForPopupLine(t, outer, "The lesson you leave keeps its place at step 3.")
	send(t, outer, "y")
	waitFor(t, outer, "step 1/5", false)
	waitForPopupLine(t, outer, "Lesson 1: Prefix, help and the command prompt")
	panes("1")
	if !testutil.Eventually(timeout, func() bool {
		f := progressFile(state, innerSock)
		return strings.Contains(f, `"lesson":"prefix-and-prompt","step":0`) && strings.Contains(f, `"panes-create-move":{"step":2}`)
	}) {
		t.Fatalf("progress file = %q, want lesson 1 at step 0 and lesson 2 kept at step 2", progressFile(state, innerSock))
	}
	closePopup(t, outer)

	send(t, outer, "C-b", "T")
	waitForPopupLine(t, outer, "m menu")
	send(t, outer, "m")
	waitForPopupLine(t, outer, "> 1 Restart this step")
	send(t, outer, "3") // Go to a lesson, without Enter
	waitForPopupLine(t, outer, "> 1 ▶ Prefix, help and the command prompt")
	waitForPopupLine(t, outer, "  2 ○ Create and move between panes · step 3 of 9")
	send(t, outer, "2") // only moves the cursor
	waitForPopupLine(t, outer, "> 2 ○ Create and move between panes · step 3 of 9")
	send(t, outer, "Enter")
	waitForPopupLine(t, outer, "It continues at step 3 of 9; steps 1 to 2 are set up")
	waitForPopupLine(t, outer, "│  again.") // wrapped, behind the margin
	send(t, outer, "y")
	waitFor(t, outer, "step 3/9", false)
	waitFor(t, outer, "┌", true)
	panes("3")
	time.Sleep(time.Second)
	if out, _ := outer.Run("capture-pane", "-p", "-t", "e2e:"); strings.Contains(out, "┌") {
		t.Fatalf("a popup opened after continuing a lesson; outer screen:\n%s", out)
	}

	send(t, outer, "C-b", "T")
	waitForPopupLine(t, outer, "m menu")
	send(t, outer, "m")
	waitForPopupLine(t, outer, "> 1 Restart this step")
	send(t, outer, "Down", "Down", "Down")
	waitForPopupLine(t, outer, "> 4 Start over")
	send(t, outer, "Enter")
	waitForPopupLine(t, outer, "Start over?")
	waitForPopupLine(t, outer, "the first lesson.")
	send(t, outer, "y")
	waitFor(t, outer, "step 1/4", false)
	waitForPopupLine(t, outer, "Tour: how this tutorial works")
	want := `{"lesson":"tour","step":0,"complete":false,"lessons":{"tour":{"step":0}}}`
	if !testutil.Eventually(timeout, func() bool { return strings.TrimSpace(progressFile(state, innerSock)) == want }) {
		t.Fatalf("progress file = %q, want %q", progressFile(state, innerSock), want)
	}
	panes("1")
	closePopup(t, outer)

	shutdown()
	if !testutil.Eventually(10*time.Second, func() bool {
		return !pgrep(innerSock) && !pgrep(outerSock)
	}) {
		out, _ := exec.Command("pgrep", "-af", "--", "ltx-e2e").CombinedOutput()
		t.Fatalf("processes still running after cleanup:\n%s", out)
	}
}

func TestMenuKey(t *testing.T) {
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
	outer := tmux.Client{Socket: outerSock}
	cache := t.TempDir()
	state := t.TempDir()

	shutdown := func() {
		testutil.KillServer(innerSock)
		testutil.KillServer(outerSock)
	}
	t.Cleanup(shutdown)

	dir := filepath.Join(state, "learn-tmux")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	seed := `{"lesson":"panes-create-move","step":2,"complete":false}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "progress-"+innerSock+".json"), []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}

	startLauncher(t, outer, bin, innerSock, cache, state)
	waitFor(t, outer, "step 3/9", false)

	send(t, outer, "C-b", "A")
	waitForPopupLine(t, outer, "> 1 Restart this step")
	waitForPopupLine(t, outer, "Enter run · Esc back")
	send(t, outer, "Escape")
	waitForPopupLine(t, outer, "m menu")
	waitForPopupLine(t, outer, "▶ Move up")
	closePopup(t, outer)

	send(t, outer, "C-b", "A")
	waitForPopupLine(t, outer, "> 1 Restart this step")
	send(t, outer, "3") // Go to a lesson
	waitForPopupLine(t, outer, "> 2 ▶ Create and move between panes")
	send(t, outer, "Escape")
	waitForPopupLine(t, outer, "> 3 Go to a lesson")
	send(t, outer, "Escape")
	waitForPopupLine(t, outer, "m menu")
	closePopup(t, outer)

	shutdown()
	if !testutil.Eventually(10*time.Second, func() bool {
		return !pgrep(innerSock) && !pgrep(outerSock)
	}) {
		out, _ := exec.Command("pgrep", "-af", "--", "ltx-e2e").CombinedOutput()
		t.Fatalf("processes still running after cleanup:\n%s", out)
	}
}

func TestUpdateRestartsTheTutorial(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end test skipped under -short")
	}
	testutil.RequireTmux(t)
	if _, err := exec.LookPath("pgrep"); err != nil {
		t.Skip("pgrep not on PATH; skipping")
	}
	// Two binaries that differ in content but not in behavior.
	oldBin := build(t)
	newBin := build(t, "-ldflags=-s -w")
	buildID := func(bin string) string {
		id, err := launcher.BuildID(bin)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	oldID, newID := buildID(oldBin), buildID(newBin)
	if oldID == newID {
		t.Fatalf("the two builds have the same ID %s", oldID)
	}

	innerSock := testutil.UniqueSocket("ltx-e2e-in")
	outerSock := testutil.UniqueSocket("ltx-e2e-out")
	inner := tmux.Client{Socket: innerSock}
	outer := tmux.Client{Socket: outerSock}
	cache := t.TempDir()
	state := t.TempDir()

	shutdown := func() {
		testutil.KillServer(innerSock)
		testutil.KillServer(outerSock)
	}
	t.Cleanup(shutdown)

	dir := filepath.Join(state, "learn-tmux")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	seed := `{"lesson":"panes-create-move","step":2,"complete":false}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "progress-"+innerSock+".json"), []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}

	engines := func() string {
		out, _ := exec.Command("pgrep", "-f", "--", "engine --socket "+innerSock).Output()
		return strings.Join(strings.Fields(string(out)), " ")
	}
	// running waits for step 3 and for the server's engine to be the only one,
	// and returns the PIDs of the server and the engine.
	running := func(wantBuild string) (server, engine string) {
		t.Helper()
		waitFor(t, outer, "▶ Move up", false)
		waitFor(t, outer, "step 3/9", false)
		server, err := inner.Display("learn-tmux:", "#{pid}")
		if err != nil {
			t.Fatal(err)
		}
		if !testutil.Eventually(timeout, func() bool {
			engine, _, _ = inner.GlobalOption("@ltx_engine_pid")
			return engine != "0" && engines() == engine
		}) {
			t.Fatalf("engine processes = %q, @ltx_engine_pid = %q; want that one only", engines(), engine)
		}
		if v, _, _ := inner.GlobalOption("@ltx_build"); v != wantBuild {
			t.Fatalf("@ltx_build = %q, want %q", v, wantBuild)
		}
		// Steps 1 and 2 are set up: three panes.
		if out, err := inner.Display("learn-tmux:", "#{window_panes}"); err != nil || out != "3" {
			t.Fatalf("panes = %q (err %v), want 3", out, err)
		}
		return server, engine
	}
	// closed waits until no terminal is attached, then removes the outer server
	// so the next launch can start one.
	closed := func() {
		t.Helper()
		if !testutil.Eventually(timeout, func() bool {
			out, err := inner.Run("list-clients")
			return err == nil && out == ""
		}) {
			t.Fatal("the terminal is still attached")
		}
		testutil.KillServer(outerSock)
	}

	startLauncher(t, outer, oldBin, innerSock, cache, state)
	oldServer, oldEngine := running(oldID)

	// The terminal closes; the server and its engine stay.
	testutil.KillServer(outerSock)
	closed()

	// running also proves that the old engine has exited.
	startLauncher(t, outer, newBin, innerSock, cache, state)
	newServer, newEngine := running(newID)
	if newServer == oldServer {
		t.Fatalf("the new build kept the old server (PID %s)", oldServer)
	}
	if newEngine == oldEngine {
		t.Fatalf("the engine of the old build (PID %s) is still in charge", oldEngine)
	}

	send(t, outer, "C-b", "d")
	closed()
	startLauncher(t, outer, newBin, innerSock, cache, state)
	server, eng := running(newID)
	if server != newServer || eng != newEngine {
		t.Fatalf("the same build gave server %s and engine %s, want %s and %s", server, eng, newServer, newEngine)
	}

	shutdown()
	if !testutil.Eventually(10*time.Second, func() bool {
		return !pgrep(innerSock) && !pgrep(outerSock)
	}) {
		out, _ := exec.Command("pgrep", "-af", "--", "ltx-e2e").CombinedOutput()
		t.Fatalf("processes still running after cleanup:\n%s", out)
	}
}

// The practice file is typed the way the lesson spells it, under ~/.config, so
// HOME is a temporary directory too, and the shell one that reads nothing else
// from it.
func TestLessonSevenWithKeys(t *testing.T) {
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
	state := t.TempDir()
	home := t.TempDir()
	practice := filepath.Join(home, ".config", "learn-tmux", "tmux.conf")

	shutdown := func() {
		testutil.KillServer(innerSock)
		testutil.KillServer(outerSock)
	}
	t.Cleanup(shutdown)

	dir := filepath.Join(state, "learn-tmux")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	seed := `{"lesson":"config-basics","step":0,"complete":false}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "progress-"+innerSock+".json"), []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}

	startLauncher(t, outer, bin, innerSock, cache, state,
		"HOME='"+home+"'", "XDG_CONFIG_HOME='"+filepath.Join(home, ".config")+"'", "SHELL=/bin/sh")
	waitForPopupLine(t, outer, "Lesson 7: Config basics")
	waitFor(t, outer, "step 1/6", false)
	closePopup(t, outer)
	if _, err := os.Stat(practice); !os.IsNotExist(err) {
		t.Fatalf("the practice file exists before the learner wrote it: %v", err)
	}

	shell := func(line string) {
		t.Helper()
		send(t, outer, "-l", line)
		send(t, outer, "Enter")
	}
	next := func(done, task string) {
		t.Helper()
		waitFor(t, outer, done, false)
		send(t, outer, "C-b", "Enter")
		waitFor(t, outer, task, false)
	}
	const load = "source-file ~/.config/learn-tmux/tmux.conf"

	runAtPrompt(t, outer, "show -g status-position")
	waitFor(t, outer, "status-position bottom", false)
	waitFor(t, outer, "✓ Look it up", false)
	send(t, outer, "q")
	next("✓ Look it up", "▶ Try it live")

	runAtPrompt(t, outer, "set -g status-position top")
	next("✓ Try it live", "▶ Save it")

	shell(`printf '%s\n' '# status lines at the top' 'set -g status-position top' >> ~/.config/learn-tmux/tmux.conf`)
	next("✓ Save it", "▶ Set bottom in the file")

	shell(`sed -i.bak 's/top$/bottom/' ~/.config/learn-tmux/tmux.conf`)
	if !testutil.Eventually(timeout, func() bool {
		data, err := os.ReadFile(practice)
		return err == nil && strings.Contains(string(data), "status-position bottom\n")
	}) {
		t.Fatal("the file was not edited")
	}
	// The file alone is not enough: it has to be loaded.
	time.Sleep(3 * engine.PollInterval)
	waitFor(t, outer, "▶ Set bottom in the file", false)
	runAtPrompt(t, outer, load)
	next("✓ Set bottom in the file", "▶ Add a reload key")

	shell(`printf '%s\n' 'bind r source-file ~/.config/learn-tmux/tmux.conf \; display "config reloaded"' >> ~/.config/learn-tmux/tmux.conf`)
	next("✓ Add a reload key", "▶ Press it")

	runAtPrompt(t, outer, load)
	if !testutil.Eventually(timeout, func() bool {
		out, err := inner.Run("list-keys", "-T", "prefix", "r")
		return err == nil && strings.Contains(out, "source-file")
	}) {
		t.Fatal("prefix r was not bound by loading the file")
	}
	send(t, outer, "C-b", "r")
	waitForLine(t, outer, "config reloaded", false)
	waitFor(t, outer, "✓ Press it", false)
	send(t, outer, "C-b", "Enter")
	waitFor(t, outer, "Lesson complete", false)
	waitFor(t, outer, "all lessons done", false)

	shutdown()
	if !testutil.Eventually(10*time.Second, func() bool {
		return !pgrep(innerSock) && !pgrep(outerSock)
	}) {
		out, _ := exec.Command("pgrep", "-af", "--", "ltx-e2e").CombinedOutput()
		t.Fatalf("processes still running after cleanup:\n%s", out)
	}
}

func TestPracticeConfigLoadsAtStart(t *testing.T) {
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
	state := t.TempDir()

	shutdown := func() {
		testutil.KillServer(innerSock)
		testutil.KillServer(outerSock)
	}
	t.Cleanup(shutdown)

	practice := filepath.Join(configHome(state), "learn-tmux", "tmux.conf")
	if err := os.MkdirAll(filepath.Dir(practice), 0o755); err != nil {
		t.Fatal(err)
	}
	const text = "set -g status-position top\nset -g status on\n"
	if err := os.WriteFile(practice, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}

	startLauncher(t, outer, bin, innerSock, cache, state)
	waitForPopupLine(t, outer, "Tour: how this tutorial works")
	closePopup(t, outer)
	waitFor(t, outer, "step 1/4", false)
	for name, want := range map[string]string{"status-position": "top", "status": "3"} {
		if got, err := inner.Run("show-options", "-gv", name); err != nil || got != want {
			t.Errorf("%s = %q (err %v), want %q", name, got, err, want)
		}
	}
	if data, err := os.ReadFile(practice); err != nil || string(data) != text {
		t.Errorf("practice file = %q (err %v), want it untouched", data, err)
	}

	shutdown()
	if !testutil.Eventually(10*time.Second, func() bool {
		return !pgrep(innerSock) && !pgrep(outerSock)
	}) {
		out, _ := exec.Command("pgrep", "-af", "--", "ltx-e2e").CombinedOutput()
		t.Fatalf("processes still running after cleanup:\n%s", out)
	}
}
