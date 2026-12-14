package lessons_test

import (
	"testing"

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
