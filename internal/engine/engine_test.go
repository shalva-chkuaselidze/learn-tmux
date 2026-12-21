package engine

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Cptnprice/learn-tmux/internal/lesson"
	"github.com/Cptnprice/learn-tmux/internal/progress"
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
	// Lesson complete, and the only lesson: status line 2 still names the
	// physical keys.
	if got, want := f.opt(StatusInfoOpt), "#[dim]all lessons done, more are coming · prefix (Ctrl+b), then T (Shift+t): open lesson"; got != want {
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

// Tests for several lessons, saved progress, actions and replacement.

func loadAll(t *testing.T) []lesson.Lesson {
	t.Helper()
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) < 2 || ls[0].ID != "tour" || ls[1].ID != "prefix-and-prompt" {
		t.Fatalf("unexpected embedded lessons: %+v", ls)
	}
	return ls
}

// progressFixture is a fixture with all lessons and a progress file in a
// temporary directory.
func progressFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f := newFixture(t, loadAll(t))
	path := filepath.Join(t.TempDir(), "state", "progress.json")
	f.e.ProgressPath = path
	return f, path
}

func readProgress(t *testing.T, path string) progress.Progress {
	t.Helper()
	p, ok, err := progress.Load(path)
	if err != nil || !ok {
		t.Fatalf("progress file %s: ok=%v err=%v", path, ok, err)
	}
	return p
}

func (f *fixture) count(format string) string {
	f.t.Helper()
	out, err := f.c.Run("display-message", "-p", "-t", Session+":", format)
	if err != nil {
		f.t.Fatal(err)
	}
	return out
}

// finishLesson solves every remaining step of the current lesson and waits
// each step out, until the lesson is complete.
func (f *fixture) finishLesson(l lesson.Lesson) {
	f.t.Helper()
	for i := f.e.step; i < len(l.Steps); i++ {
		f.solve(l.Steps[i])
		f.tick()
		f.now = f.now.Add(f.e.AdvanceDelay)
		f.tick()
	}
}

