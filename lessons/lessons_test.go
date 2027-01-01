package lessons_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/shalva-chkuaselidze/learn-tmux/internal/engine"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/lesson"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/testutil"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/tmux"
	"github.com/shalva-chkuaselidze/learn-tmux/lessons"
)

func TestEmbeddedLessonsLoad(t *testing.T) {
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) == 0 {
		t.Fatal("no embedded lessons")
	}
}

func TestLessonOrderAndSkippable(t *testing.T) {
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) != 8 || ls[0].ID != "tour" || ls[1].ID != "prefix-and-prompt" || ls[2].ID != "panes-create-move" || ls[3].ID != "panes-arrange" || ls[4].ID != "windows" || ls[5].ID != "sessions" || ls[6].ID != "copy-mode" || ls[7].ID != "config-basics" {
		var ids []string
		for _, l := range ls {
			ids = append(ids, l.ID)
		}
		t.Fatalf("lesson order = %v, want [tour prefix-and-prompt panes-create-move panes-arrange windows sessions copy-mode config-basics]", ids)
	}
	for _, l := range ls {
		if want := l.ID == "tour"; l.Skippable != want {
			t.Errorf("lesson %s: Skippable = %v, want %v", l.ID, l.Skippable, want)
		}
		for i, s := range l.Steps {
			if n := utf8.RuneCountInString(s.Task); n > 76 {
				t.Errorf("lesson %s step %d: task has %d characters, want at most 76", l.ID, i+1, n)
			}
		}
	}
	if n := len(ls[1].Steps); n != 5 {
		t.Errorf("lesson 1 has %d steps, want 5", n)
	}
	if n := len(ls[2].Steps); n != 9 {
		t.Errorf("lesson 2 has %d steps, want 9", n)
	}
	if n := len(ls[3].Steps); n != 6 {
		t.Errorf("lesson 3 has %d steps, want 6", n)
	}
	if n := len(ls[4].Steps); n != 8 {
		t.Errorf("lesson 4 has %d steps, want 8", n)
	}
	if n := len(ls[5].Steps); n != 6 {
		t.Errorf("lesson 5 has %d steps, want 6", n)
	}
	if n := len(ls[6].Steps); n != 7 {
		t.Errorf("lesson 6 has %d steps, want 7", n)
	}
	if n := len(ls[7].Steps); n != 6 {
		t.Errorf("lesson 7 has %d steps, want 6", n)
	}
	if want := "Lesson 7: Config basics"; ls[7].Title != want {
		t.Errorf("lesson 7 title = %q, want %q", ls[7].Title, want)
	}
}

// startServer is a server with a practice config of its own, which does not
// exist yet.
func startServer(t *testing.T) (c tmux.Client, config string) {
	t.Helper()
	c = testutil.StartServer(t, "learn-tmux")
	config = filepath.Join(t.TempDir(), "tmux.conf")
	if err := c.SetGlobalOption(engine.OptConfig, config); err != nil {
		t.Fatal(err)
	}
	return c, config
}

// stepDone is the engine's verdict on s, as "0" or "1". A check must itself
// expand to one of the two: anything else is a broken format that would merely
// never pass.
func stepDone(t *testing.T, c tmux.Client, s lesson.Step, config string) string {
	t.Helper()
	if s.Check != "" {
		v, err := c.Display("learn-tmux:", s.Check)
		if err != nil {
			t.Fatalf("check of %q: %v", s.Task, err)
		}
		if v != "0" && v != "1" {
			t.Fatalf("check of %q = %q, want 0 or 1", s.Task, v)
		}
	}
	done, err := engine.StepDone(c, "learn-tmux:", s, config)
	if err != nil {
		t.Fatalf("step %q: %v", s.Task, err)
	}
	if done {
		return "1"
	}
	return "0"
}

