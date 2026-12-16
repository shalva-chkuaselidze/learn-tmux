package reader

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/Cptnprice/learn-tmux/internal/engine"
	"github.com/Cptnprice/learn-tmux/internal/lesson"
	"github.com/Cptnprice/learn-tmux/internal/testutil"
	"github.com/Cptnprice/learn-tmux/internal/tmux"
	"github.com/Cptnprice/learn-tmux/lessons"
)

func demo(t *testing.T) lesson.Lesson {
	t.Helper()
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	return ls[0]
}

func TestContentForState(t *testing.T) {
	l := demo(t)
	st := State{LessonID: l.ID, Step: 1, Known: true}
	out, line, err := Content(l, st, 78, "notty")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		l.Title,
		"✓ " + l.Steps[0].Task,
		"▶ " + l.Steps[1].Task,
		"○ " + l.Steps[2].Task,
		"○ " + l.Steps[3].Task,
		"splits the current pane into a left and a right pane", // step 1 explain (done)
		"splits the current pane into a top and a bottom pane", // step 2 explain (current)
	} {
		if !strings.Contains(squash(out), want) {
			t.Errorf("content is missing %q\n%s", want, out)
		}
	}
	// Upcoming steps show only their task.
	if strings.Contains(squash(out), "fill the whole window") {
		t.Error("upcoming step 3 shows its explain text")
	}
	if strings.Contains(squash(out), "toggle") {
		t.Error("upcoming step 4 shows its explain text")
	}
	// The scroll target is the line of the current step heading.
	lines := strings.Split(out, "\n")
	if line <= 0 || line >= len(lines) {
		t.Fatalf("current line %d out of range (have %d lines)", line, len(lines))
	}
	found := false
	for _, ln := range lines[line:min(line+3, len(lines))] {
		if strings.Contains(ln, "▶ "+l.Steps[1].Task) {
			found = true
		}
	}
	if !found {
		t.Errorf("line %d does not point at the current step:\n%s", line, strings.Join(lines[line:min(line+4, len(lines))], "\n"))
	}
	for _, ln := range lines {
		if n := utf8.RuneCountInString(strings.TrimRight(ln, " ")); n > 78 {
			t.Errorf("line wider than the requested width (%d): %q", n, ln)
		}
	}
}

func TestContentDoneAndComplete(t *testing.T) {
	l := demo(t)
	out, _, err := Content(l, State{LessonID: l.ID, Step: 0, Done: true, Known: true}, 78, "notty")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "✓ "+l.Steps[0].Task) || strings.Contains(out, "▶") {
		t.Errorf("a done current step must show ✓ and no ▶:\n%s", out)
	}
	out, _, err = Content(l, State{LessonID: l.ID, Step: len(l.Steps), Known: true}, 78, "notty")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Lesson complete") || strings.Contains(out, "▶") || strings.Contains(out, "○") {
		t.Errorf("complete lesson content wrong:\n%s", out)
	}
}

func TestContentEscapesMarkdownInTask(t *testing.T) {
	l := lesson.Lesson{ID: "x", Title: "T", Steps: []lesson.Step{{Task: "press <b> and *x* and #1", Explain: "e"}}}
	out, _, err := Content(l, State{LessonID: "x", Step: 0, Known: true}, 78, "notty")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "press <b> and *x* and #1") {
		t.Errorf("task text was altered:\n%s", out)
	}
}

var ansiRE = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")

// plain removes ANSI styling from a rendered view.
func plain(s string) string { return ansiRE.ReplaceAllString(s, "") }

// squash collapses whitespace so wrapped text can be matched as one line.
func squash(s string) string { return strings.Join(strings.Fields(s), " ") }

func newModel(t *testing.T, opts map[string]string) (Model, tmux.Client) {
	t.Helper()
	c := testutil.StartServer(t, engine.Session)
	for k, v := range opts {
		if err := c.SetGlobalOption(k, v); err != nil {
			t.Fatal(err)
		}
	}
	m := New(c, []lesson.Lesson{demo(t)})
	var tm tea.Model = m
	tm, _ = tm.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	return tm.(Model), c
}

func press(m Model, key string) (Model, tea.Cmd) {
	var code rune
	switch key {
	case "enter":
		code = tea.KeyEnter
	case "esc":
		code = tea.KeyEscape
	default:
		code = []rune(key)[0]
	}
	tm, cmd := m.Update(tea.KeyPressMsg{Code: code, Text: func() string {
		if key == "enter" || key == "esc" {
			return ""
		}
		return key
	}()})
	return tm.(Model), cmd
}