func TestLessonTransition(t *testing.T) {
	f, path := progressFixture(t)
	ls := f.e.lessons
	fi := f.fakeIntro("/dev/pts/9")

	f.tick()
	if len(fi.popups) != 1 {
		t.Fatalf("popups = %d, want the tour intro", len(fi.popups))
	}
	f.finishLesson(ls[0])
	if f.opt(OptComplete) != "1" || f.opt(OptNext) != "1" {
		t.Fatalf("complete=%q next=%q, want 1 and 1", f.opt(OptComplete), f.opt(OptNext))
	}
	want := "#[bg=yellow,fg=black,bold] prefix (Ctrl+b), then Enter: next lesson #[default]#[dim] · next: " + Escape(ls[1].Title)
	if got := f.opt(StatusInfoOpt); got != want {
		t.Fatalf("info line = %q, want %q", got, want)
	}
	if p := readProgress(t, path); p != (progress.Progress{Lesson: "tour", Step: len(ls[0].Steps), Complete: true}) {
		t.Fatalf("progress = %+v", p)
	}
	if n := f.count("#{window_panes}"); n == "1" {
		t.Fatalf("the tour left only one pane; the reset would prove nothing")
	}

	if err := f.c.SetGlobalOption(OptAdvance, "1"); err != nil {
		t.Fatal(err)
	}
	f.tick()
	if f.opt(OptLesson) != "prefix-and-prompt" || f.opt(OptStep) != "0" || f.opt(OptDone) != "0" {
		t.Fatalf("lesson=%q step=%q done=%q", f.opt(OptLesson), f.opt(OptStep), f.opt(OptDone))
	}
	if f.opt(OptComplete) != "0" || f.opt(OptNext) != "0" {
		t.Fatalf("complete=%q next=%q, want 0 and 0", f.opt(OptComplete), f.opt(OptNext))
	}
	f.wantTask("▶ " + Escape(ls[1].Steps[0].Task))
	if got := f.count("#{session_windows} #{window_panes} #{window_zoomed_flag}"); got != "1 1 0" {
		t.Fatalf("windows/panes/zoom = %q, want %q", got, "1 1 0")
	}
	if p := readProgress(t, path); p != (progress.Progress{Lesson: "prefix-and-prompt", Complete: false}) {
		t.Fatalf("progress = %+v", p)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.TrimSpace(string(data)), `{"lesson":"prefix-and-prompt","step":0,"complete":false}`; got != want {
		t.Fatalf("progress file = %s, want %s", got, want)
	}
	if _, set, _ := f.c.GlobalOption(OptAdvance); set {
		t.Fatal("advance request not cleared")
	}
	// The intro of the new lesson does not open in the transition tick, but
	// once in the next one.
	if len(fi.popups) != 1 {
		t.Fatalf("popups = %d in the transition tick, want still 1", len(fi.popups))
	}
	f.tick()
	if len(fi.popups) != 2 || f.opt(OptIntro) != "prefix-and-prompt" {
		t.Fatalf("popups = %d, @ltx_intro = %q; want 2 and prefix-and-prompt", len(fi.popups), f.opt(OptIntro))
	}
	f.tick()
	f.tick()
	if len(fi.popups) != 2 {
		t.Fatalf("popups = %d after more ticks, want 2", len(fi.popups))
	}
}

func TestLastLessonComplete(t *testing.T) {
	f, path := progressFixture(t)
	ls := f.e.lessons
	last := ls[len(ls)-1]
	for name, v := range map[string]string{OptLesson: last.ID, OptStep: strconv.Itoa(len(last.Steps)), OptDone: "0"} {
		if err := f.c.SetGlobalOption(name, v); err != nil {
			t.Fatal(err)
		}
	}
	f.tick()
	if f.opt(OptComplete) != "1" || f.opt(OptNext) != "0" {
		t.Fatalf("complete=%q next=%q, want 1 and 0", f.opt(OptComplete), f.opt(OptNext))
	}
	if got, want := f.opt(StatusInfoOpt), "#[dim]all lessons done, more are coming · prefix (Ctrl+b), then T (Shift+t): open lesson"; got != want {
		t.Fatalf("info line = %q, want %q", got, want)
	}
	if p := readProgress(t, path); p != (progress.Progress{Lesson: last.ID, Step: len(last.Steps), Complete: true}) {
		t.Fatalf("progress = %+v", p)
	}
	if err := f.c.SetGlobalOption(OptAdvance, "1"); err != nil {
		t.Fatal(err)
	}
	f.tick()
	if f.opt(OptLesson) != last.ID || f.opt(OptStep) != strconv.Itoa(len(last.Steps)) {
		t.Fatalf("state changed: lesson=%q step=%q", f.opt(OptLesson), f.opt(OptStep))
	}
	if _, set, _ := f.c.GlobalOption(OptAdvance); set {
		t.Fatal("advance request not cleared")
	}
	if p := readProgress(t, path); !p.Complete || p.Lesson != last.ID {
		t.Fatalf("progress = %+v", p)
	}
}

func TestSkip(t *testing.T) {
	f, path := progressFixture(t)
	ls := f.e.lessons
	f.tick()
	f.solve(ls[0].Steps[0]) // two panes now; the skip must reset them
	f.tick()
	f.now = f.now.Add(f.e.AdvanceDelay)
	f.tick()
	if f.opt(OptStep) != "1" {
		t.Fatalf("step = %q, want 1", f.opt(OptStep))
	}

	// A skip request for another lesson is cleared and ignored.
	if err := f.c.SetGlobalOption(OptAction, "skip:prefix-and-prompt"); err != nil {
		t.Fatal(err)
	}
	f.tick()
	if _, set, _ := f.c.GlobalOption(OptAction); set {
		t.Fatal("skip request not cleared")
	}
	if f.opt(OptLesson) != "tour" || f.opt(OptStep) != "1" {
		t.Fatalf("a skip for another lesson changed state: lesson=%q step=%q", f.opt(OptLesson), f.opt(OptStep))
	}

	// A skip request for the tour moves to lesson 1.
	if err := f.c.SetGlobalOption(OptAction, "skip:tour"); err != nil {
		t.Fatal(err)
	}
	f.tick()
	if _, set, _ := f.c.GlobalOption(OptAction); set {
		t.Fatal("skip request not cleared")
	}
	if f.opt(OptLesson) != "prefix-and-prompt" || f.opt(OptStep) != "0" || f.opt(OptDone) != "0" {
		t.Fatalf("lesson=%q step=%q done=%q", f.opt(OptLesson), f.opt(OptStep), f.opt(OptDone))
	}
	f.wantTask("▶ " + Escape(ls[1].Steps[0].Task))
	if got := f.count("#{session_windows} #{window_panes}"); got != "1 1" {
		t.Fatalf("windows/panes = %q, want 1 1", got)
	}
	if p := readProgress(t, path); p != (progress.Progress{Lesson: "prefix-and-prompt"}) {
		t.Fatalf("progress = %+v", p)
	}
}

func TestSkipIgnoredForNonSkippableLesson(t *testing.T) {
	// The non-skippable lesson has a successor, so only the Skippable flag can
	// stop the skip.
	all := loadAll(t)
	f := newFixture(t, []lesson.Lesson{all[1], all[0]})
	path := filepath.Join(t.TempDir(), "state", "progress.json")
	f.e.ProgressPath = path
	for name, v := range map[string]string{OptLesson: all[1].ID, OptStep: "1", OptDone: "0"} {
		if err := f.c.SetGlobalOption(name, v); err != nil {
			t.Fatal(err)
		}
	}
	f.tick()
	if err := f.c.SetGlobalOption(OptAction, "skip:"+all[1].ID); err != nil {
		t.Fatal(err)
	}
	f.tick()
	if _, set, _ := f.c.GlobalOption(OptAction); set {
		t.Fatal("skip request not cleared")
	}
	if f.opt(OptLesson) != all[1].ID || f.opt(OptStep) != "1" {
		t.Fatalf("state changed: lesson=%q step=%q", f.opt(OptLesson), f.opt(OptStep))
	}
	if p := readProgress(t, path); p.Lesson != all[1].ID {
		t.Fatalf("progress = %+v", p)
	}
}

// setAction writes an action request the way the reader does.
func (f *fixture) setAction(v string) {
	f.t.Helper()
	if err := f.c.SetGlobalOption(OptAction, v); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) wantNoAction() {
	f.t.Helper()
	if _, set, _ := f.c.GlobalOption(OptAction); set {
		f.t.Fatal("action request not cleared")
	}
}

func TestRestartMidLesson(t *testing.T) {
	f, path := progressFixture(t)
	ls := f.e.lessons
	fi := f.fakeIntro("/dev/pts/9")
	f.tick() // the tour intro
	if len(fi.popups) != 1 {
		t.Fatalf("popups = %d, want the tour intro", len(fi.popups))
	}
	// Steps 1 and 2 done by hand, then step 3 (zoom) done and still waiting: a
	// mid-lesson state with an extra pane and a zoomed window.
	f.solve(ls[0].Steps[0])
	f.tick()
	f.now = f.now.Add(f.e.AdvanceDelay)
	f.tick()
	f.solve(ls[0].Steps[1])
	f.tick()
	f.now = f.now.Add(f.e.AdvanceDelay)
	f.tick()
	f.solve(ls[0].Steps[2])
	f.tick()
	if f.opt(OptStep) != "2" || f.opt(OptDone) != "1" {
		t.Fatalf("step=%q done=%q, want 2 and 1", f.opt(OptStep), f.opt(OptDone))
	}
	if got := f.count("#{window_panes} #{window_zoomed_flag}"); got == "1 0" {
		t.Fatalf("the fixture left a clean window; the reset would prove nothing")
	}

	f.setAction("restart:tour")
	f.tick()
	f.wantNoAction()
	if f.opt(OptLesson) != "tour" || f.opt(OptStep) != "0" || f.opt(OptDone) != "0" {
		t.Fatalf("lesson=%q step=%q done=%q", f.opt(OptLesson), f.opt(OptStep), f.opt(OptDone))
	}
	f.wantTask("▶ " + Escape(ls[0].Steps[0].Task))
	if got := f.count("#{session_windows} #{window_panes} #{window_zoomed_flag}"); got != "1 1 0" {
		t.Fatalf("windows/panes/zoom = %q, want %q", got, "1 1 0")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.TrimSpace(string(data)), `{"lesson":"tour","step":0,"complete":false}`; got != want {
		t.Fatalf("progress file = %s, want %s", got, want)
	}
	if len(fi.popups) != 1 {
		t.Fatalf("popups = %d on the restart tick, want still 1", len(fi.popups))
	}
	f.tick()
	f.tick()
	if len(fi.popups) != 1 {
		t.Fatalf("popups = %d after the restart, want still 1", len(fi.popups))
	}
}

func TestRestartFromCompleteLastLesson(t *testing.T) {
	f, path := progressFixture(t)
	ls := f.e.lessons
	last := ls[len(ls)-1]
	for name, v := range map[string]string{OptLesson: last.ID, OptStep: strconv.Itoa(len(last.Steps)), OptDone: "0"} {
		if err := f.c.SetGlobalOption(name, v); err != nil {
			t.Fatal(err)
		}
	}
	f.tick()
	if f.opt(OptComplete) != "1" {
		t.Fatalf("complete = %q, want 1", f.opt(OptComplete))
	}
	f.setAction("restart:" + last.ID)
	f.tick()
	f.wantNoAction()
	if f.opt(OptLesson) != last.ID || f.opt(OptStep) != "0" || f.opt(OptDone) != "0" {
		t.Fatalf("lesson=%q step=%q done=%q", f.opt(OptLesson), f.opt(OptStep), f.opt(OptDone))
	}
	if f.opt(OptComplete) != "0" || f.opt(OptNext) != "0" {
		t.Fatalf("complete=%q next=%q, want 0 and 0", f.opt(OptComplete), f.opt(OptNext))
	}
	f.wantTask("▶ " + Escape(last.Steps[0].Task))
	if p := readProgress(t, path); p != (progress.Progress{Lesson: last.ID, Complete: false}) {
		t.Fatalf("progress = %+v", p)
	}
}

// A lesson resumed as complete from the progress file never opened its intro.
// Restarting it must still not open the intro.
func TestRestartResumedCompleteLessonDoesNotOpenIntro(t *testing.T) {
	f, path := progressFixture(t)
	writeProgressFile(t, path, `{"lesson":"prefix-and-prompt","complete":true}`)
	fi := f.fakeIntro("/dev/pts/9")
	f.tick()
	f.tick()
	if len(fi.popups) != 0 {
		t.Fatalf("popups = %v, want none for a complete lesson", fi.popups)
	}
	f.setAction("restart:prefix-and-prompt")
	f.tick()
	f.tick()
	f.tick()
	if len(fi.popups) != 0 {
		t.Fatalf("popups = %v after the restart, want none", fi.popups)
	}
	if got := f.opt(OptIntro); got != "prefix-and-prompt" {
		t.Fatalf("@ltx_intro = %q, want prefix-and-prompt", got)
	}
	if f.opt(OptStep) != "0" {
		t.Fatalf("step = %q, want 0", f.opt(OptStep))
	}
}

func TestRestartForOtherLessonIgnored(t *testing.T) {
	f, path := progressFixture(t)
	f.tick()
	f.solve(f.e.lessons[0].Steps[0])
	f.tick()
	f.now = f.now.Add(f.e.AdvanceDelay)
	f.tick()
	if f.opt(OptStep) != "1" {
		t.Fatalf("step = %q, want 1", f.opt(OptStep))
	}
	f.setAction("restart:prefix-and-prompt")
	f.tick()
	f.wantNoAction()
	if f.opt(OptLesson) != "tour" || f.opt(OptStep) != "1" {
		t.Fatalf("state changed: lesson=%q step=%q", f.opt(OptLesson), f.opt(OptStep))
	}
	if n := f.count("#{window_panes}"); n == "1" {
		t.Fatalf("the session was reset by an ignored restart")
	}
	if p := readProgress(t, path); p != (progress.Progress{Lesson: "tour", Step: 1}) {
		t.Fatalf("progress = %+v", p)
	}
}

func TestUnknownActionIgnoredAndLogged(t *testing.T) {
	f, _ := progressFixture(t)
	var logged []string
	f.e.Logf = func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }
	f.tick()
	f.setAction("dance:tour")
	f.tick()
	f.wantNoAction()
	if f.opt(OptLesson) != "tour" || f.opt(OptStep) != "0" {
		t.Fatalf("state changed: lesson=%q step=%q", f.opt(OptLesson), f.opt(OptStep))
	}
	found := false
	for _, l := range logged {
		if strings.Contains(l, `unknown action "dance"`) {
			found = true
		}
	}
	if !found {
		t.Fatalf("unknown action not logged: %q", logged)
	}
}

// The intro popup must not start in the tick that performs a transition.
func TestIntroNotOpenedInTransitionTick(t *testing.T) {
	f, _ := progressFixture(t)
	ls := f.e.lessons
	fi := f.fakeIntro("/dev/pts/9")
	f.tick() // the tour intro
	if err := f.c.SetGlobalOption(OptAction, "skip:"+ls[0].ID); err != nil {
		t.Fatal(err)
	}
	f.tick() // the skip
	if len(fi.popups) != 1 {
		t.Fatalf("popups = %v, want only the tour intro after the transition tick", fi.popups)
	}
	f.tick()
	want := [2]string{"/dev/pts/9", "'/fake/learn-tmux' read --socket '" + f.c.Socket + "'"}
	if len(fi.popups) != 2 || fi.popups[1] != want || f.opt(OptIntro) != ls[1].ID {
		t.Fatalf("popups = %v, @ltx_intro = %q; want a second popup for %s", fi.popups, f.opt(OptIntro), ls[1].ID)
	}
	f.tick()
	if len(fi.popups) != 2 {
		t.Fatalf("popups = %d, want exactly 2", len(fi.popups))
	}
}

func TestSkipIgnoredWhenTourIsComplete(t *testing.T) {
	f, _ := progressFixture(t)
	tour := f.e.lessons[0]
	for name, v := range map[string]string{OptLesson: tour.ID, OptStep: strconv.Itoa(len(tour.Steps)), OptDone: "0"} {
		if err := f.c.SetGlobalOption(name, v); err != nil {
			t.Fatal(err)
		}
	}
	f.tick()
	if err := f.c.SetGlobalOption(OptAction, "skip:"+tour.ID); err != nil {
		t.Fatal(err)
	}
	f.tick()
	if f.opt(OptLesson) != tour.ID {
		t.Fatalf("a complete lesson was skipped: lesson=%q", f.opt(OptLesson))
	}
}

func writeProgressFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestResumeFromFile(t *testing.T) {
	ls := loadAll(t)
	cases := []struct {
		name, file         string
		wantLesson, wantAt string
	}{
		{"lesson 1 step 1", `{"lesson":"prefix-and-prompt","complete":false}`, "prefix-and-prompt", "0"},
		{"lesson 1 complete", `{"lesson":"prefix-and-prompt","complete":true}`, "prefix-and-prompt", strconv.Itoa(len(ls[1].Steps))},
		{"tour complete", `{"lesson":"tour","complete":true}`, "tour", strconv.Itoa(len(ls[0].Steps))},
		{"unknown lesson", `{"lesson":"gone","complete":true}`, "tour", "0"},
		{"corrupt file", `{not json`, "tour", "0"},
		{"missing file", "", "tour", "0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, path := progressFixture(t)
			var logged []string
			f.e.Logf = func(format string, args ...any) { logged = append(logged, format) }
			if tc.file != "" {
				writeProgressFile(t, path, tc.file)
			}
			f.tick()
			if f.opt(OptLesson) != tc.wantLesson || f.opt(OptStep) != tc.wantAt || f.opt(OptDone) != "0" {
				t.Fatalf("lesson=%q step=%q done=%q, want %q at %q", f.opt(OptLesson), f.opt(OptStep), f.opt(OptDone), tc.wantLesson, tc.wantAt)
			}
			if tc.name == "corrupt file" && len(logged) == 0 {
				t.Error("a corrupt progress file was not logged")
			}
			// The file matches the session afterwards.
			p := readProgress(t, path)
			wantComplete := tc.wantAt != "0"
			if p.Lesson != tc.wantLesson || p.Complete != wantComplete {
				t.Fatalf("progress after start = %+v", p)
			}
		})
	}
}