// Every step must be not done before its solution and done after, with the
// solutions of earlier steps applied in order.
func TestEveryStepIsProven(t *testing.T) {
	testutil.RequireTmux(t)
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range ls {
		t.Run(l.ID, func(t *testing.T) {
			c, config := startServer(t)
			for i, s := range l.Steps {
				if before := stepDone(t, c, s, config); before != "0" {
					t.Fatalf("step %d (%s): check before solution = %q, want 0", i+1, s.Task, before)
				}
				for _, cmd := range s.Solution {
					if _, err := c.Run(cmd...); err != nil {
						t.Fatalf("step %d: solution %v: %v", i+1, cmd, err)
					}
				}
				if after := stepDone(t, c, s, config); after != "1" {
					t.Fatalf("step %d (%s): check after solution = %q, want 1", i+1, s.Task, after)
				}
			}
		})
	}
}

// In the 3-pane layout of lesson 2 (left pane L, top right TR, bottom right
// BR), the position checks of steps 3, 4 and 7 must each match exactly their
// own pane.
func TestPanePositionChecks(t *testing.T) {
	testutil.RequireTmux(t)
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	var l lesson.Lesson
	for _, cand := range ls {
		if cand.ID == "panes-create-move" {
			l = cand
		}
	}
	if len(l.Steps) != 9 {
		t.Fatalf("lesson panes-create-move has %d steps, want 9", len(l.Steps))
	}
	// Step numbers are 1-based in the lesson text; indexes here are 0-based.
	checks := map[string]string{
		"TR": l.Steps[2].Check,
		"L":  l.Steps[3].Check,
		"BR": l.Steps[6].Check,
	}
	c := testutil.StartServer(t, "learn-tmux")
	for _, args := range [][]string{{"split-window", "-h"}, {"split-window", "-v"}} {
		if _, err := c.Run(args...); err != nil {
			t.Fatal(err)
		}
	}
	// Pane indexes in layout order: 0 is L, 1 is TR, 2 is BR.
	for pane, name := range []string{"L", "TR", "BR"} {
		if _, err := c.Run("select-pane", "-t", fmt.Sprintf(":.%d", pane)); err != nil {
			t.Fatal(err)
		}
		for checkName, format := range checks {
			got, err := c.Display("learn-tmux:", format)
			if err != nil {
				t.Fatalf("active %s: check for %s: %v", name, checkName, err)
			}
			if want := checkName == name; (got == "1") != want {
				t.Errorf("active pane %s: check for %s = %q, want match = %v", name, checkName, got, want)
			}
		}
	}
}

// Every mention of the prefix in a task must name the physical key, and the
// tour's tasks must all mention it.
func TestTasksNamePrefixKey(t *testing.T) {
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	foundTour := false
	for _, l := range ls {
		if l.ID == "tour" {
			foundTour = true
		}
		for i, s := range l.Steps {
			// Case-insensitive on purpose: "Prefix" must fail too, because the
			// required spelling is a lowercase `prefix (Ctrl+b)`.
			if strings.Count(strings.ToLower(s.Task), "prefix") != strings.Count(s.Task, "prefix (Ctrl+b)") {
				t.Errorf("%s step %d: task %q: every \"prefix\" must be followed by \" (Ctrl+b)\"", l.ID, i+1, s.Task)
			}
			if l.ID == "tour" && !strings.Contains(s.Task, "prefix (Ctrl+b)") {
				t.Errorf("%s step %d: task %q must contain \"prefix (Ctrl+b)\"", l.ID, i+1, s.Task)
			}
		}
	}
	if !foundTour {
		t.Error(`lesson "tour" not found: the rule that its tasks name the prefix key checked nothing`)
	}
}

// Resuming at step k on a new server replays the restore commands of steps
// 0..k-1. Whatever that builds must leave step k not done and let step k's
// solution make it done, for every step of every lesson.
func TestEveryStepIsProvenAfterRestore(t *testing.T) {
	testutil.RequireTmux(t)
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range ls {
		for k, s := range l.Steps {
			t.Run(fmt.Sprintf("%s/step %d", l.ID, k+1), func(t *testing.T) {
				c, config := startServer(t)
				for i, prev := range l.Steps[:k] {
					for _, cmd := range prev.RestoreCommands() {
						if _, err := c.Run(cmd...); err != nil {
							t.Fatalf("restore of step %d: %v: %v", i+1, cmd, err)
						}
					}
				}
				if before := stepDone(t, c, s, config); before != "0" {
					t.Fatalf("check after restoring steps 1..%d = %q, want 0", k, before)
				}
				for _, cmd := range s.Solution {
					if _, err := c.Run(cmd...); err != nil {
						t.Fatalf("solution %v: %v", cmd, err)
					}
				}
				if after := stepDone(t, c, s, config); after != "1" {
					t.Fatalf("check after solution = %q, want 1", after)
				}
			})
		}
	}
}

