package engine

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Cptnprice/learn-tmux/internal/lesson"
	"github.com/Cptnprice/learn-tmux/internal/testutil"
	"github.com/Cptnprice/learn-tmux/internal/tmux"
	"github.com/Cptnprice/learn-tmux/lessons"
)

type fixture struct {
	t   *testing.T
	c   tmux.Client
	e   *Engine
	now time.Time
}

func newFixture(t *testing.T, ls []lesson.Lesson) *fixture {
	t.Helper()
	c := testutil.StartServer(t, Session)
	if err := c.SetGlobalOption("status", "3"); err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, c: c, now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	f.e = New(c, ls)
	f.e.now = func() time.Time { return f.now }
	return f
}

func (f *fixture) tick() {
	f.t.Helper()
	if err := f.e.Tick(); err != nil {
		f.t.Fatalf("Tick: %v", err)
	}
}

func (f *fixture) opt(name string) string {
	f.t.Helper()
	v, _, err := f.c.GlobalOption(name)
	if err != nil {
		f.t.Fatal(err)
	}
	return v
}

func (f *fixture) solve(s lesson.Step) {
	f.t.Helper()
	for _, cmd := range s.Solution {
		if _, err := f.c.Run(cmd...); err != nil {
			f.t.Fatalf("solution %v: %v", cmd, err)
		}
	}
}

func (f *fixture) wantTask(substr string) {
	f.t.Helper()
	if got := f.opt(StatusTaskOpt); !strings.Contains(got, substr) {
		f.t.Fatalf("status line 1 = %q, want it to contain %q", got, substr)
	}
}

func loadDemo(t *testing.T) lesson.Lesson {
	t.Helper()
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	return ls[0]
}

func TestAdvanceFlow(t *testing.T) {
	demo := loadDemo(t)
	f := newFixture(t, []lesson.Lesson{demo})

	// Before the solution: step 1 task, not done.
	f.tick()
	f.wantTask("▶ " + Escape(demo.Steps[0].Task))
	if got := f.opt(OptDone); got != "0" {
		t.Fatalf("done = %q, want 0", got)
	}
	if got := f.opt(OptLesson); got != demo.ID {
		t.Fatalf("lesson = %q", got)
	}
	if got := f.opt(OptPID); got != strconv.Itoa(os.Getpid()) {
		t.Fatalf("engine pid = %q", got)
	}
	if got := f.opt(StatusInfoOpt); !strings.Contains(got, "step 1/4") || !strings.Contains(got, "prefix (Ctrl+b), then T (Shift+t): open lesson") {
		t.Fatalf("info line = %q", got)
	}

	// A tick with no change keeps the same state.
	f.tick()
	f.wantTask("▶ " + Escape(demo.Steps[0].Task))

	// After the solution: done line with countdown.
	f.solve(demo.Steps[0])
	f.tick()
	f.wantTask("✓ " + Escape(demo.Steps[0].Task))
	if got := f.opt(OptDone); got != "1" {
		t.Fatalf("done = %q, want 1", got)
	}
	if got := f.opt(StatusInfoOpt); !strings.Contains(got, "next step in 30s") {
		t.Fatalf("info line = %q, want countdown 30s", got)
	}
	for _, want := range []string{
		"#[nodim,bg=yellow,fg=black,bold] next step in ",
		"prefix (Ctrl+b), then Enter: continue now",
	} {
		if got := f.opt(StatusInfoOpt); !strings.Contains(got, want) {
			t.Fatalf("done info line = %q, want it to contain %q", got, want)
		}
	}

	// 29 s later: still step 1, countdown updated.
	f.now = f.now.Add(29 * time.Second)
	f.tick()
	f.wantTask("✓ " + Escape(demo.Steps[0].Task))
	if got := f.opt(StatusInfoOpt); !strings.Contains(got, "next step in 1s") {
		t.Fatalf("info line = %q, want countdown 1s", got)
	}
	if got := f.opt(OptStep); got != "0" {
		t.Fatalf("step = %q, want 0", got)
	}

	// At 30 s: step 2.
	f.now = f.now.Add(time.Second)
	f.tick()
	f.wantTask("▶ " + Escape(demo.Steps[1].Task))
	if f.opt(OptStep) != "1" || f.opt(OptDone) != "0" {
		t.Fatalf("step=%q done=%q, want 1 and 0", f.opt(OptStep), f.opt(OptDone))
	}

	// A request on a step that is not done is ignored and cleared.
	if err := f.c.SetGlobalOption(OptAdvance, "1"); err != nil {
		t.Fatal(err)
	}
	f.tick()
	if f.opt(OptStep) != "1" {
		t.Fatalf("step = %q after ignored request, want 1", f.opt(OptStep))
	}
	if _, set, _ := f.c.GlobalOption(OptAdvance); set {
		t.Fatal("advance request not cleared")
	}
	f.wantTask("▶ " + Escape(demo.Steps[1].Task))

	// A request on a done step advances at once and is cleared.
	f.solve(demo.Steps[1])
	f.tick()
	f.wantTask("✓ " + Escape(demo.Steps[1].Task))
	if err := f.c.SetGlobalOption(OptAdvance, "1"); err != nil {
		t.Fatal(err)
	}
	f.tick()
	f.wantTask("▶ " + Escape(demo.Steps[2].Task))
	if f.opt(OptStep) != "2" || f.opt(OptDone) != "0" {
		t.Fatalf("step=%q done=%q, want 2 and 0", f.opt(OptStep), f.opt(OptDone))
	}
	if _, set, _ := f.c.GlobalOption(OptAdvance); set {
		t.Fatal("advance request not cleared")
	}

	// Finish the lesson.
	for i := 2; i < len(demo.Steps); i++ {
		f.solve(demo.Steps[i])
		f.tick()
		f.wantTask("✓ " + Escape(demo.Steps[i].Task))
		f.now = f.now.Add(f.e.AdvanceDelay)
		f.tick()
	}
	f.wantTask("✓ Lesson complete: " + Escape(demo.Title))
	if got := f.opt(OptStep); got != "4" {
		t.Fatalf("step = %q, want 4", got)
	}
	// Lesson complete: status line 2 still names the physical keys.
	if got := f.opt(StatusInfoOpt); !strings.Contains(got, "all 4 steps done") ||
		!strings.Contains(got, "prefix (Ctrl+b), then T (Shift+t): open lesson") {
		t.Fatalf("complete info line = %q", got)
	}
	// Further ticks are stable and do not error.
	f.tick()
	f.wantTask("✓ Lesson complete: ")
}