func TestLiveOptionsWinOverFile(t *testing.T) {
	f, path := progressFixture(t)
	writeProgressFile(t, path, `{"lesson":"prefix-and-prompt","complete":true}`)
	for name, v := range map[string]string{OptLesson: "tour", OptStep: "2", OptDone: "0"} {
		if err := f.c.SetGlobalOption(name, v); err != nil {
			t.Fatal(err)
		}
	}
	f.tick()
	if f.opt(OptLesson) != "tour" || f.opt(OptStep) != "2" {
		t.Fatalf("lesson=%q step=%q, want the tmux options", f.opt(OptLesson), f.opt(OptStep))
	}
	if p := readProgress(t, path); p != (progress.Progress{Lesson: "tour", Step: 2}) {
		t.Fatalf("progress = %+v, want it to follow the session", p)
	}
}

func TestProgressSavedOnChangeOnly(t *testing.T) {
	f, path := progressFixture(t)
	f.tick()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	f.tick()
	f.tick()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("progress was written again without a change (stat err = %v)", err)
	}
}

func TestSaveErrorDoesNotEndTick(t *testing.T) {
	f := newFixture(t, loadAll(t))
	// A file in the place of the directory makes every save fail.
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	f.e.ProgressPath = filepath.Join(blocker, "progress.json")
	var logged int
	f.e.Logf = func(string, ...any) { logged++ }
	f.tick()
	f.wantTask("▶ ")
	if logged == 0 {
		t.Error("a failing save was not logged")
	}
}