// Lesson 3's checks must match only their own state: step 4 and 5 only their
// own layout preset, step 1 only the split order of lesson 2, step 3 only a
// real swap, and the resize steps behave the same at every window size.
func TestLessonThreeChecks(t *testing.T) {
	testutil.RequireTmux(t)
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	var l lesson.Lesson
	for _, cand := range ls {
		if cand.ID == "panes-arrange" {
			l = cand
		}
	}
	if len(l.Steps) != 6 {
		t.Fatalf("lesson panes-arrange has %d steps, want 6", len(l.Steps))
	}
	// Step numbers are 1-based in the lesson text; indexes here are 0-based.
	step := func(n int) lesson.Step { return l.Steps[n-1] }

	run := func(t *testing.T, c tmux.Client, cmds ...[]string) {
		t.Helper()
		for _, cmd := range cmds {
			if _, err := c.Run(cmd...); err != nil {
				t.Fatalf("%v: %v", cmd, err)
			}
		}
	}
	check := func(t *testing.T, c tmux.Client, n int, want string, when string) {
		t.Helper()
		got, err := c.Display("learn-tmux:", step(n).Check)
		if err != nil {
			t.Fatalf("step %d check %s: %v", n, when, err)
		}
		if got != want {
			t.Errorf("step %d check %s = %q, want %q", n, when, got, want)
		}
	}
	splits := [][]string{{"split-window", "-h"}, {"split-window", "-v"}}
	flag := func(b bool) string {
		if b {
			return "1"
		}
		return "0"
	}

	t.Run("layouts", func(t *testing.T) {
		c := testutil.StartServer(t, "learn-tmux")
		run(t, c, splits...)
		for _, preset := range []string{"even-horizontal", "even-vertical", "main-horizontal", "main-vertical", "tiled"} {
			run(t, c, []string{"select-layout", preset})
			check(t, c, 4, flag(preset == "even-horizontal"), "in "+preset)
			check(t, c, 5, flag(preset == "tiled"), "in "+preset)
		}
	})

	t.Run("setup shape", func(t *testing.T) {
		c := testutil.StartServer(t, "learn-tmux")
		// The wrong split order, widened the same way, is not lesson 2's shape.
		run(t, c, []string{"split-window", "-v"}, []string{"split-window", "-h"}, []string{"resize-pane", "-L", "5"})
		check(t, c, 1, "0", "after splitting in the wrong order")
	})

	t.Run("swap", func(t *testing.T) {
		build := func(t *testing.T) tmux.Client {
			c := testutil.StartServer(t, "learn-tmux")
			run(t, c, step(1).Solution...)
			run(t, c, step(2).Solution...)
			check(t, c, 3, "0", "before the swap")
			return c
		}
		t.Run("swap-pane", func(t *testing.T) {
			c := build(t)
			run(t, c, []string{"swap-pane", "-U"})
			check(t, c, 3, "1", "after swap-pane -U")
		})
		t.Run("focus only", func(t *testing.T) {
			c := build(t)
			run(t, c, []string{"select-pane", "-U"})
			check(t, c, 3, "0", "after only moving the focus up")
		})
	})

	t.Run("resize", func(t *testing.T) {
		for _, size := range [][]string{{"-x", "80", "-y", "24"}, {"-x", "200", "-y", "50"}} {
			t.Run(size[1]+"x"+size[3], func(t *testing.T) {
				c := testutil.StartServer(t, "learn-tmux", size...)
				run(t, c, splits...)
				check(t, c, 1, "0", "right after the splits")
				check(t, c, 2, "0", "right after the splits")
				// One press is not "a few": the margin keeps the check at 0.
				run(t, c, []string{"resize-pane", "-L", "1"})
				check(t, c, 1, "0", "after resize-pane -L 1")
				run(t, c, []string{"resize-pane", "-L", "4"})
				check(t, c, 1, "1", "after resize-pane -L 5 in total")
				check(t, c, 2, "0", "after resize-pane -L 5 in total")
				run(t, c, []string{"resize-pane", "-R", "10"})
				check(t, c, 1, "0", "after a further resize-pane -R 10")
				check(t, c, 2, "1", "after a further resize-pane -R 10")
			})
		}
	})
}