func TestStatusTextIsEscaped(t *testing.T) {
	l := lesson.Lesson{
		ID: "esc", Title: "T #1 100%",
		Steps: []lesson.Step{{
			Task:     "press #{x} and #(id) at 100% (%d)",
			Check:    "#{==:1,0}",
			Solution: [][]string{{"list-sessions"}},
		}},
	}
	f := newFixture(t, []lesson.Lesson{l})
	f.tick()
	want := "#[bold]▶ press ##{x} and ##(id) at 100%% (%%d)"
	if got := f.opt(StatusTaskOpt); got != want {
		t.Fatalf("status line = %q, want %q", got, want)
	}
	if got := f.opt(StatusInfoOpt); !strings.HasPrefix(got, "#[dim]T ##1 100%% ") {
		t.Fatalf("info line = %q", got)
	}
	// The format must render literally.
	out, err := f.c.Display(Session+":", f.opt(StatusTaskOpt))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "▶ press #{x} and #(id) at 100% (%d)") {
		t.Fatalf("rendered = %q", out)
	}
}

func TestResume(t *testing.T) {
	demo := loadDemo(t)
	f := newFixture(t, []lesson.Lesson{demo})
	for name, v := range map[string]string{OptLesson: demo.ID, OptStep: "2", OptDone: "0"} {
		if err := f.c.SetGlobalOption(name, v); err != nil {
			t.Fatal(err)
		}
	}
	f.tick()
	f.wantTask("▶ " + Escape(demo.Steps[2].Task))
	if got := f.opt(OptStep); got != "2" {
		t.Fatalf("step = %q, want 2 (resumed)", got)
	}
}

func TestResumeDoneStepWaitsFullDelay(t *testing.T) {
	demo := loadDemo(t)
	f := newFixture(t, []lesson.Lesson{demo})
	for name, v := range map[string]string{OptLesson: demo.ID, OptStep: "1", OptDone: "1"} {
		if err := f.c.SetGlobalOption(name, v); err != nil {
			t.Fatal(err)
		}
	}
	f.tick()
	f.wantTask("✓ " + Escape(demo.Steps[1].Task))
	if got := f.opt(StatusInfoOpt); !strings.Contains(got, "next step in 30s") {
		t.Fatalf("info = %q", got)
	}
	f.now = f.now.Add(30 * time.Second)
	f.tick()
	f.wantTask("▶ " + Escape(demo.Steps[2].Task))
}

func TestInvalidStateStartsOver(t *testing.T) {
	demo := loadDemo(t)
	cases := map[string][2]string{
		"unknown lesson": {"nope", "2"},
		"step too big":   {demo.ID, "99"},
		"negative step":  {demo.ID, "-1"},
		"not a number":   {demo.ID, "x"},
	}
	for name, st := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, []lesson.Lesson{demo})
			_ = f.c.SetGlobalOption(OptLesson, st[0])
			_ = f.c.SetGlobalOption(OptStep, st[1])
			f.tick()
			f.wantTask("▶ " + Escape(demo.Steps[0].Task))
			if f.opt(OptStep) != "0" || f.opt(OptLesson) != demo.ID {
				t.Fatalf("state not reset: lesson=%q step=%q", f.opt(OptLesson), f.opt(OptStep))
			}
		})
	}
}

func TestRunReturnsWhenServerGone(t *testing.T) {
	demo := loadDemo(t)
	f := newFixture(t, []lesson.Lesson{demo})
	errc := make(chan error, 1)
	go func() { errc <- f.e.Run(context.Background()) }()

	if !testutil.Eventually(3*time.Second, func() bool {
		v, ok, _ := f.c.GlobalOption(OptStep)
		return ok && v == "0"
	}) {
		t.Fatal("engine did not start")
	}
	if err := exec.Command("tmux", "-L", f.c.Socket, "kill-server").Run(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errc:
		if err != ErrServerGone {
			t.Fatalf("Run returned %v, want ErrServerGone", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return within 2s of the server being killed")
	}
}

func TestRunStopsOnContextCancel(t *testing.T) {
	demo := loadDemo(t)
	f := newFixture(t, []lesson.Lesson{demo})
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- f.e.Run(ctx) }()
	cancel()
	select {
	case err := <-errc:
		if err != nil {
			t.Fatalf("Run returned %v, want nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}