func TestRunReturnsErrReplaced(t *testing.T) {
	f := newFixture(t, loadAll(t))
	f.tick()
	if err := f.c.SetGlobalOption(OptPID, strconv.Itoa(os.Getpid()+1)); err != nil {
		t.Fatal(err)
	}
	errc := make(chan error, 1)
	go func() { errc <- f.e.Run(context.Background()) }()
	select {
	case err := <-errc:
		if err != ErrReplaced {
			t.Fatalf("Run returned %v, want ErrReplaced", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after the engine PID changed")
	}
}

func TestPIDSeam(t *testing.T) {
	f := newFixture(t, loadAll(t))
	f.e.pid = func() int { return 4242 }
	f.tick()
	if got := f.opt(OptPID); got != "4242" {
		t.Fatalf("engine pid = %q, want 4242", got)
	}
	f.tick()
}

// Tests for resuming at the exact step on a new tmux server.

func TestProgressSavesStep(t *testing.T) {
	f, path := progressFixture(t)
	tour := f.e.lessons[0]
	f.tick()
	if p := readProgress(t, path); p != (progress.Progress{Lesson: "tour", Step: 0}) {
		t.Fatalf("at start: progress = %+v", p)
	}

	// A step that just became done saves the next step's index.
	f.solve(tour.Steps[0])
	f.tick()
	if p := readProgress(t, path); p != (progress.Progress{Lesson: "tour", Step: 1}) {
		t.Fatalf("step 1 done: progress = %+v, want step 1", p)
	}

	// After advance, the new current step's index is the same.
	f.now = f.now.Add(f.e.AdvanceDelay)
	f.tick()
	if f.opt(OptStep) != "1" {
		t.Fatalf("step = %q, want 1", f.opt(OptStep))
	}
	if p := readProgress(t, path); p != (progress.Progress{Lesson: "tour", Step: 1}) {
		t.Fatalf("after advance: progress = %+v, want step 1", p)
	}

	// The next step done is saved without waiting for the countdown.
	f.solve(tour.Steps[1])
	f.tick()
	if p := readProgress(t, path); p != (progress.Progress{Lesson: "tour", Step: 2}) {
		t.Fatalf("step 2 done: progress = %+v, want step 2", p)
	}

	// The whole lesson: complete, with the step count.
	f.now = f.now.Add(f.e.AdvanceDelay)
	f.tick()
	f.finishLesson(tour)
	if p := readProgress(t, path); p != (progress.Progress{Lesson: "tour", Step: len(tour.Steps), Complete: true}) {
		t.Fatalf("complete: progress = %+v", p)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"complete":true`) {
		t.Fatalf("progress file = %s, want complete:true", data)
	}
}

// A file that names the last step as the one to resume at (the last step was
// done, but not advanced past) resumes as a complete lesson.
func TestResumeAfterLastStepDoneIsComplete(t *testing.T) {
	f, path := progressFixture(t)
	n := len(f.e.lessons[0].Steps)
	writeProgressFile(t, path, fmt.Sprintf(`{"lesson":"tour","step":%d,"complete":false}`, n))
	f.tick()
	if f.opt(OptStep) != strconv.Itoa(n) || f.opt(OptComplete) != "1" {
		t.Fatalf("step=%q complete=%q, want the lesson complete", f.opt(OptStep), f.opt(OptComplete))
	}
	if p := readProgress(t, path); p != (progress.Progress{Lesson: "tour", Step: n, Complete: true}) {
		t.Fatalf("progress = %+v, want complete", p)
	}
}

func TestResumeTourStepThreeRestoresPanes(t *testing.T) {
	f, path := progressFixture(t)
	fi := f.fakeIntro("/dev/pts/9")
	writeProgressFile(t, path, `{"lesson":"tour","step":3,"complete":false}`)
	f.tick()
	if got := f.count("#{window_panes} #{window_zoomed_flag}"); got != "3 1" {
		t.Fatalf("panes and zoom = %q, want %q", got, "3 1")
	}
	if f.opt(OptLesson) != "tour" || f.opt(OptStep) != "3" || f.opt(OptDone) != "0" {
		t.Fatalf("lesson=%q step=%q done=%q, want tour at 3, not done", f.opt(OptLesson), f.opt(OptStep), f.opt(OptDone))
	}
	if f.e.step != 3 || f.e.done {
		t.Fatalf("engine step=%d done=%v, want 3 and false", f.e.step, f.e.done)
	}
	f.wantTask("▶ " + Escape(f.e.lessons[0].Steps[3].Task))
	f.tick()
	f.tick()
	if len(fi.popups) != 0 {
		t.Fatalf("popups = %v, want none on a mid-lesson resume", fi.popups)
	}
	if p := readProgress(t, path); p != (progress.Progress{Lesson: "tour", Step: 3}) {
		t.Fatalf("progress = %+v", p)
	}
	// The restored state lets the learner finish the step.
	f.solve(f.e.lessons[0].Steps[3])
	f.tick()
	if f.opt(OptDone) != "1" {
		t.Fatal("the unzoom step did not complete after the restore")
	}
}

func TestResumeLessonOneStepFourRestoresWindows(t *testing.T) {
	f, path := progressFixture(t)
	writeProgressFile(t, path, `{"lesson":"prefix-and-prompt","step":4,"complete":false}`)
	f.tick()
	if f.e.step != 4 || f.e.done {
		t.Fatalf("engine step=%d done=%v, want 4 and false", f.e.step, f.e.done)
	}
	if got := f.count("#{window_name} #{pane_mode}"); got != "notes " {
		t.Fatalf("current window and pane mode = %q, want %q", got, "notes ")
	}
	// No pane is in a mode: the clock and the key list of steps 1 and 2 are
	// not replayed (restore = []).
	modes, err := f.c.Run("list-panes", "-s", "-t", Session+":", "-F", "[#{pane_mode}]")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range strings.Split(modes, "\n") {
		if m != "[]" {
			t.Fatalf("pane modes = %q, want every pane in no mode", modes)
		}
	}
	names, err := f.c.Run("list-windows", "-t", Session+":", "-F", "#{window_name}")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains("\n"+names+"\n", "\nlab\n") {
		t.Fatalf("windows = %q, want one named lab", names)
	}
	f.wantTask("▶ " + Escape(f.e.lessons[1].Steps[4].Task))
}

func TestResumeFailingRestoreStartsLessonOver(t *testing.T) {
	bad := lesson.Lesson{ID: "bad", Title: "Bad", Steps: []lesson.Step{
		{Task: "one", Check: "#{==:#{window_panes},2}", Solution: [][]string{{"split-window", "-h"}},
			Restore: &[][]string{{"split-window", "-h"}, {"no-such-command"}}},
		{Task: "two", Check: "#{==:1,0}", Solution: [][]string{{"clock-mode"}}},
		{Task: "three", Check: "#{==:1,0}", Solution: [][]string{{"clock-mode"}}},
	}}
	f := newFixture(t, []lesson.Lesson{bad})
	path := filepath.Join(t.TempDir(), "p.json")
	f.e.ProgressPath = path
	var logged []string
	f.e.Logf = func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }
	writeProgressFile(t, path, `{"lesson":"bad","step":2,"complete":false}`)
	f.tick()
	if f.e.step != 0 || f.opt(OptStep) != "0" || f.opt(OptDone) != "0" {
		t.Fatalf("engine step=%d @step=%q done=%q, want step 0", f.e.step, f.opt(OptStep), f.opt(OptDone))
	}
	if got := f.count("#{session_windows} #{window_panes}"); got != "1 1" {
		t.Fatalf("windows/panes = %q, want 1 1 (reset after the failed restore)", got)
	}
	if len(logged) == 0 || !strings.Contains(logged[0], "no-such-command") {
		t.Fatalf("logged = %q, want the restore error", logged)
	}
	if p := readProgress(t, path); p != (progress.Progress{Lesson: "bad"}) {
		t.Fatalf("progress = %+v, want step 0", p)
	}
}

func TestResumeFileWithoutStepIsStepZero(t *testing.T) {
	f, path := progressFixture(t)
	writeProgressFile(t, path, `{"lesson":"prefix-and-prompt","complete":false}`+"\n")
	f.tick()
	if f.e.step != 0 || f.opt(OptStep) != "0" {
		t.Fatalf("engine step=%d @step=%q, want 0", f.e.step, f.opt(OptStep))
	}
	if got := f.count("#{session_windows} #{window_panes}"); got != "1 1" {
		t.Fatalf("windows/panes = %q, want 1 1: nothing is restored at step 0", got)
	}
}

func TestResumeStepOutOfRangeIsClamped(t *testing.T) {
	ls := loadAll(t)
	for name, tc := range map[string]struct {
		step int
		want int
	}{"negative": {-3, 0}, "too big": {99, len(ls[1].Steps)}} {
		t.Run(name, func(t *testing.T) {
			f, path := progressFixture(t)
			writeProgressFile(t, path, fmt.Sprintf(`{"lesson":"prefix-and-prompt","step":%d,"complete":false}`, tc.step))
			f.tick()
			if f.e.step != tc.want {
				t.Fatalf("engine step = %d, want %d", f.e.step, tc.want)
			}
		})
	}
}

func TestLiveServerIgnoresStepInFile(t *testing.T) {
	f, path := progressFixture(t)
	writeProgressFile(t, path, `{"lesson":"tour","step":3,"complete":false}`)
	for name, v := range map[string]string{OptLesson: "tour", OptStep: "1", OptDone: "0"} {
		if err := f.c.SetGlobalOption(name, v); err != nil {
			t.Fatal(err)
		}
	}
	f.tick()
	if f.e.step != 1 || f.opt(OptStep) != "1" {
		t.Fatalf("engine step=%d @step=%q, want the tmux options (1)", f.e.step, f.opt(OptStep))
	}
	if got := f.count("#{window_panes}"); got != "1" {
		t.Fatalf("panes = %q, want 1: a live server restores nothing", got)
	}
}

// A retry of start() after a failed attempt finds the session half-restored:
// the restore must still give exactly the state that the steps build.
func TestResumeRestoreStartsFromResetSession(t *testing.T) {
	f, path := progressFixture(t)
	if _, err := f.c.Run("split-window", "-h"); err != nil { // leftover of an earlier attempt
		t.Fatal(err)
	}
	if _, err := f.c.Run("new-window", "-n", "stray"); err != nil {
		t.Fatal(err)
	}
	writeProgressFile(t, path, `{"lesson":"tour","step":3,"complete":false}`)
	f.tick()
	if got := f.count("#{session_windows} #{window_panes} #{window_zoomed_flag}"); got != "1 3 1" {
		t.Fatalf("windows/panes/zoom = %q, want %q", got, "1 3 1")
	}
	if f.e.step != 3 {
		t.Fatalf("engine step = %d, want 3", f.e.step)
	}
}

// Tests for restarting a step.

// setLive publishes lesson id at the given step, as a running engine would, so
// the next tick starts there without restoring anything.
func (f *fixture) setLive(id string, step int, done bool) {
	f.t.Helper()
	d := "0"
	if done {
		d = "1"
	}
	for name, v := range map[string]string{OptLesson: id, OptStep: strconv.Itoa(step), OptDone: d} {
		if err := f.c.SetGlobalOption(name, v); err != nil {
			f.t.Fatal(err)
		}
	}
}

// messUp leaves the session with extra panes and a stray window, so that a
// reset is visible.
func (f *fixture) messUp() {
	f.t.Helper()
	for _, cmd := range [][]string{{"split-window", "-h"}, {"split-window", "-v"}, {"new-window", "-n", "stray"}} {
		if _, err := f.c.Run(cmd...); err != nil {
			f.t.Fatal(err)
		}
	}
}

// checkValue evaluates a step's check on the session.
func (f *fixture) checkValue(s lesson.Step) string {
	f.t.Helper()
	out, err := f.c.Display(Session+":", s.Check)
	if err != nil {
		f.t.Fatal(err)
	}
	return out
}

func lessonByID(t *testing.T, ls []lesson.Lesson, id string) lesson.Lesson {
	t.Helper()
	for _, l := range ls {
		if l.ID == id {
			return l
		}
	}
	t.Fatalf("no lesson %q", id)
	return lesson.Lesson{}
}

// Restarting step k of lesson 2 rebuilds the state before step k: its check
// is 0, and its solution makes the check 1.
func TestRestartStepRebuildsEveryStepOfLessonTwo(t *testing.T) {
	l2 := lessonByID(t, loadAll(t), "panes-create-move")
	for k := range l2.Steps {
		t.Run(fmt.Sprintf("step %d", k+1), func(t *testing.T) {
			f, path := progressFixture(t)
			fi := f.fakeIntro("/dev/pts/9")
			f.setLive(l2.ID, k, false)
			f.tick()
			popups := len(fi.popups)
			f.messUp()

			f.setAction(fmt.Sprintf("restart-step:%s:%d", l2.ID, k))
			f.tick()
			f.wantNoAction()
			if f.e.step != k || f.e.done {
				t.Fatalf("engine step=%d done=%v, want %d and false", f.e.step, f.e.done, k)
			}
			if f.opt(OptLesson) != l2.ID || f.opt(OptStep) != strconv.Itoa(k) || f.opt(OptDone) != "0" {
				t.Fatalf("lesson=%q step=%q done=%q", f.opt(OptLesson), f.opt(OptStep), f.opt(OptDone))
			}
			f.wantTask("▶ " + Escape(l2.Steps[k].Task))
			if got := f.count("#{session_windows}"); got != "1" {
				t.Fatalf("windows = %q, want 1: the stray window must be gone", got)
			}
			if got := f.checkValue(l2.Steps[k]); got != "0" {
				t.Fatalf("check of step %d = %q on the rebuilt state, want 0", k+1, got)
			}
			if p := readProgress(t, path); p != (progress.Progress{Lesson: l2.ID, Step: k}) {
				t.Fatalf("progress = %+v, want step %d", p, k)
			}
			// No intro, on this tick and the next ones, even at step 1.
			f.tick()
			f.tick()
			if len(fi.popups) != popups {
				t.Fatalf("popups = %d, want %d: a restart must not open the intro", len(fi.popups), popups)
			}
			if got := f.opt(OptIntro); got != l2.ID {
				t.Fatalf("@ltx_intro = %q, want %q", got, l2.ID)
			}
			if f.e.step != k || f.e.done {
				t.Fatalf("engine step=%d done=%v after more ticks, want %d and false", f.e.step, f.e.done, k)
			}

			f.solve(l2.Steps[k])
			if got := f.checkValue(l2.Steps[k]); got != "1" {
				t.Fatalf("check of step %d = %q after its solution, want 1", k+1, got)
			}
			f.tick()
			if f.opt(OptDone) != "1" {
				t.Fatalf("step %d did not complete after its solution", k+1)
			}
		})
	}
}

// Restarting a done step (the countdown running) puts it back to not done.
func TestRestartStepOfDoneStep(t *testing.T) {
	f, path := progressFixture(t)
	l2 := lessonByID(t, f.e.lessons, "panes-create-move")
	f.setLive(l2.ID, 2, false)
	f.tick()
	f.solve(l2.Steps[0])
	f.solve(l2.Steps[1])
	f.solve(l2.Steps[2])
	f.tick()
	if f.opt(OptDone) != "1" {
		t.Fatal("the fixture did not finish step 3")
	}
	f.setAction("restart-step:" + l2.ID + ":2")
	f.tick()
	if f.e.step != 2 || f.e.done || f.opt(OptDone) != "0" {
		t.Fatalf("engine step=%d done=%v @done=%q, want 2, false, 0", f.e.step, f.e.done, f.opt(OptDone))
	}
	// The restarted step is no longer done, so the old countdown cannot advance
	// it.
	f.now = f.now.Add(f.e.AdvanceDelay)
	f.tick()
	if f.e.step != 2 {
		t.Fatalf("engine step = %d after the old countdown, want 2", f.e.step)
	}
	if p := readProgress(t, path); p != (progress.Progress{Lesson: l2.ID, Step: 2}) {
		t.Fatalf("progress = %+v", p)
	}
}

// A request for the step before the engine's (the countdown advanced while the
// reader's popup was open) restarts that earlier step.
func TestRestartStepOneBehindRestartsThatStep(t *testing.T) {
	f, path := progressFixture(t)
	l2 := lessonByID(t, f.e.lessons, "panes-create-move")
	f.setLive(l2.ID, 3, false)
	f.tick()
	f.messUp()
	f.setAction("restart-step:" + l2.ID + ":2")
	f.tick()
	f.wantNoAction()
	if f.e.step != 2 || f.opt(OptStep) != "2" || f.opt(OptDone) != "0" {
		t.Fatalf("engine step=%d @step=%q @done=%q, want 2 and not done", f.e.step, f.opt(OptStep), f.opt(OptDone))
	}
	if got := f.checkValue(l2.Steps[2]); got != "0" {
		t.Fatalf("check of step 3 = %q, want 0", got)
	}
	if p := readProgress(t, path); p != (progress.Progress{Lesson: l2.ID, Step: 2}) {
		t.Fatalf("progress = %+v", p)
	}
}

func TestRestartStepInvalidRequestsAreIgnored(t *testing.T) {
	cases := []struct {
		name    string
		step    int // the engine's step
		request string
		logged  string // a log line that must appear, if any
	}{
		{"other lesson", 3, "restart-step:tour:1", ""},
		{"step above the current", 3, "restart-step:panes-create-move:4", ""},
		{"far above the current", 3, "restart-step:panes-create-move:8", ""},
		{"negative step", 3, "restart-step:panes-create-move:-1", ""},
		{"step at the step count", 9, "restart-step:panes-create-move:9", ""},
		{"step above the step count", 9, "restart-step:panes-create-move:10", ""},
		{"not a number", 3, "restart-step:panes-create-move:abc", `bad step "abc"`},
		{"empty step", 3, "restart-step:panes-create-move:", `bad step ""`},
		{"no step", 3, "restart-step:panes-create-move", `bad step ""`},
		{"lesson id with a colon", 3, "restart-step:panes-create-move:1:2", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, path := progressFixture(t)
			var logged []string
			f.e.Logf = func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }
			f.setLive("panes-create-move", tc.step, false)
			f.tick()
			f.messUp()
			before := f.count("#{session_windows} #{window_panes}")
			wantProgress := readProgress(t, path)

			f.setAction(tc.request)
			f.tick()
			f.wantNoAction()
			if f.e.step != tc.step || f.opt(OptStep) != strconv.Itoa(tc.step) || f.opt(OptLesson) != "panes-create-move" {
				t.Fatalf("state changed: engine step=%d lesson=%q step=%q", f.e.step, f.opt(OptLesson), f.opt(OptStep))
			}
			if got := f.count("#{session_windows} #{window_panes}"); got != before {
				t.Fatalf("session = %q, want %q: an ignored request must not reset it", got, before)
			}
			if p := readProgress(t, path); p != wantProgress {
				t.Fatalf("progress = %+v, want %+v", p, wantProgress)
			}
			found := tc.logged == ""
			for _, l := range logged {
				if tc.logged != "" && strings.Contains(l, tc.logged) {
					found = true
				}
			}
			if !found {
				t.Fatalf("log = %q, want a line with %s", logged, tc.logged)
			}
		})
	}
}

// From a complete lesson, restart-step restarts the last step and makes the
// lesson incomplete again, with or without a next lesson.
func TestRestartLastStepOfCompleteLesson(t *testing.T) {
	for _, id := range []string{"tour", "panes-create-move"} {
		t.Run(id, func(t *testing.T) {
			f, path := progressFixture(t)
			l := lessonByID(t, f.e.lessons, id)
			n := len(l.Steps)
			f.setLive(id, n, false)
			f.tick()
			if f.opt(OptComplete) != "1" {
				t.Fatalf("complete = %q, want 1", f.opt(OptComplete))
			}
			if p := readProgress(t, path); p != (progress.Progress{Lesson: id, Step: n, Complete: true}) {
				t.Fatalf("progress = %+v, want complete", p)
			}
			f.messUp()

			f.setAction(fmt.Sprintf("restart-step:%s:%d", id, n-1))
			f.tick()
			f.wantNoAction()
			if f.e.step != n-1 || f.e.done {
				t.Fatalf("engine step=%d done=%v, want %d and false", f.e.step, f.e.done, n-1)
			}
			if f.opt(OptStep) != strconv.Itoa(n-1) || f.opt(OptDone) != "0" {
				t.Fatalf("@step=%q @done=%q", f.opt(OptStep), f.opt(OptDone))
			}
			if f.opt(OptComplete) != "0" || f.opt(OptNext) != "0" {
				t.Fatalf("complete=%q next=%q, want 0 and 0", f.opt(OptComplete), f.opt(OptNext))
			}
			f.wantTask("▶ " + Escape(l.Steps[n-1].Task))
			if got := f.count("#{session_windows}"); got != "1" {
				t.Fatalf("windows = %q, want 1", got)
			}
			if got := f.checkValue(l.Steps[n-1]); got != "0" {
				t.Fatalf("check of the last step = %q on the rebuilt state, want 0", got)
			}
			if p := readProgress(t, path); p != (progress.Progress{Lesson: id, Step: n - 1}) {
				t.Fatalf("progress = %+v, want step %d, not complete", p, n-1)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if want := fmt.Sprintf(`"step":%d,"complete":false`, n-1); !strings.Contains(string(data), want) {
				t.Fatalf("progress file = %s, want it to contain %s", data, want)
			}
		})
	}
}

func TestRestartStepFailingRestoreStartsLessonOver(t *testing.T) {
	bad := lesson.Lesson{ID: "bad", Title: "Bad", Steps: []lesson.Step{
		{Task: "one", Check: "#{==:#{window_panes},2}", Solution: [][]string{{"split-window", "-h"}},
			Restore: &[][]string{{"split-window", "-h"}, {"no-such-command"}}},
		{Task: "two", Check: "#{==:1,0}", Solution: [][]string{{"clock-mode"}}},
		{Task: "three", Check: "#{==:1,0}", Solution: [][]string{{"clock-mode"}}},
	}}
	f := newFixture(t, []lesson.Lesson{bad})
	path := filepath.Join(t.TempDir(), "p.json")
	f.e.ProgressPath = path
	fi := f.fakeIntro("/dev/pts/9")
	var logged []string
	f.e.Logf = func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }
	f.setLive("bad", 2, false)
	f.tick()
	popups := len(fi.popups)
	f.messUp()

	f.setAction("restart-step:bad:2")
	f.tick()
	f.wantNoAction()
	if f.e.step != 0 || f.opt(OptStep) != "0" || f.opt(OptDone) != "0" {
		t.Fatalf("engine step=%d @step=%q @done=%q, want step 0", f.e.step, f.opt(OptStep), f.opt(OptDone))
	}
	if got := f.count("#{session_windows} #{window_panes}"); got != "1 1" {
		t.Fatalf("windows/panes = %q, want 1 1 (reset after the failed restore)", got)
	}
	if len(logged) == 0 || !strings.Contains(logged[0], "no-such-command") {
		t.Fatalf("logged = %q, want the restore error", logged)
	}
	if p := readProgress(t, path); p != (progress.Progress{Lesson: "bad"}) {
		t.Fatalf("progress = %+v, want step 0", p)
	}
	f.tick()
	f.tick()
	if len(fi.popups) != popups {
		t.Fatalf("popups = %d, want %d: no intro after a failed restore", len(fi.popups), popups)
	}
}