// Lesson 4's checks must match only their own state: step 1 only two new
// windows, step 2 only the name asked for, step 6 only once the list is closed,
// and step 7 only with notes itself at window 0.
func TestLessonFourChecks(t *testing.T) {
	testutil.RequireTmux(t)
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	var l lesson.Lesson
	for _, cand := range ls {
		if cand.ID == "windows" {
			l = cand
		}
	}
	if len(l.Steps) != 8 {
		t.Fatalf("lesson windows has %d steps, want 8", len(l.Steps))
	}

	run := func(t *testing.T, c tmux.Client, cmds ...[]string) {
		t.Helper()
		for _, cmd := range cmds {
			if _, err := c.Run(cmd...); err != nil {
				t.Fatalf("%v: %v", cmd, err)
			}
		}
	}
	// Step numbers are 1-based in the lesson text.
	check := func(t *testing.T, c tmux.Client, n int, want string, when string) {
		t.Helper()
		got, err := c.Display("learn-tmux:", l.Steps[n-1].Check)
		if err != nil {
			t.Fatalf("step %d check %s: %v", n, when, err)
		}
		if got != want {
			t.Errorf("step %d check %s = %q, want %q", n, when, got, want)
		}
	}
	// after returns a server on which the solutions of steps 1..n have run.
	after := func(t *testing.T, n int) tmux.Client {
		t.Helper()
		c := testutil.StartServer(t, "learn-tmux")
		for _, s := range l.Steps[:n] {
			run(t, c, s.Solution...)
		}
		return c
	}

	t.Run("count", func(t *testing.T) {
		c := after(t, 1)
		check(t, c, 1, "1", "with three windows")
		run(t, c, []string{"new-window"})
		check(t, c, 1, "0", "with four windows")
	})

	t.Run("name", func(t *testing.T) {
		c := after(t, 1)
		// The new name typed after the prompt's text, without clearing it.
		run(t, c, []string{"rename-window", "zshnotes"})
		check(t, c, 2, "0", "after rename-window zshnotes")
	})

	t.Run("list open", func(t *testing.T) {
		c := after(t, 5)
		run(t, c, []string{"select-window", "-t", ":2"}, []string{"choose-tree", "-Zw"})
		check(t, c, 6, "0", "with the list open on notes")
		// Without an attached client the list takes no keys (q included), so
		// the mode is ended by command.
		run(t, c, []string{"copy-mode", "-q"})
		check(t, c, 6, "1", "after the list is closed")
	})

	t.Run("swap", func(t *testing.T) {
		c := after(t, 6)
		run(t, c, []string{"swap-window", "-s", ":1", "-t", ":0"})
		check(t, c, 7, "0", "with another window moved to the front")
	})
}

