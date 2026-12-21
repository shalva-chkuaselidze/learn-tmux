package lessons_test

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Cptnprice/learn-tmux/internal/lesson"
	"github.com/Cptnprice/learn-tmux/internal/testutil"
	"github.com/Cptnprice/learn-tmux/lessons"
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
	if len(ls) != 3 || ls[0].ID != "tour" || ls[1].ID != "prefix-and-prompt" || ls[2].ID != "panes-create-move" {
		var ids []string
		for _, l := range ls {
			ids = append(ids, l.ID)
		}
		t.Fatalf("lesson order = %v, want [tour prefix-and-prompt panes-create-move]", ids)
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
}

// Every step's check must be 0 before its solution and 1 after, with the
// solutions of earlier steps applied in order.
func TestEveryStepIsProven(t *testing.T) {
	testutil.RequireTmux(t)
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range ls {
		t.Run(l.ID, func(t *testing.T) {
			c := testutil.StartServer(t, "learn-tmux")
			for i, s := range l.Steps {
				before, err := c.Display("learn-tmux:", s.Check)
				if err != nil {
					t.Fatalf("step %d: check before: %v", i+1, err)
				}
				if before != "0" {
					t.Fatalf("step %d (%s): check before solution = %q, want 0", i+1, s.Task, before)
				}
				for _, cmd := range s.Solution {
					if _, err := c.Run(cmd...); err != nil {
						t.Fatalf("step %d: solution %v: %v", i+1, cmd, err)
					}
				}
				after, err := c.Display("learn-tmux:", s.Check)
				if err != nil {
					t.Fatalf("step %d: check after: %v", i+1, err)
				}
				if after != "1" {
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
// 0..k-1. Whatever that builds must make step k's check 0 and let step k's
// solution make it 1, for every step of every lesson.
func TestEveryStepIsProvenAfterRestore(t *testing.T) {
	testutil.RequireTmux(t)
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range ls {
		for k, s := range l.Steps {
			t.Run(fmt.Sprintf("%s/step %d", l.ID, k+1), func(t *testing.T) {
				c := testutil.StartServer(t, "learn-tmux")
				for i, prev := range l.Steps[:k] {
					for _, cmd := range prev.RestoreCommands() {
						if _, err := c.Run(cmd...); err != nil {
							t.Fatalf("restore of step %d: %v: %v", i+1, cmd, err)
						}
					}
				}
				before, err := c.Display("learn-tmux:", s.Check)
				if err != nil {
					t.Fatalf("check before: %v", err)
				}
				if before != "0" {
					t.Fatalf("check after restoring steps 1..%d = %q, want 0", k, before)
				}
				for _, cmd := range s.Solution {
					if _, err := c.Run(cmd...); err != nil {
						t.Fatalf("solution %v: %v", cmd, err)
					}
				}
				after, err := c.Display("learn-tmux:", s.Check)
				if err != nil {
					t.Fatalf("check after: %v", err)
				}
				if after != "1" {
					t.Fatalf("check after solution = %q, want 1", after)
				}
			})
		}
	}
}
