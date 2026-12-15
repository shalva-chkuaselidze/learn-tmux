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
	if got, want := f.opt(StatusInfoOpt), "#[dim]step 1/4 · prefix (Ctrl+b), then T (Shift+t): open lesson · "+Escape(demo.Title); got != want {
		t.Fatalf("info line = %q, want %q", got, want)
	}
	if got := f.opt(OptComplete); got != "0" {
		t.Fatalf("complete = %q, want 0", got)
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
	if got, want := f.opt(StatusInfoOpt), "#[bg=yellow,fg=black,bold] next step in 30s · prefix (Ctrl+b), then Enter: continue now #[default]#[dim] · step 1/4 · "+Escape(demo.Title); got != want {
		t.Fatalf("done info line = %q, want %q", got, want)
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

	// Finish the lesson. @ltx_complete stays 0 until the last step advances.
	for i := 2; i < len(demo.Steps); i++ {
		f.solve(demo.Steps[i])
		f.tick()
		f.wantTask("✓ " + Escape(demo.Steps[i].Task))
		if got := f.opt(OptComplete); got != "0" {
			t.Fatalf("complete = %q on step %d, want 0", got, i+1)
		}
		f.now = f.now.Add(f.e.AdvanceDelay)
		f.tick()
	}
	if got := f.opt(OptComplete); got != "1" {
		t.Fatalf("complete = %q after the last step, want 1", got)
	}
	f.wantTask("✓ Lesson complete: " + Escape(demo.Title))
	if got := f.opt(OptStep); got != "4" {
		t.Fatalf("step = %q, want 4", got)
	}
	// Lesson complete: status line 2 still names the physical keys.
	if got, want := f.opt(StatusInfoOpt), "#[dim]all 4 steps done · prefix (Ctrl+b), then T (Shift+t): open lesson · "+Escape(demo.Title); got != want {
		t.Fatalf("complete info line = %q, want %q", got, want)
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
	if got := f.opt(StatusInfoOpt); !strings.HasSuffix(got, " · T ##1 100%%") {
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

// fakeIntro replaces the engine's client list and popup start.
type fakeIntro struct {
	clients []string
	popups  [][2]string // client, command
}

func (f *fixture) fakeIntro(clients ...string) *fakeIntro {
	fi := &fakeIntro{clients: clients}
	f.e.Exe = "/fake/learn-tmux"
	f.e.listClients = func() ([]string, error) { return fi.clients, nil }
	f.e.startPopup = func(client, command string) { fi.popups = append(fi.popups, [2]string{client, command}) }
	return fi
}

func TestIntroOpensOnce(t *testing.T) {
	demo := loadDemo(t)
	f := newFixture(t, []lesson.Lesson{demo})
	fi := f.fakeIntro("/dev/pts/9", "/dev/pts/10")

	f.tick()
	want := [2]string{"/dev/pts/9", "'/fake/learn-tmux' read --socket '" + f.c.Socket + "'"}
	if len(fi.popups) != 1 || fi.popups[0] != want {
		t.Fatalf("popups = %v, want one %v", fi.popups, want)
	}
	if got := f.opt(OptIntro); got != demo.ID {
		t.Fatalf("@ltx_intro = %q, want %q", got, demo.ID)
	}
	f.tick()
	f.tick()
	if len(fi.popups) != 1 {
		t.Fatalf("popup started %d times, want 1", len(fi.popups))
	}
}

func TestIntroWaitsForClient(t *testing.T) {
	demo := loadDemo(t)
	f := newFixture(t, []lesson.Lesson{demo})
	fi := f.fakeIntro()

	f.tick()
	f.tick()
	if len(fi.popups) != 0 {
		t.Fatalf("popup started without a client: %v", fi.popups)
	}
	if _, set, _ := f.c.GlobalOption(OptIntro); set {
		t.Fatal("@ltx_intro set without a client")
	}
	fi.clients = []string{"/dev/pts/9"}
	f.tick()
	if len(fi.popups) != 1 {
		t.Fatalf("popups = %v, want one after a client attached", fi.popups)
	}
}

func TestIntroNotRepeatedOnResume(t *testing.T) {
	demo := loadDemo(t)
	f := newFixture(t, []lesson.Lesson{demo})
	fi := f.fakeIntro("/dev/pts/9")
	if err := f.c.SetGlobalOption(OptIntro, demo.ID); err != nil {
		t.Fatal(err)
	}
	f.tick()
	f.tick()
	if len(fi.popups) != 0 {
		t.Fatalf("popup started although @ltx_intro already names the lesson: %v", fi.popups)
	}
}

func TestIntroNotOpenedAfterStepOne(t *testing.T) {
	demo := loadDemo(t)
	f := newFixture(t, []lesson.Lesson{demo})
	fi := f.fakeIntro("/dev/pts/9")
	for name, v := range map[string]string{OptLesson: demo.ID, OptStep: "1", OptDone: "0"} {
		if err := f.c.SetGlobalOption(name, v); err != nil {
			t.Fatal(err)
		}
	}
	f.tick()
	f.tick()
	if len(fi.popups) != 0 {
		t.Fatalf("popup started at step 2: %v", fi.popups)
	}
	if _, set, _ := f.c.GlobalOption(OptIntro); set {
		t.Fatal("@ltx_intro set at step 2")
	}
}

func TestIntroNotOpenedWhenStepOneIsDone(t *testing.T) {
	demo := loadDemo(t)
	f := newFixture(t, []lesson.Lesson{demo})
	fi := f.fakeIntro("/dev/pts/9")
	for name, v := range map[string]string{OptLesson: demo.ID, OptStep: "0", OptDone: "1"} {
		if err := f.c.SetGlobalOption(name, v); err != nil {
			t.Fatal(err)
		}
	}
	f.tick()
	f.tick()
	if len(fi.popups) != 0 {
		t.Fatalf("popup started although step 1 is done: %v", fi.popups)
	}
	if _, set, _ := f.c.GlobalOption(OptIntro); set {
		t.Fatal("@ltx_intro set although step 1 is done")
	}
}

func TestIntroNotOpenedWithoutExe(t *testing.T) {
	demo := loadDemo(t)
	f := newFixture(t, []lesson.Lesson{demo})
	fi := f.fakeIntro("/dev/pts/9")
	f.e.Exe = ""
	f.tick()
	if len(fi.popups) != 0 {
		t.Fatalf("popup started without an exe path: %v", fi.popups)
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