// Lesson 5's checks must match only their own state: step 2 only the name asked
// for, steps 3 and 4 only their own session, and step 5 only once the learner
// has both left and come back.
func TestLessonFiveChecks(t *testing.T) {
	testutil.RequireTmux(t)
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	var l lesson.Lesson
	for _, cand := range ls {
		if cand.ID == "sessions" {
			l = cand
		}
	}
	if len(l.Steps) != 6 {
		t.Fatalf("lesson sessions has %d steps, want 6", len(l.Steps))
	}

	run := func(t *testing.T, c tmux.Client, cmds ...[]string) {
		t.Helper()
		for _, cmd := range cmds {
			if _, err := c.Run(cmd...); err != nil {
				t.Fatalf("%v: %v", cmd, err)
			}
		}
	}
	// Step numbers are 1-based in the lesson text.
	check := func(t *testing.T, c tmux.Client, n int, want string, when string) {
		t.Helper()
		got, err := c.Display("learn-tmux:", l.Steps[n-1].Check)
		if err != nil {
			t.Fatalf("step %d check %s: %v", n, when, err)
		}
		if got != want {
			t.Errorf("step %d check %s = %q, want %q", n, when, got, want)
		}
	}
	// after returns a server on which the restores of steps 1..n have run.
	after := func(t *testing.T, n int) tmux.Client {
		t.Helper()
		c := testutil.StartServer(t, "learn-tmux")
		for _, s := range l.Steps[:n] {
			run(t, c, s.RestoreCommands()...)
		}
		return c
	}
	set := func(name, value string) []string { return []string{"set-option", "-g", name, value} }

	t.Run("name", func(t *testing.T) {
		c := after(t, 1)
		run(t, c, []string{"rename-session", "-t", "=1", "wrok"})
		check(t, c, 2, "0", "after renaming to wrok")
	})

	t.Run("switched", func(t *testing.T) {
		c := after(t, 2)
		run(t, c, set("@ltx_switched", "work"))
		check(t, c, 3, "0", "after switching to work")
		run(t, c, set("@ltx_switched", "learn-tmux"))
		check(t, c, 4, "0", "after switching to learn-tmux")
	})

	t.Run("detached only", func(t *testing.T) {
		c := after(t, 4)
		run(t, c, set("@ltx_detached", "1"))
		check(t, c, 5, "0", "while the learner is away")
	})

	t.Run("attached only", func(t *testing.T) {
		c := after(t, 4)
		run(t, c, set("@ltx_attached", "1"))
		check(t, c, 5, "0", "after attaching without detaching")
	})
}