func isQuit(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

func TestModelEnterAdvancesOnlyWhenDone(t *testing.T) {
	l := demo(t)
	m, c := newModel(t, map[string]string{engine.OptLesson: l.ID, engine.OptStep: "0", engine.OptDone: "1"})
	if !strings.Contains(plain(m.View().Content), "Enter: next step") {
		t.Fatal("footer must offer Enter: next step when the step is done")
	}
	_, cmd := press(m, "enter")
	if !isQuit(cmd) {
		t.Fatal("Enter on a done step must quit")
	}
	if v, _, _ := c.GlobalOption(engine.OptAdvance); v != "1" {
		t.Fatalf("@ltx_advance = %q, want 1", v)
	}
	if v, _, _ := c.GlobalOption(engine.OptStep); v != "0" {
		t.Fatalf("reader changed @ltx_step to %q", v)
	}

	m2, c2 := newModel(t, map[string]string{engine.OptLesson: l.ID, engine.OptStep: "0", engine.OptDone: "0"})
	if strings.Contains(plain(m2.View().Content), "Enter: next step") {
		t.Fatal("footer offers Enter although the step is not done")
	}
	_, cmd = press(m2, "enter")
	if cmd != nil && isQuit(cmd) {
		t.Fatal("Enter on a step that is not done must do nothing")
	}
	if _, set, _ := c2.GlobalOption(engine.OptAdvance); set {
		t.Fatal("Enter set @ltx_advance on a step that is not done")
	}
}

func TestModelQuitKeys(t *testing.T) {
	l := demo(t)
	m, _ := newModel(t, map[string]string{engine.OptLesson: l.ID, engine.OptStep: "0", engine.OptDone: "0"})
	for _, k := range []string{"q", "esc"} {
		if _, cmd := press(m, k); !isQuit(cmd) {
			t.Errorf("%s must quit", k)
		}
	}
}

func TestModelScrollsToCurrentStep(t *testing.T) {
	l := demo(t)
	var tm tea.Model
	c := testutil.StartServer(t, engine.Session)
	_ = c.SetGlobalOption(engine.OptLesson, l.ID)
	_ = c.SetGlobalOption(engine.OptStep, "3")
	_ = c.SetGlobalOption(engine.OptDone, "0")
	tm = New(c, []lesson.Lesson{l})
	tm, _ = tm.Update(tea.WindowSizeMsg{Width: 80, Height: 12})
	m := tm.(Model)
	if m.vp.YOffset() == 0 {
		t.Fatal("viewport was not scrolled to the current step")
	}
	if !strings.Contains(plain(m.View().Content), "▶ "+l.Steps[3].Task) {
		t.Fatalf("current step not visible:\n%s", plain(m.View().Content))
	}
}

// At step 1, not done, the popup opens at the top, so the title and the intro
// are visible even in a small window.
func TestModelOpensAtTopOnFirstStep(t *testing.T) {
	l := demo(t)
	m, _ := newModel(t, map[string]string{engine.OptLesson: l.ID, engine.OptStep: "0", engine.OptDone: "0"})
	if m.vp.YOffset() != 0 {
		t.Fatalf("YOffset = %d, want 0", m.vp.YOffset())
	}
	view := plain(m.View().Content)
	if !strings.Contains(view, l.Title) {
		t.Fatalf("view does not contain the lesson title:\n%s", view)
	}
	if !strings.Contains(squash(view), "Every tmux command key starts with the prefix") {
		t.Fatalf("view does not contain the first intro line:\n%s", view)
	}
}

func TestModelMissingState(t *testing.T) {
	c := testutil.StartServer(t, engine.Session) // no @ltx_ options set
	var tm tea.Model = New(c, []lesson.Lesson{demo(t)})
	tm, _ = tm.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	out := plain(tm.(Model).View().Content)
	if !strings.Contains(out, "not available") {
		t.Fatalf("missing state not reported:\n%s", out)
	}
	if _, cmd := press(tm.(Model), "q"); !isQuit(cmd) {
		t.Fatal("q must still quit")
	}
}

func TestModelServerGone(t *testing.T) {
	c := tmux.Client{Socket: testutil.UniqueSocket("ltx-test-none")}
	testutil.RequireTmux(t)
	var tm tea.Model = New(c, []lesson.Lesson{demo(t)})
	tm, _ = tm.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	if out := plain(tm.(Model).View().Content); !strings.Contains(out, "Cannot read") {
		t.Fatalf("error not shown:\n%s", out)
	}
}

// newModelAll is like newModel, with every embedded lesson.
func newModelAll(t *testing.T, opts map[string]string) (Model, tmux.Client) {
	t.Helper()
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	c := testutil.StartServer(t, engine.Session)
	for k, v := range opts {
		if err := c.SetGlobalOption(k, v); err != nil {
			t.Fatal(err)
		}
	}
	var tm tea.Model = New(c, ls)
	tm, _ = tm.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	return tm.(Model), c
}

func TestFooterSkipAndNextLesson(t *testing.T) {
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	tour, last := ls[0], ls[len(ls)-1]
	state := func(l lesson.Lesson, step int) map[string]string {
		return map[string]string{engine.OptLesson: l.ID, engine.OptStep: strconv.Itoa(step), engine.OptDone: "0"}
	}

	m, _ := newModelAll(t, state(tour, 0))
	footer := plain(m.View().Content)
	if !strings.Contains(footer, "s: skip lesson") || strings.Contains(footer, "Enter: next lesson") {
		t.Errorf("tour at step 1: footer wrong:\n%s", footer)
	}
	m, _ = newModelAll(t, state(last, 0))
	if f := m.Footer(); strings.Contains(f, "s: skip lesson") {
		t.Errorf("lesson 1 offers skip: %q", f)
	}
	m, _ = newModelAll(t, state(tour, len(tour.Steps)))
	if f := m.Footer(); !strings.Contains(f, "Enter: next lesson") || strings.Contains(f, "s: skip lesson") {
		t.Errorf("complete tour: footer = %q", f)
	}
	m, _ = newModelAll(t, state(last, len(last.Steps)))
	if f := m.Footer(); strings.Contains(f, "Enter: next lesson") || strings.Contains(f, "skip") {
		t.Errorf("complete last lesson: footer = %q", f)
	}
}

func TestModelSkipKey(t *testing.T) {
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	tour, last := ls[0], ls[len(ls)-1]

	m, c := newModelAll(t, map[string]string{engine.OptLesson: tour.ID, engine.OptStep: "0", engine.OptDone: "0"})
	_, cmd := press(m, "s")
	if !isQuit(cmd) {
		t.Fatal("s on the tour must quit")
	}
	if v, _, _ := c.GlobalOption(engine.OptSkip); v != tour.ID {
		t.Fatalf("@ltx_skip = %q, want %q", v, tour.ID)
	}

	m2, c2 := newModelAll(t, map[string]string{engine.OptLesson: last.ID, engine.OptStep: "0", engine.OptDone: "0"})
	_, cmd = press(m2, "s")
	if cmd != nil && isQuit(cmd) {
		t.Fatal("s on lesson 1 must do nothing")
	}
	if _, set, _ := c2.GlobalOption(engine.OptSkip); set {
		t.Fatal("s set @ltx_skip on a lesson that cannot be skipped")
	}
}

func TestModelEnterOnCompleteLesson(t *testing.T) {
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	tour, last := ls[0], ls[len(ls)-1]

	m, c := newModelAll(t, map[string]string{engine.OptLesson: tour.ID, engine.OptStep: strconv.Itoa(len(tour.Steps)), engine.OptDone: "0"})
	_, cmd := press(m, "enter")
	if !isQuit(cmd) {
		t.Fatal("Enter on the complete tour must quit")
	}
	if v, _, _ := c.GlobalOption(engine.OptAdvance); v != "1" {
		t.Fatalf("@ltx_advance = %q, want 1", v)
	}

	m2, c2 := newModelAll(t, map[string]string{engine.OptLesson: last.ID, engine.OptStep: strconv.Itoa(len(last.Steps)), engine.OptDone: "0"})
	_, cmd = press(m2, "enter")
	if cmd != nil && isQuit(cmd) {
		t.Fatal("Enter on the complete last lesson must do nothing")
	}
	if _, set, _ := c2.GlobalOption(engine.OptAdvance); set {
		t.Fatal("Enter set @ltx_advance on the last lesson")
	}
}

// A lesson that is not skippable has a successor here, so only the Skippable
// flag can hide and disable the s key.
func TestSkipNeedsSkippableFlag(t *testing.T) {
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	first := ls[1] // lesson 1, not skippable
	if first.Skippable {
		t.Fatal("lesson 1 must not be skippable")
	}
	c := testutil.StartServer(t, engine.Session)
	for k, v := range map[string]string{engine.OptLesson: first.ID, engine.OptStep: "0", engine.OptDone: "0"} {
		if err := c.SetGlobalOption(k, v); err != nil {
			t.Fatal(err)
		}
	}
	var tm tea.Model = New(c, []lesson.Lesson{first, ls[0]})
	tm, _ = tm.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m := tm.(Model)
	if f := m.Footer(); strings.Contains(f, "skip") {
		t.Errorf("footer offers skip for a non-skippable lesson: %q", f)
	}
	_, cmd := press(m, "s")
	if cmd != nil && isQuit(cmd) {
		t.Fatal("s on a non-skippable lesson must do nothing")
	}
	if _, set, _ := c.GlobalOption(engine.OptSkip); set {
		t.Fatal("s set @ltx_skip on a non-skippable lesson")
	}
}