// Lesson 6's checks must match only their own state: step 1 only scrolled back
// in a long history, step 2 only on a searched 500, step 3 only with exactly
// that line selected, and the copy and paste steps only their own mark.
func TestLessonSixChecks(t *testing.T) {
	testutil.RequireTmux(t)
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	var l lesson.Lesson
	for _, cand := range ls {
		if cand.ID == "copy-mode" {
			l = cand
		}
	}
	if len(l.Steps) != 7 {
		t.Fatalf("lesson copy-mode has %d steps, want 7", len(l.Steps))
	}

	run := func(t *testing.T, c tmux.Client, cmds ...[]string) {
		t.Helper()
		for _, cmd := range cmds {
			if _, err := c.Run(cmd...); err != nil {
				t.Fatalf("%v: %v", cmd, err)
			}
		}
	}
	// Step numbers are 1-based in the lesson text.
	check := func(t *testing.T, c tmux.Client, n int, want string, when string) {
		t.Helper()
		got, err := c.Display("learn-tmux:", l.Steps[n-1].Check)
		if err != nil {
			t.Fatalf("step %d check %s: %v", n, when, err)
		}
		if got != want {
			t.Errorf("step %d check %s = %q, want %q", n, when, got, want)
		}
	}
	// state fails the test unless the server is in the state a case is about.
	state := func(t *testing.T, c tmux.Client, format, want string) {
		t.Helper()
		got, err := c.Display("learn-tmux:", format)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("%s = %q, want %q", format, got, want)
		}
	}
	// after returns a server on which the solutions of steps 1..n have run.
	after := func(t *testing.T, n int) tmux.Client {
		t.Helper()
		c := testutil.StartServer(t, "learn-tmux")
		for _, s := range l.Steps[:n] {
			run(t, c, s.Solution...)
		}
		return c
	}
	// x is a copy-mode command.
	x := func(args ...string) []string {
		return append([]string{"send-keys", "-t", "learn-tmux:", "-X"}, args...)
	}
	set := func(name, value string) []string { return []string{"set-option", "-g", name, value} }
	// Step 1's solution is respawn, wait, copy-mode and page-up.
	fill := l.Steps[0].Solution

	t.Run("not scrolled", func(t *testing.T) {
		c := after(t, 0)
		run(t, c, fill[:3]...)
		state(t, c, "#{pane_mode} #{scroll_position}", "copy-mode 0")
		check(t, c, 1, "0", "in copy mode before scrolling")
	})

	t.Run("short history", func(t *testing.T) {
		c := after(t, 0)
		wait := []string{fill[1][0], strings.Replace(fill[1][1], "grep -qx 1000 ", "grep -qx 100 ", 1)}
		run(t, c, []string{"respawn-pane", "-k", "-t", "learn-tmux:", "seq 100; exec sh"}, wait)
		run(t, c, fill[2:]...)
		state(t, c, "#{&&:#{e|>:#{scroll_position},0},#{e|<:#{history_size},500}}", "1")
		check(t, c, 1, "0", "scrolled in a short history")
	})

	t.Run("no search", func(t *testing.T) {
		c := after(t, 1)
		run(t, c, x("history-top"), x("-N", "499", "cursor-down"))
		state(t, c, "#{copy_cursor_word}", "500")
		check(t, c, 2, "0", "on 500 without a search")
	})

	t.Run("moved off the match", func(t *testing.T) {
		c := after(t, 2)
		run(t, c, x("cursor-down"))
		check(t, c, 2, "0", "a line below the match")
	})

	t.Run("part of the line", func(t *testing.T) {
		c := after(t, 2)
		run(t, c, x("begin-selection"), x("-N", "2", "cursor-right"))
		check(t, c, 3, "0", "with 50 selected")
	})

	t.Run("right to left", func(t *testing.T) {
		c := after(t, 2)
		run(t, c, x("end-of-line"), x("begin-selection"), x("start-of-line"))
		check(t, c, 3, "1", "with 500 selected right to left")
	})

	// From the start of 500 to the end of 501, made upwards so that the cursor
	// ends on 500 and only the two lines tell it apart.
	t.Run("two lines", func(t *testing.T) {
		c := after(t, 2)
		run(t, c, x("cursor-down"), x("end-of-line"), x("begin-selection"), x("cursor-up"), x("start-of-line"))
		state(t, c, "#{copy_cursor_line} #{selection_start_x} #{selection_end_x}", "500 3 0")
		check(t, c, 3, "0", "with two lines selected")
	})

	t.Run("another line", func(t *testing.T) {
		c := after(t, 2)
		run(t, c, x("cursor-up"), x("start-of-line"), x("begin-selection"), x("end-of-line"))
		state(t, c, "#{copy_cursor_line} #{selection_present}", "499 1")
		check(t, c, 3, "0", "with line 499 selected")
	})

	t.Run("left without copying", func(t *testing.T) {
		c := after(t, 3)
		run(t, c, x("cancel"))
		check(t, c, 4, "0", "after leaving copy mode without a copy")
		run(t, c, set("@ltx_copied", "copy-pipe-end-of-line-and-cancel"))
		check(t, c, 4, "0", "with the mark of another copy")
	})

	t.Run("still in copy mode", func(t *testing.T) {
		c := after(t, 3)
		run(t, c, set("@ltx_copied", "copy-pipe-and-cancel"))
		check(t, c, 4, "0", "with the mark but still in copy mode")
	})

	t.Run("pasted from the list", func(t *testing.T) {
		c := after(t, 4)
		run(t, c, set("@ltx_pasted", "named"))
		check(t, c, 5, "1", "after a paste from the list")
	})

	t.Run("selection copy for line copy", func(t *testing.T) {
		c := after(t, 5)
		state(t, c, "#{@ltx_copied} #{pane_in_mode}", "copy-pipe-and-cancel 0")
		check(t, c, 6, "0", "with step 4's mark")
	})

	t.Run("newest buffer for the list", func(t *testing.T) {
		c := after(t, 6)
		run(t, c, set("@ltx_pasted", "top"))
		check(t, c, 7, "0", "after pasting the newest buffer")
	})
}

// Lesson 7's checks must match only their own state: only lines that tmux would
// run, the live value as well as the file for step 4, and only the learner's own
// show and display.
func TestLessonSevenChecks(t *testing.T) {
	testutil.RequireTmux(t)
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	var l lesson.Lesson
	for _, cand := range ls {
		if cand.ID == "config-basics" {
			l = cand
		}
	}
	if len(l.Steps) != 6 {
		t.Fatalf("lesson config-basics has %d steps, want 6", len(l.Steps))
	}
	c, config := startServer(t)
	set := func(name, value string) {
		t.Helper()
		if err := c.SetGlobalOption(name, value); err != nil {
			t.Fatal(err)
		}
	}
	// Step numbers are 1-based in the lesson text.
	check := func(n int, want, when string) {
		t.Helper()
		if got := stepDone(t, c, l.Steps[n-1], config); got != want {
			t.Errorf("step %d %s: done = %q, want %q", n, when, got, want)
		}
	}
	file := func(n int, want, text string) {
		t.Helper()
		if err := os.WriteFile(config, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		check(n, want, fmt.Sprintf("with the file %q", text))
	}

	check(1, "0", "before any show")
	set("@ltx_shown", "-g prefix")
	check(1, "0", "after showing another option")
	set("@ltx_shown", "-g status-position")
	check(1, "1", "after showing status-position")

	// A restarted step 2 must not pass on a bar that is already at the top.
	set("status-position", "top")
	for _, cmd := range l.Steps[0].RestoreCommands() {
		if _, err := c.Run(cmd...); err != nil {
			t.Fatalf("restore of step 1: %v: %v", cmd, err)
		}
	}
	check(2, "0", "after the restore of step 1")

	// The value may be quoted; a mismatched or unclosed quote is rejected.
	const comment = "# the bar\n"
	set("status-position", "top")
	for _, line := range []string{
		`set -g status-position 'top'`,
		`set -g status-position "top"`,
		`set -g status-position "top" # up there`,
		"set -g status-position top",
		"set-option -g status-position top",
		"set -gq status-position top",
		"set -q -g status-position top",
		"  set   -g   status-position    top  ",
		"set -g status-position top # up there",
	} {
		file(3, "1", comment+line+"\n")
	}
	for _, line := range []string{
		"# set -g status-position top",
		"set status-position top",
		"set -q status-position top",
		"set -g status-position bottom",
		"set -g status-position",
		`set -g status-position 'top"`,
		`set -g status-position "top'`,
		`set -g status-position 'top`,
		`set -g status-position top"`,
	} {
		file(3, "0", comment+line+"\n")
	}
	file(3, "0", "set -g status-position top\n")
	file(3, "0", "set -g status-position top # a comment, but not a comment line\n")

	const bottom = "set -g status-position bottom\n"
	set("status-position", "bottom")
	file(4, "0", comment+"set -g status-position top\n")
	file(4, "0", "# "+bottom)
	file(4, "0", "set status-position bottom\n")
	file(4, "1", bottom)
	file(4, "1", "set-option -gq status-position bottom # down\n")
	file(4, "1", "set -g status-position 'bottom'\n")
	file(4, "1", `set -g status-position "bottom"`+"\n")
	file(4, "0", `set -g status-position 'bottom"`+"\n")
	file(4, "0", `set -g status-position "bottom`+"\n")
	// The line in the file, not loaded yet.
	set("status-position", "top")
	file(4, "0", bottom)

	for _, line := range []string{
		"bind r source-file ~/x.conf",
		`bind r source-file ~/x.conf \; display "config reloaded"`,
		"bind-key r source-file ~/x.conf",
		"bind -r r source-file ~/x.conf",
		"  bind   r   source-file ~/x.conf",
		"bind r source ~/x.conf",
		`bind r display hi \; source-file ~/x.conf`,
	} {
		file(5, "1", line+"\n")
	}
	for _, line := range []string{
		"# bind r source-file ~/x.conf",
		"bind r display hi",
		"bind r display hi # source-file ~/x.conf",
		"bind R source-file ~/x.conf",
		"bind -n r source-file ~/x.conf",
		"bind e source-file ~/x.conf",
		"source-file ~/x.conf",
	} {
		file(5, "0", line+"\n")
	}

	check(6, "0", "before any display")
	set("@ltx_displayed", "Finish this step first")
	check(6, "0", "after another message")
	set("@ltx_displayed", "config reloaded")
	check(6, "1", "after the reload message")
	set("@ltx_displayed", "Reloaded!")
	check(6, "1", "after a capitalized message")
}
