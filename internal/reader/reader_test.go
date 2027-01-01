package reader

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/shalva-chkuaselidze/learn-tmux/internal/engine"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/lesson"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/progress"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/testutil"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/tmux"
	"github.com/shalva-chkuaselidze/learn-tmux/lessons"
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
		"fill the whole window",                                // step 3 explain (upcoming)
		"toggle",                                               // step 4 explain (upcoming)
	} {
		if !strings.Contains(squash(out), want) {
			t.Errorf("content is missing %q\n%s", want, out)
		}
	}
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
	case "up":
		code = tea.KeyUp
	case "down":
		code = tea.KeyDown
	case "ctrl+c":
		return press2(m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	default:
		code = []rune(key)[0]
	}
	tm, cmd := m.Update(tea.KeyPressMsg{Code: code, Text: func() string {
		if key == "enter" || key == "esc" || key == "up" || key == "down" {
			return ""
		}
		return key
	}()})
	return tm.(Model), cmd
}

func press2(m Model, msg tea.KeyPressMsg) (Model, tea.Cmd) {
	tm, cmd := m.Update(msg)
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
	if !strings.Contains(plain(m.View().Content), "Enter next step") {
		t.Fatal("footer must offer Enter next step when the step is done")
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
	if strings.Contains(plain(m2.View().Content), "Enter next step") {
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
	c := testutil.StartServer(t, engine.Session)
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
	if !strings.Contains(footer, "s skip") || strings.Contains(footer, "Enter next lesson") {
		t.Errorf("tour at step 1: footer wrong:\n%s", footer)
	}
	m, _ = newModelAll(t, state(last, 0))
	if f := m.Footer(); strings.Contains(f, "s skip") {
		t.Errorf("lesson 1 offers skip: %q", f)
	}
	m, _ = newModelAll(t, state(tour, len(tour.Steps)))
	if f := m.Footer(); !strings.Contains(f, "Enter next lesson") || strings.Contains(f, "s skip") {
		t.Errorf("complete tour: footer = %q", f)
	}
	m, _ = newModelAll(t, state(last, len(last.Steps)))
	if f := m.Footer(); strings.Contains(f, "Enter next lesson") || strings.Contains(f, "skip") {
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
	if v, _, _ := c.GlobalOption(engine.OptAction); v != "skip:"+tour.ID {
		t.Fatalf("@ltx_action = %q, want skip:%s", v, tour.ID)
	}

	m2, c2 := newModelAll(t, map[string]string{engine.OptLesson: last.ID, engine.OptStep: "0", engine.OptDone: "0"})
	_, cmd = press(m2, "s")
	if cmd != nil && isQuit(cmd) {
		t.Fatal("s on lesson 1 must do nothing")
	}
	if _, set, _ := c2.GlobalOption(engine.OptAction); set {
		t.Fatal("s set @ltx_action on a lesson that cannot be skipped")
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
	first := ls[1]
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
	if _, set, _ := c.GlobalOption(engine.OptAction); set {
		t.Fatal("s set @ltx_action on a non-skippable lesson")
	}
}

const (
	footerBase    = "↑/↓ scroll · q close · m menu"
	footerMenu    = "↑/↓ choose · Enter run · Esc back · q close"
	footerConfirm = "y yes · n/Esc back · q close"

	helpStep   = "  Set this step up again from a clean session and do it again."
	helpLesson = "  Start this lesson again from step 1, in a fresh window."
	helpSkip   = "  Go to the next lesson without doing this one."
	helpGoto   = "  Open any lesson. The one you leave keeps its place."
	helpOver   = "  Clear all ✓ marks and places, and begin at the first lesson."

	menuHead     = "  ## Actions\n\n"
	menuTourStep = menuHead + "  > 1 Restart this step\n    2 Restart this lesson\n    3 Go to a lesson\n    4 Start over\n    5 Skip this lesson\n\n" + helpStep
	menuTour     = menuHead + "    1 Restart this step\n  > 2 Restart this lesson\n    3 Go to a lesson\n    4 Start over\n    5 Skip this lesson\n\n" + helpLesson
	menuTourGoto = menuHead + "    1 Restart this step\n    2 Restart this lesson\n  > 3 Go to a lesson\n    4 Start over\n    5 Skip this lesson\n\n" + helpGoto
	menuTourOver = menuHead + "    1 Restart this step\n    2 Restart this lesson\n    3 Go to a lesson\n  > 4 Start over\n    5 Skip this lesson\n\n" + helpOver
	menuTourSkp  = menuHead + "    1 Restart this step\n    2 Restart this lesson\n    3 Go to a lesson\n    4 Start over\n  > 5 Skip this lesson\n\n" + helpSkip
	menuLastStep = menuHead + "  > 1 Restart this step\n    2 Restart this lesson\n    3 Go to a lesson\n    4 Start over\n\n" + helpStep
	menuLast     = menuHead + "    1 Restart this step\n  > 2 Restart this lesson\n    3 Go to a lesson\n    4 Start over\n\n" + helpLesson
	menuLastOver = menuHead + "    1 Restart this step\n    2 Restart this lesson\n    3 Go to a lesson\n  > 4 Start over\n\n" + helpOver
	confirmText  = "  ## Restart this lesson?\n\n  You start again at step 1, and everything open in\n  the tutorial session is closed."

	confirmStep1 = "  ## Restart step 1?\n\n  The session is reset to one window and one pane, and\n  everything open in it is closed."
	confirmStep2 = "  ## Restart step 2?\n\n  The session is reset, everything open in it is closed,\n  and step 1 is set up again for you."
	confirmStep4 = "  ## Restart step 4?\n\n  The session is reset, everything open in it is closed,\n  and steps 1 to 3 are set up again for you."
)

func lessonState(l lesson.Lesson, step int, done bool) map[string]string {
	d := "0"
	if done {
		d = "1"
	}
	return map[string]string{engine.OptLesson: l.ID, engine.OptStep: strconv.Itoa(step), engine.OptDone: d}
}

func allLessons(t *testing.T) (tour, last lesson.Lesson) {
	t.Helper()
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	return ls[0], ls[len(ls)-1]
}

// The footer is returned without its margin, which it must have.
func viewParts(m Model) (body, footer string) {
	lines := strings.Split(plain(m.View().Content), "\n")
	last := strings.TrimRight(lines[len(lines)-1], " ")
	footer, ok := strings.CutPrefix(last, "  ")
	if !ok {
		footer = "no margin: " + last
	}
	body = strings.TrimRight(strings.Join(lines[:len(lines)-1], "\n"), " \n")
	return body, footer
}

func trimLines(s string) string {
	lines := strings.Split(s, "\n")
	for i, ln := range lines {
		lines[i] = strings.TrimRight(ln, " ")
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n")
}

func noAction(t *testing.T, c tmux.Client) {
	t.Helper()
	if v, set, _ := c.GlobalOption(engine.OptAction); set {
		t.Fatalf("@ltx_action = %q, want it unset", v)
	}
}

func TestLessonFooters(t *testing.T) {
	tour, last := allLessons(t)
	cases := []struct {
		name  string
		l     lesson.Lesson
		step  int
		done  bool
		want  string
		maxFt int
	}{
		{"base", last, 0, false, footerBase, 62},
		{"step done", last, 1, true, footerBase + " · Enter next step", 62},
		{"lesson complete with next", tour, len(tour.Steps), false, footerBase + " · Enter next lesson", 62},
		{"skip", tour, 0, false, footerBase + " · s skip", 62},
		{"step done and skip", tour, 1, true, footerBase + " · Enter next step · s skip", 62},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := newModelAll(t, lessonState(tc.l, tc.step, tc.done))
			got := m.Footer()
			if got != tc.want {
				t.Errorf("footer = %q, want %q", got, tc.want)
			}
			if n := utf8.RuneCountInString(got); n > tc.maxFt {
				t.Errorf("footer is %d columns, want at most %d", n, tc.maxFt)
			}
			if _, f := viewParts(m); f != tc.want {
				t.Errorf("view footer = %q, want %q", f, tc.want)
			}
		})
	}
	for _, f := range []string{footerMenu, footerConfirm} {
		if n := utf8.RuneCountInString(f); n > 62 {
			t.Errorf("footer %q is %d columns", f, n)
		}
	}
}

func TestMenuOpensAndNavigates(t *testing.T) {
	tour, last := allLessons(t)

	m, c := newModelAll(t, lessonState(tour, 0, false))
	m, cmd := press(m, "m")
	if isQuit(cmd) {
		t.Fatal("m must not quit")
	}
	body, footer := viewParts(m)
	if trimLines(body) != menuTourStep || footer != footerMenu {
		t.Fatalf("menu view:\n%s\nfooter %q", body, footer)
	}
	m, _ = press(m, "up")
	if b, _ := viewParts(m); trimLines(b) != menuTourStep {
		t.Fatalf("up at the top moved the cursor:\n%s", b)
	}
	m, _ = press(m, "down")
	if b, _ := viewParts(m); trimLines(b) != menuTour {
		t.Fatalf("down did not select Restart this lesson:\n%s", b)
	}
	m, _ = press(m, "down")
	if b, _ := viewParts(m); trimLines(b) != menuTourGoto {
		t.Fatalf("down did not select Go to a lesson:\n%s", b)
	}
	m, _ = press(m, "down")
	if b, _ := viewParts(m); trimLines(b) != menuTourOver {
		t.Fatalf("down did not select Start over:\n%s", b)
	}
	m, _ = press(m, "down")
	if b, _ := viewParts(m); trimLines(b) != menuTourSkp {
		t.Fatalf("down did not select Skip:\n%s", b)
	}
	m, _ = press(m, "j")
	if b, _ := viewParts(m); trimLines(b) != menuTourSkp {
		t.Fatalf("down at the bottom moved the cursor:\n%s", b)
	}
	m, _ = press(m, "k")
	if b, _ := viewParts(m); trimLines(b) != menuTourOver {
		t.Fatalf("k did not select Start over:\n%s", b)
	}
	noAction(t, c)

	m2, _ := newModelAll(t, lessonState(last, 0, false))
	m2, _ = press(m2, "m")
	if b, f := viewParts(m2); trimLines(b) != menuLastStep || f != footerMenu {
		t.Fatalf("menu of lesson 1:\n%s\nfooter %q", b, f)
	}
	m2, _ = press(m2, "down")
	if b, _ := viewParts(m2); trimLines(b) != menuLast {
		t.Fatalf("down did not select Restart this lesson:\n%s", b)
	}
	m2, _ = press(m2, "down")
	m2, _ = press(m2, "down")
	if b, _ := viewParts(m2); trimLines(b) != menuLastOver {
		t.Fatalf("down did not select Start over:\n%s", b)
	}
	m2, _ = press(m2, "down")
	if b, _ := viewParts(m2); trimLines(b) != menuLastOver {
		t.Fatalf("down moved the cursor past the last item:\n%s", b)
	}
}

func menuLabels(m Model) []string {
	var out []string
	for _, it := range m.available() {
		out = append(out, it.label(m))
	}
	return out
}

func TestMenuItemsByState(t *testing.T) {
	tour, last := allLessons(t)
	cases := []struct {
		name string
		l    lesson.Lesson
		step int
		done bool
		want []string
	}{
		{"step not done", tour, 1, false, []string{"Restart this step", "Restart this lesson", "Go to a lesson", "Start over", "Skip this lesson"}},
		{"step done", tour, 1, true, []string{"Restart this step", "Restart this lesson", "Go to a lesson", "Start over", "Skip this lesson"}},
		{"not skippable", last, 2, false, []string{"Restart this step", "Restart this lesson", "Go to a lesson", "Start over"}},
		{"complete with next", tour, len(tour.Steps), false, []string{"Restart the last step", "Restart this lesson", "Go to a lesson", "Start over"}},
		{"complete last lesson", last, len(last.Steps), false, []string{"Restart the last step", "Restart this lesson", "Go to a lesson", "Start over"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := newModelAll(t, lessonState(tc.l, tc.step, tc.done))
			if got := menuLabels(m); strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Fatalf("items = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMenuBackAndQuit(t *testing.T) {
	tour, _ := allLessons(t)
	for _, back := range []string{"esc", "m"} {
		m, c := newModelAll(t, lessonState(tour, 0, false))
		m, _ = press(m, "m")
		m, cmd := press(m, back)
		if isQuit(cmd) {
			t.Fatalf("%s in the menu must not quit", back)
		}
		if b, f := viewParts(m); !strings.Contains(b, tour.Title) || f != footerBase+" · s skip" {
			t.Fatalf("%s: not back in the lesson view:\n%s\nfooter %q", back, b, f)
		}
		noAction(t, c)
	}
	for _, k := range []string{"q", "ctrl+c"} {
		m, c := newModelAll(t, lessonState(tour, 0, false))
		m, _ = press(m, "m")
		if _, cmd := press(m, k); !isQuit(cmd) {
			t.Errorf("%s in the menu must quit", k)
		}
		noAction(t, c)
	}
}

func TestMenuKeepsScrollPosition(t *testing.T) {
	tour, _ := allLessons(t)
	c := testutil.StartServer(t, engine.Session)
	for k, v := range lessonState(tour, 2, false) {
		if err := c.SetGlobalOption(k, v); err != nil {
			t.Fatal(err)
		}
	}
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	var tm tea.Model = New(c, ls)
	tm, _ = tm.Update(tea.WindowSizeMsg{Width: 62, Height: 10})
	m := tm.(Model)
	m, _ = press(m, "j")
	m, _ = press(m, "j")
	want := m.vp.YOffset()
	if want == 0 {
		t.Fatal("the lesson view did not scroll; the test proves nothing")
	}
	m, _ = press(m, "m")
	m, _ = press(m, "esc")
	if got := m.vp.YOffset(); got != want {
		t.Fatalf("YOffset = %d after the menu, want %d", got, want)
	}
}

func TestConfirmRestart(t *testing.T) {
	tour, _ := allLessons(t)

	open := func() (Model, tmux.Client) {
		m, c := newModelAll(t, lessonState(tour, 1, true))
		m, _ = press(m, "m")
		m, _ = press(m, "down") // Restart this lesson
		m, cmd := press(m, "enter")
		if isQuit(cmd) {
			t.Fatal("Enter on Restart must ask first")
		}
		if b, f := viewParts(m); trimLines(b) != confirmText || f != footerConfirm {
			t.Fatalf("confirm view:\n%s\nfooter %q", b, f)
		}
		noAction(t, c)
		return m, c
	}

	m, c := open()
	if _, cmd := press(m, "y"); !isQuit(cmd) {
		t.Fatal("y must quit")
	}
	if v, _, _ := c.GlobalOption(engine.OptAction); v != "restart:"+tour.ID {
		t.Fatalf("@ltx_action = %q, want restart:%s", v, tour.ID)
	}

	for _, k := range []string{"n", "esc"} {
		m, c := open()
		m, cmd := press(m, k)
		if isQuit(cmd) {
			t.Fatalf("%s must not quit", k)
		}
		if b, f := viewParts(m); trimLines(b) != menuTour || f != footerMenu {
			t.Fatalf("%s: not back in the menu:\n%s\nfooter %q", k, b, f)
		}
		noAction(t, c)
	}

	m, c = open()
	for _, k := range []string{"enter", "enter", "x", "m", "s", "j", "down"} {
		var cmd tea.Cmd
		m, cmd = press(m, k)
		if cmd != nil && isQuit(cmd) {
			t.Fatalf("%s in the confirm view must do nothing", k)
		}
		if b, f := viewParts(m); trimLines(b) != confirmText || f != footerConfirm {
			t.Fatalf("%s changed the confirm view:\n%s\nfooter %q", k, b, f)
		}
	}
	noAction(t, c)

	for _, k := range []string{"q", "ctrl+c"} {
		m, c := open()
		if _, cmd := press(m, k); !isQuit(cmd) {
			t.Errorf("%s in the confirm view must quit", k)
		}
		noAction(t, c)
	}
}

func TestConfirmRestartStep(t *testing.T) {
	tour, last := allLessons(t)
	cases := []struct {
		name    string
		l       lesson.Lesson
		step    int
		done    bool
		confirm string
		request string
	}{
		{"step 1", tour, 0, false, confirmStep1, "restart-step:tour:0"},
		{"step 2", tour, 1, false, confirmStep2, "restart-step:tour:1"},
		{"step 4", tour, 3, false, confirmStep4, "restart-step:tour:3"},
		{"done step", tour, 3, true, confirmStep4, "restart-step:tour:3"},
		{"complete lesson", tour, len(tour.Steps), false, confirmStep4, "restart-step:tour:" + strconv.Itoa(len(tour.Steps)-1)},
		{"another lesson", last, 0, false, confirmStep1, "restart-step:" + last.ID + ":0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			open := func() (Model, tmux.Client) {
				m, c := newModelAll(t, lessonState(tc.l, tc.step, tc.done))
				m, _ = press(m, "m")
				m, cmd := press(m, "enter") // Restart this step is first
				if isQuit(cmd) {
					t.Fatal("Enter on Restart this step must ask first")
				}
				if b, f := viewParts(m); trimLines(b) != tc.confirm || f != footerConfirm {
					t.Fatalf("confirm view:\n%s\nfooter %q, want:\n%s", b, f, tc.confirm)
				}
				noAction(t, c)
				return m, c
			}

			m, c := open()
			if _, cmd := press(m, "y"); !isQuit(cmd) {
				t.Fatal("y must quit")
			}
			if v, _, _ := c.GlobalOption(engine.OptAction); v != tc.request {
				t.Fatalf("@ltx_action = %q, want %q", v, tc.request)
			}

			for _, k := range []string{"n", "esc"} {
				m, c := open()
				m, cmd := press(m, k)
				if isQuit(cmd) {
					t.Fatalf("%s must not quit", k)
				}
				if _, f := viewParts(m); f != footerMenu {
					t.Fatalf("%s: not back in the menu, footer %q", k, f)
				}
				if got := menuLabels(m); len(got) < 2 || m.cursor != 0 {
					t.Fatalf("%s: menu %q cursor %d, want the cursor on the first item", k, got, m.cursor)
				}
				noAction(t, c)
			}
		})
	}
}

// The confirmation texts fit the popup of an 80-column terminal (62 columns).
func TestRestartStepConfirmFits(t *testing.T) {
	for _, s := range []string{confirmStep1, confirmStep2, confirmStep4} {
		for _, ln := range strings.Split(s, "\n") {
			if n := utf8.RuneCountInString(ln); n > 62 {
				t.Errorf("line %q is %d columns, want at most 62", ln, n)
			}
		}
	}
}

func TestMenuSkipRunsAtOnce(t *testing.T) {
	tour, _ := allLessons(t)
	m, c := newModelAll(t, lessonState(tour, 0, false))
	m, _ = press(m, "m")
	m, _ = press(m, "down")
	m, _ = press(m, "down")
	m, _ = press(m, "down")
	m, _ = press(m, "down")
	if _, cmd := press(m, "enter"); !isQuit(cmd) {
		t.Fatal("Enter on Skip must quit")
	}
	if v, _, _ := c.GlobalOption(engine.OptAction); v != "skip:tour" {
		t.Fatalf("@ltx_action = %q, want skip:tour", v)
	}
}

func TestMenuUnknownState(t *testing.T) {
	c := testutil.StartServer(t, engine.Session)
	var tm tea.Model = New(c, []lesson.Lesson{demo(t)})
	tm, _ = tm.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	m, _ := press(tm.(Model), "m")
	if b, f := viewParts(m); trimLines(b) != "  ## No actions available." || f != footerMenu {
		t.Fatalf("menu:\n%s\nfooter %q", b, f)
	}
	if _, cmd := press(m, "enter"); cmd != nil && isQuit(cmd) {
		t.Fatal("Enter with no action must do nothing")
	}
	noAction(t, c)
}

// openedInMenu is newModelAll for a popup opened in the menu, at w by h.
func openedInMenu(t *testing.T, opts map[string]string, w, h int) (Model, tmux.Client) {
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
	var tm tea.Model = NewMenu(c, ls)
	tm, _ = tm.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return tm.(Model), c
}

func TestOpenedInMenu(t *testing.T) {
	tour, _ := allLessons(t)
	m, c := openedInMenu(t, lessonState(tour, 0, false), 100, 30)
	if b, f := viewParts(m); trimLines(b) != menuTourStep || f != footerMenu {
		t.Fatalf("view:\n%s\nfooter %q", b, f)
	}
	if m.cursor != 0 {
		t.Fatalf("cursor = %d, want 0", m.cursor)
	}
	noAction(t, c)
}

// The lesson view reached from a popup opened in the menu is where prefix T
// would have opened it, and from then on it keeps its position as usual.
func TestOpenedInMenuThenLesson(t *testing.T) {
	tour, _ := allLessons(t)
	const w, h = 62, 10
	for _, tc := range []struct {
		name     string
		step     int
		scrolled bool
	}{
		{"step 1", 0, false},
		{"later step", 2, true},
	} {
		for _, way := range [][]string{{"esc"}, {"m"}, {"3", "enter"}} { // the last one through the list
			t.Run(tc.name+" "+strings.Join(way, " "), func(t *testing.T) {
				opts := lessonState(tour, tc.step, false)
				ls, err := lesson.LoadAll(lessons.FS)
				if err != nil {
					t.Fatal(err)
				}
				normal, _ := newModelWith(t, ls, opts, w, h)
				want := normal.vp.YOffset()
				if (want != 0) != tc.scrolled {
					t.Fatalf("a normal popup opens at YOffset %d; the test proves nothing", want)
				}

				m, c := openedInMenu(t, opts, w, h)
				for _, k := range way {
					var cmd tea.Cmd
					m, cmd = press(m, k)
					if isQuit(cmd) {
						t.Fatalf("%s must not quit", k)
					}
				}
				if m.view != viewLesson || m.vp.YOffset() != want {
					t.Fatalf("view %d at YOffset %d, want the lesson at %d", m.view, m.vp.YOffset(), want)
				}
				if m.View().Content != normal.View().Content {
					t.Fatalf("lesson view:\n%s\nwant:\n%s", plain(m.View().Content), plain(normal.View().Content))
				}

				m, _ = press(m, "j")
				moved := m.vp.YOffset()
				if moved == want {
					t.Fatal("the lesson view did not scroll; the test proves nothing")
				}
				m, _ = press(m, "m")
				if b, f := viewParts(m); !strings.Contains(b, "## Actions") || f != footerMenu {
					t.Fatalf("m did not open the menu again:\n%s\nfooter %q", b, f)
				}
				m, _ = press(m, "esc")
				if got := m.vp.YOffset(); got != moved {
					t.Fatalf("YOffset = %d after the menu, want %d", got, moved)
				}
				noAction(t, c)
			})
		}
	}
}

func TestOpenedInMenuKeys(t *testing.T) {
	tour, _ := allLessons(t)
	for _, k := range []string{"1", "2", "3", "4", "5", "9", "down", "enter"} {
		byM, mQuit, mAction := menuAfter(t, tour, k)

		m, c := openedInMenu(t, lessonState(tour, 1, false), 100, 30)
		m, cmd := press(m, k)
		action, _, err := c.GlobalOption(engine.OptAction)
		if err != nil {
			t.Fatal(err)
		}
		if m.view != byM.view || m.cursor != byM.cursor || isQuit(cmd) != mQuit || action != mAction ||
			(!mQuit && m.View().Content != byM.View().Content) {
			t.Errorf("%s: view %d, cursor %d, quit %v, request %q; after m: view %d, cursor %d, quit %v, request %q",
				k, m.view, m.cursor, isQuit(cmd), action, byM.view, byM.cursor, mQuit, mAction)
		}
	}
	for _, k := range []string{"q", "ctrl+c"} {
		m, c := openedInMenu(t, lessonState(tour, 0, false), 100, 30)
		if _, cmd := press(m, k); !isQuit(cmd) {
			t.Errorf("%s in the menu must quit", k)
		}
		noAction(t, c)
	}
}

func TestOpenedInMenuUnknownState(t *testing.T) {
	m, c := openedInMenu(t, nil, 80, 20)
	if b, f := viewParts(m); trimLines(b) != "  ## No actions available." || f != footerMenu {
		t.Fatalf("menu:\n%s\nfooter %q", b, f)
	}
	if _, cmd := press(m, "q"); !isQuit(cmd) {
		t.Fatal("q must quit")
	}
	m, _ = press(m, "esc")
	if b, _ := viewParts(m); !strings.Contains(b, "not available") {
		t.Fatalf("missing state not reported:\n%s", b)
	}
	noAction(t, c)
}

const (
	footerList = "↑/↓ choose · Enter open · Esc back · q close"

	listExample = "  ## Lessons\n\n" +
		"    0 ✓ Tour: how this tutorial works\n" +
		"    1 ✓ Prefix, help and the command prompt\n" +
		"  > 2 ▶ Create and move between panes · step 3 of 9\n" +
		"    3 ○ Resize and arrange panes\n" +
		"    4 ○ Windows"

	gotoStart1    = "It starts at step 1."
	gotoStartAt2  = "It continues at step 2 of 6; step 1 is set up again."
	gotoStartAt4  = "It continues at step 4 of 6; steps 1 to 3 are set up\n  again." // wrapped
	gotoEverySess = "Everything open in the tutorial session is closed."
)

func withLessons(l lesson.Lesson, step int, done bool, states map[string]progress.LessonState) map[string]string {
	opts := lessonState(l, step, done)
	if states != nil {
		data, err := json.Marshal(states)
		if err != nil {
			panic(err)
		}
		opts[engine.OptLessons] = string(data)
	}
	return opts
}

func newModelWith(t *testing.T, ls []lesson.Lesson, opts map[string]string, w, h int) (Model, tmux.Client) {
	t.Helper()
	c := testutil.StartServer(t, engine.Session)
	for k, v := range opts {
		if err := c.SetGlobalOption(k, v); err != nil {
			t.Fatal(err)
		}
	}
	var tm tea.Model = New(c, ls)
	tm, _ = tm.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return tm.(Model), c
}

// firstFiveLessons returns the lessons that the exact texts of the list tests
// are written against, so that a new lesson does not change them.
func firstFiveLessons(t *testing.T) []lesson.Lesson {
	t.Helper()
	return realLessons(t)[:5]
}

func realLessons(t *testing.T) []lesson.Lesson {
	t.Helper()
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) < 5 || ls[2].ID != "panes-create-move" || ls[3].ID != "panes-arrange" || ls[4].ID != "windows" || len(ls[2].Steps) != 9 || len(ls[3].Steps) != 6 {
		t.Fatalf("unexpected embedded lessons: %d", len(ls))
	}
	return ls
}

func openList(t *testing.T, m Model) Model {
	t.Helper()
	m, _ = press(m, "m")
	for m.available()[m.cursor].id != "goto" {
		m, _ = press(m, "down")
	}
	m, cmd := press(m, "enter")
	if isQuit(cmd) {
		t.Fatal("Enter on Go to a lesson must not quit")
	}
	return m
}

func listAt(m Model, i int) Model {
	for m.listCursor < i {
		m, _ = press(m, "down")
	}
	for m.listCursor > i {
		m, _ = press(m, "up")
	}
	return m
}

func TestListShowsMarksAndSteps(t *testing.T) {
	ls := firstFiveLessons(t)
	states := map[string]progress.LessonState{
		"tour":              {Step: 4, Completed: true},
		"prefix-and-prompt": {Step: 5, Completed: true},
		"panes-create-move": {Step: 2},
	}
	m, c := newModelWith(t, ls, withLessons(ls[2], 2, false, states), 100, 30)
	m = openList(t, m)
	body, footer := viewParts(m)
	if trimLines(body) != listExample || footer != footerList {
		t.Fatalf("list view:\n%s\nfooter %q", body, footer)
	}
	if m.listCursor != 2 {
		t.Fatalf("cursor = %d, want the current lesson (2)", m.listCursor)
	}
	noAction(t, c)

	// A done step counts: the lesson opens at the next step.
	m2, _ := newModelWith(t, ls, withLessons(ls[2], 2, true, states), 100, 30)
	m2 = openList(t, m2)
	if b, _ := viewParts(m2); !strings.Contains(b, "> 2 ▶ Create and move between panes · step 4 of 9") {
		t.Fatalf("list view with a done step:\n%s", b)
	}

	// The current lesson's place comes from the engine state, not the map; a
	// lesson left partway elsewhere shows its own place.
	states["panes-arrange"] = progress.LessonState{Step: 3}
	states["panes-create-move"] = progress.LessonState{Step: 7}
	m3, _ := newModelWith(t, ls, withLessons(ls[2], 2, false, states), 100, 30)
	m3 = openList(t, m3)
	b, _ := viewParts(m3)
	if !strings.Contains(b, "2 ▶ Create and move between panes · step 3 of 9") ||
		!strings.Contains(b, "3 ○ Resize and arrange panes · step 4 of 6") {
		t.Fatalf("list view:\n%s", b)
	}

	m4, _ := newModelWith(t, ls, withLessons(ls[2], 9, false, states), 100, 30)
	m4 = openList(t, m4)
	if b, _ := viewParts(m4); !strings.Contains(trimLines(b), "> 2 ▶ Create and move between panes\n") {
		t.Fatalf("list view of a complete lesson:\n%s", b)
	}
}

func TestListWithoutLessonStates(t *testing.T) {
	ls := firstFiveLessons(t)
	for name, v := range map[string]string{"missing": "", "invalid": "{not json", "wrong type": `[1,2]`} {
		t.Run(name, func(t *testing.T) {
			opts := lessonState(ls[1], 2, false)
			if v != "" {
				opts[engine.OptLessons] = v
			}
			m, _ := newModelWith(t, ls, opts, 100, 30)
			m = openList(t, m)
			want := "  ## Lessons\n\n" +
				"    0 ○ Tour: how this tutorial works\n" +
				"  > 1 ▶ Prefix, help and the command prompt · step 3 of 5\n" +
				"    2 ○ Create and move between panes\n" +
				"    3 ○ Resize and arrange panes\n" +
				"    4 ○ Windows"
			if b, f := viewParts(m); trimLines(b) != want || f != footerList {
				t.Fatalf("list view:\n%s\nfooter %q", b, f)
			}
			m = listAt(m, 3)
			m, _ = press(m, "enter")
			if b, _ := viewParts(m); !strings.Contains(b, gotoStart1) {
				t.Fatalf("confirm:\n%s", b)
			}
		})
	}
}

func TestListNavigation(t *testing.T) {
	ls := firstFiveLessons(t)
	m, c := newModelWith(t, ls, withLessons(ls[2], 2, false, nil), 100, 30)
	m = openList(t, m)
	cursorLine := func(m Model) string {
		b, _ := viewParts(m)
		for _, ln := range strings.Split(b, "\n") {
			if strings.HasPrefix(ln, "  > ") {
				return ln
			}
		}
		t.Fatalf("no cursor line:\n%s", b)
		return ""
	}
	if got := cursorLine(m); !strings.Contains(got, "2 ▶ Create") {
		t.Fatalf("cursor line = %q, want the current lesson", got)
	}
	m, _ = press(m, "down")
	if got := cursorLine(m); !strings.Contains(got, "3 ○ Resize") {
		t.Fatalf("down: cursor line = %q", got)
	}
	m, _ = press(m, "j")
	if got := cursorLine(m); !strings.Contains(got, "4 ○ Windows") {
		t.Fatalf("j: cursor line = %q", got)
	}
	m, _ = press(m, "down")
	if got := cursorLine(m); !strings.Contains(got, "4 ○ Windows") {
		t.Fatalf("down at the bottom: cursor line = %q", got)
	}
	m, _ = press(m, "k")
	m, _ = press(m, "up")
	m, _ = press(m, "up")
	m, _ = press(m, "up")
	if got := cursorLine(m); !strings.Contains(got, "Tour") {
		t.Fatalf("up: cursor line = %q", got)
	}
	m, _ = press(m, "up")
	if got := cursorLine(m); !strings.Contains(got, "Tour") {
		t.Fatalf("up at the top: cursor line = %q", got)
	}
	noAction(t, c)

	m = listAt(m, 2)
	m, cmd := press(m, "enter")
	if isQuit(cmd) {
		t.Fatal("Enter on the current lesson must not quit")
	}
	if b, f := viewParts(m); m.view != viewLesson || strings.Contains(b, "## Lessons") || f != footerBase {
		t.Fatalf("not back in the lesson view:\n%s\nfooter %q", b, f)
	}
	noAction(t, c)

	m = openList(t, m)
	m, cmd = press(m, "esc")
	if isQuit(cmd) {
		t.Fatal("esc in the list must not quit")
	}
	if b, f := viewParts(m); !strings.Contains(trimLines(b), "> 3 Go to a lesson") || f != footerMenu {
		t.Fatalf("not back in the menu:\n%s\nfooter %q", b, f)
	}
	for _, k := range []string{"q", "ctrl+c"} {
		m2 := openList(t, m)
		if _, cmd := press(m2, k); !isQuit(cmd) {
			t.Errorf("%s in the list must quit", k)
		}
	}
	noAction(t, c)
}

func synthetic(n int) []lesson.Lesson {
	var out []lesson.Lesson
	for i := 0; i < n; i++ {
		out = append(out, lesson.Lesson{
			ID:    fmt.Sprintf("l%02d", i),
			Title: fmt.Sprintf("Synthetic lesson number %d", i),
			Steps: []lesson.Step{{Task: "a"}, {Task: "b"}, {Task: "c"}},
		})
	}
	return out
}

func TestListScrollsToTheCursor(t *testing.T) {
	ls := synthetic(40)
	m, _ := newModelWith(t, ls, lessonState(ls[0], 1, false), 62, 8) // 7 rows
	m = openList(t, m)
	visible := func(m Model, i int) {
		t.Helper()
		b, _ := viewParts(m)
		mark := "○"
		if i == 0 {
			mark = "▶"
		}
		if want := fmt.Sprintf("  > %2d %s Synthetic lesson number %d", i, mark, i); !strings.Contains(b, want) {
			t.Fatalf("cursor at %d: not visible:\n%s", i, b)
		}
		if n := strings.Count("\n"+b, "\n  > "); n != 1 {
			t.Fatalf("cursor at %d: %d cursor lines:\n%s", i, n, b)
		}
	}
	visible(m, 0)
	for i := 1; i < 40; i++ {
		m, _ = press(m, "down")
		visible(m, i)
	}
	for i := 38; i >= 0; i-- {
		m, _ = press(m, "up")
		visible(m, i)
	}
	if b, _ := viewParts(m); !strings.HasPrefix(trimLines(b), "  ## Lessons\n") {
		t.Fatalf("at the top the header must show again:\n%s", b)
	}
	m2, _ := newModelWith(t, ls, lessonState(ls[35], 1, false), 62, 8)
	m2 = openList(t, m2)
	if b, _ := viewParts(m2); !strings.Contains(b, "> 35 ▶ Synthetic lesson number 35") {
		t.Fatalf("the current lesson is not visible:\n%s", b)
	}
}

func TestListTruncatesTheTitle(t *testing.T) {
	long := strings.Repeat("Very long title ", 8)
	ls := []lesson.Lesson{
		{ID: "a", Title: long, Steps: make([]lesson.Step, 9)},
		{ID: "b", Title: long, Steps: make([]lesson.Step, 9)},
		{ID: "c", Title: "Short", Steps: make([]lesson.Step, 3)},
	}
	states := map[string]progress.LessonState{"a": {Step: 9, Completed: true}, "b": {Step: 2}}
	m, _ := newModelWith(t, ls, withLessons(ls[1], 2, false, states), 62, 20)
	m = openList(t, m)
	b, _ := viewParts(m)
	lines := strings.Split(trimLines(b), "\n")
	if len(lines) != 5 {
		t.Fatalf("list view:\n%s", b)
	}
	for _, ln := range lines[2:] {
		if n := utf8.RuneCountInString(ln); n > 60 {
			t.Errorf("line %q is %d columns", ln, n)
		}
	}
	if !strings.HasPrefix(lines[2], "    0 ✓ Very long title ") || !strings.HasSuffix(lines[2], "…") {
		t.Errorf("completed line = %q", lines[2])
	}
	if !strings.HasPrefix(lines[3], "  > 1 ▶ Very long title ") || !strings.HasSuffix(lines[3], "…  · step 3 of 9") && !strings.HasSuffix(lines[3], "… · step 3 of 9") {
		t.Errorf("current line = %q, want the mark kept, the title cut and the suffix whole", lines[3])
	}
	if n := utf8.RuneCountInString(lines[3]); n != 60 {
		t.Errorf("current line is %d columns, want it filled to 60", n)
	}
	if lines[4] != "    2 ○ Short" {
		t.Errorf("short line = %q", lines[4])
	}
}

func TestGotoConfirmTexts(t *testing.T) {
	ls := firstFiveLessons(t)
	states := map[string]progress.LessonState{
		"tour":              {Step: 4, Completed: true},
		"prefix-and-prompt": {Step: 5, Completed: true},
		"panes-arrange":     {Step: 1},
	}
	confirm := func(title, start, leave string) string {
		s := "  ## Go to this lesson?\n\n  " + title + "\n\n  " + gotoEverySess + "\n  " + start
		if leave != "" {
			s += "\n  " + leave
		}
		return s
	}
	leave4 := "The lesson you leave keeps its place at step 4."
	cases := []struct {
		name   string
		cur    lesson.Lesson
		step   int
		done   bool
		target int
		set    map[string]progress.LessonState
		want   string
	}{
		{"never started", ls[2], 3, false, 3, nil, confirm(ls[3].Title, gotoStart1, leave4)},
		{"finished", ls[2], 3, false, 1, states, confirm(ls[1].Title, gotoStart1, leave4)},
		{"place 1", ls[2], 3, false, 3, states, confirm(ls[3].Title, gotoStartAt2, leave4)},
		{"place 3", ls[2], 3, false, 3, map[string]progress.LessonState{"panes-arrange": {Step: 3}}, confirm(ls[3].Title, gotoStartAt4, leave4)},
		{"leave at a done step", ls[2], 3, true, 0, states, confirm(ls[0].Title, gotoStart1, "The lesson you leave keeps its place at step 5.")},
		{"no leave line at step 1", ls[2], 0, false, 0, states, confirm(ls[0].Title, gotoStart1, "")},
		{"no leave line when complete", ls[2], 9, false, 3, states, confirm(ls[3].Title, gotoStartAt2, "")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			open := func() (Model, tmux.Client) {
				m, c := newModelWith(t, ls, withLessons(tc.cur, tc.step, tc.done, tc.set), 62, 20)
				m = openList(t, m)
				m = listAt(m, tc.target)
				m, cmd := press(m, "enter")
				if isQuit(cmd) {
					t.Fatal("Enter on another lesson must ask first")
				}
				if b, f := viewParts(m); trimLines(b) != tc.want || f != footerConfirm {
					t.Fatalf("confirm view:\n%s\nfooter %q, want:\n%s", b, f, tc.want)
				}
				noAction(t, c)
				return m, c
			}
			m, c := open()
			if _, cmd := press(m, "y"); !isQuit(cmd) {
				t.Fatal("y must quit")
			}
			if v, _, _ := c.GlobalOption(engine.OptAction); v != "goto:"+tc.cur.ID+":"+ls[tc.target].ID {
				t.Fatalf("@ltx_action = %q", v)
			}
			for _, k := range []string{"n", "esc"} {
				m, c := open()
				m, cmd := press(m, k)
				if isQuit(cmd) {
					t.Fatalf("%s must not quit", k)
				}
				if b, f := viewParts(m); !strings.HasPrefix(trimLines(b), "  ## Lessons\n") || f != footerList || m.listCursor != tc.target {
					t.Fatalf("%s: not back in the list:\n%s\nfooter %q", k, b, f)
				}
				noAction(t, c)
			}
			m, c = open()
			for _, k := range []string{"enter", "enter", "x", "m", "s", "j", "down"} {
				var cmd tea.Cmd
				m, cmd = press(m, k)
				if cmd != nil && isQuit(cmd) {
					t.Fatalf("%s in the goto confirmation must do nothing", k)
				}
				if b, f := viewParts(m); trimLines(b) != tc.want || f != footerConfirm {
					t.Fatalf("%s changed the confirm view:\n%s", k, b)
				}
			}
			noAction(t, c)
			for _, k := range []string{"q", "ctrl+c"} {
				m, c := open()
				if _, cmd := press(m, k); !isQuit(cmd) {
					t.Errorf("%s must quit", k)
				}
				noAction(t, c)
			}
		})
	}
}

func TestGotoConfirmShortensLongTitle(t *testing.T) {
	long := strings.Repeat("Very long title ", 8)
	ls := []lesson.Lesson{
		{ID: "a", Title: "A", Steps: make([]lesson.Step, 3)},
		{ID: "b", Title: long, Steps: make([]lesson.Step, 3)},
	}
	m, _ := newModelWith(t, ls, lessonState(ls[0], 0, false), 62, 20)
	m = openList(t, m)
	m = listAt(m, 1)
	m, _ = press(m, "enter")
	b, _ := viewParts(m)
	lines := strings.Split(trimLines(b), "\n")
	if n := utf8.RuneCountInString(lines[2]); n != 60 || !strings.HasSuffix(lines[2], "…") || !strings.HasPrefix(lines[2], "  Very long title") {
		t.Fatalf("title line = %q (%d columns)", lines[2], n)
	}
}

func TestStartOverConfirm(t *testing.T) {
	ls := firstFiveLessons(t)
	want := "  ## Start over?\n\n  All ✓ marks and places are cleared, everything open in\n  the tutorial session is closed, and you begin again at\n  the first lesson."
	open := func() (Model, tmux.Client) {
		m, c := newModelWith(t, ls, withLessons(ls[2], 3, false, nil), 62, 20)
		m, _ = press(m, "m")
		for m.available()[m.cursor].id != "start-over" {
			m, _ = press(m, "down")
		}
		m, cmd := press(m, "enter")
		if isQuit(cmd) {
			t.Fatal("Enter on Start over must ask first")
		}
		if b, f := viewParts(m); trimLines(b) != want || f != footerConfirm {
			t.Fatalf("confirm view:\n%s\nfooter %q", b, f)
		}
		noAction(t, c)
		return m, c
	}
	m, c := open()
	if _, cmd := press(m, "y"); !isQuit(cmd) {
		t.Fatal("y must quit")
	}
	if v, _, _ := c.GlobalOption(engine.OptAction); v != "start-over:"+ls[2].ID {
		t.Fatalf("@ltx_action = %q", v)
	}
	for _, k := range []string{"n", "esc"} {
		m, c := open()
		m, cmd := press(m, k)
		if isQuit(cmd) {
			t.Fatalf("%s must not quit", k)
		}
		if b, f := viewParts(m); !strings.Contains(trimLines(b), "> 4 Start over") || f != footerMenu {
			t.Fatalf("%s: not back in the menu:\n%s", k, b)
		}
		noAction(t, c)
	}
	m, c = open()
	for _, k := range []string{"enter", "x", "m", "j"} {
		var cmd tea.Cmd
		m, cmd = press(m, k)
		if cmd != nil && isQuit(cmd) {
			t.Fatalf("%s in the confirm view must do nothing", k)
		}
	}
	if b, _ := viewParts(m); trimLines(b) != want {
		t.Fatalf("other keys changed the confirm view:\n%s", b)
	}
	noAction(t, c)
}

// Every line of the new texts fits the popup of an 80-column terminal, for the
// real lessons, in the worst cases.
func TestLessonMenuTextsFit(t *testing.T) {
	ls := realLessons(t)
	check := func(what, s string) {
		t.Helper()
		for _, ln := range strings.Split(plain(s), "\n") {
			if n := utf8.RuneCountInString(ln); n > 62 {
				t.Errorf("%s: line %q is %d columns, want at most 62", what, ln, n)
			}
		}
	}
	check("start over", startOverText)
	check("footer", footerList)
	for _, it := range menuItems {
		check("help of "+it.id, it.help)
		check("label of "+it.id, it.label(Model{}))
	}
	states := map[string]progress.LessonState{}
	for _, l := range ls {
		states[l.ID] = progress.LessonState{Step: len(l.Steps) - 1, Completed: true}
	}
	for ci, cur := range ls {
		m, _ := newModelWith(t, ls, withLessons(cur, len(cur.Steps)-1, true, states), 62, 20)
		m = openList(t, m)
		check("list at "+cur.ID, m.listText())
		for ti := range ls {
			m = listAt(m, ti)
			check(fmt.Sprintf("goto %d from %d", ti, ci), m.gotoText())
		}
	}
}

// menuAfter returns the model, whether the last key closed the popup, and the
// request.
func menuAfter(t *testing.T, l lesson.Lesson, keys ...string) (Model, bool, string) {
	t.Helper()
	m, c := newModelAll(t, lessonState(l, 1, false))
	m, _ = press(m, "m")
	var cmd tea.Cmd
	for _, k := range keys {
		m, cmd = press(m, k)
	}
	action, _, err := c.GlobalOption(engine.OptAction)
	if err != nil {
		t.Fatal(err)
	}
	return m, isQuit(cmd), action
}

func TestMenuDigitsRunTheItem(t *testing.T) {
	tour, last := allLessons(t)
	type result struct {
		view   view
		action string
	}
	// Items 1 to 4 are offered in both; the tour has Skip as the fifth.
	four := []result{{viewConfirm, ""}, {viewConfirm, ""}, {viewList, ""}, {viewConfirm, ""}}
	cases := []struct {
		name string
		l    lesson.Lesson
		want []result // by item number, from 1
	}{
		{"tour", tour, append(four[:4:4], result{viewMenu, "skip:" + tour.ID})},
		{"not skippable", last, four},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for i, want := range tc.want {
				n := strconv.Itoa(i + 1)
				var arrows []string
				for range i {
					arrows = append(arrows, "down")
				}
				byEnter, enterQuit, enterAction := menuAfter(t, tc.l, append(arrows, "enter")...)
				got, quit, action := menuAfter(t, tc.l, n)
				if got.view != want.view || action != want.action || quit != (want.action != "") {
					t.Errorf("%s: view %d, request %q, quit %v; want view %d, request %q", n, got.view, action, quit, want.view, want.action)
				}
				// An action that closes the popup does not redraw it.
				redrawn := !quit && got.View().Content != byEnter.View().Content
				if got.view != byEnter.view || got.cursor != byEnter.cursor || redrawn ||
					quit != enterQuit || action != enterAction {
					t.Errorf("%s differs from Enter on item %s (request %q, want %q):\n%s\nwant:\n%s",
						n, n, action, enterAction, plain(got.View().Content), plain(byEnter.View().Content))
				}
			}
			before, _, _ := menuAfter(t, tc.l, "down")
			none := []string{"0"}
			for n := len(tc.want) + 1; n <= 9; n++ {
				none = append(none, strconv.Itoa(n))
			}
			m, c := newModelAll(t, lessonState(tc.l, 1, false))
			m, _ = press(m, "m")
			m, _ = press(m, "down")
			for _, k := range none {
				var cmd tea.Cmd
				m, cmd = press(m, k)
				if isQuit(cmd) || m.view != viewMenu || m.cursor != 1 || m.View().Content != before.View().Content {
					t.Fatalf("%s must do nothing:\n%s", k, plain(m.View().Content))
				}
			}
			noAction(t, c)
		})
	}
}

func TestListDigitsMoveTheCursor(t *testing.T) {
	ls := realLessons(t)
	cur := ls[2]
	for i, target := range ls {
		t.Run(target.ID, func(t *testing.T) {
			m, c := newModelWith(t, ls, withLessons(cur, 2, false, nil), 62, 20)
			list := openList(t, m)
			arrows := listAt(list, i)
			got, cmd := press(list, strconv.Itoa(i))
			if isQuit(cmd) || got.view != viewList || got.listCursor != i {
				t.Fatalf("view %d, cursor %d, quit %v; want the list on lesson %d", got.view, got.listCursor, isQuit(cmd), i)
			}
			if got.View().Content != arrows.View().Content {
				t.Fatalf("list view:\n%s\nwant:\n%s", plain(got.View().Content), plain(arrows.View().Content))
			}
			noAction(t, c)
			got, _ = press(got, "enter")
			arrows, _ = press(arrows, "enter")
			if got.view != arrows.view || got.View().Content != arrows.View().Content {
				t.Fatalf("after Enter:\n%s\nwant:\n%s", plain(got.View().Content), plain(arrows.View().Content))
			}
			if target.ID == cur.ID {
				if got.view != viewLesson {
					t.Fatalf("view %d, want the lesson view", got.view)
				}
				noAction(t, c)
				return
			}
			if got.view != viewGoto {
				t.Fatalf("view %d, want the confirmation", got.view)
			}
			if _, cmd := press(got, "y"); !isQuit(cmd) {
				t.Fatal("y must quit")
			}
			if v, _, _ := c.GlobalOption(engine.OptAction); v != "goto:"+cur.ID+":"+target.ID {
				t.Fatalf("@ltx_action = %q", v)
			}
		})
	}

	m, c := newModelWith(t, ls, withLessons(cur, 2, false, nil), 62, 20)
	m, _ = press(m, "m")
	m, _ = press(m, "3")
	m, _ = press(m, "3")
	for n := len(ls); n <= 9; n++ {
		var cmd tea.Cmd
		m, cmd = press(m, strconv.Itoa(n))
		if isQuit(cmd) || m.view != viewList || m.listCursor != 3 {
			t.Fatalf("%d: view %d, cursor %d, want it to change nothing", n, m.view, m.listCursor)
		}
	}
	m, _ = press(m, "enter")
	noAction(t, c)
	if _, cmd := press(m, "y"); !isQuit(cmd) {
		t.Fatal("y must quit")
	}
	if v, _, _ := c.GlobalOption(engine.OptAction); v != "goto:"+cur.ID+":"+ls[3].ID {
		t.Fatalf("@ltx_action = %q", v)
	}
}

// Digits in a row make one number while it names a lesson; any other key ends
// it, and so does leaving the list.
func TestListTypedNumbers(t *testing.T) {
	ls := synthetic(21)                                              // lessons 0 to 20
	m, c := newModelWith(t, ls, lessonState(ls[0], 1, false), 62, 8) // 7 rows
	cases := []struct {
		keys string
		want []int // the cursor after each key that is pressed in the list
	}{
		{"1 2 3", []int{1, 12, 3}},
		{"2 0", []int{2, 20}},
		{"9", []int{9}},
		{"2 5", []int{2, 5}},
		{"1 9 1 2", []int{1, 19, 1, 12}},
		{"0 1 1", []int{0, 1, 11}},
		{"1 up 2", []int{1, 0, 2}},
		{"1 down 2", []int{1, 2, 2}},
		{"1 k 2", []int{1, 0, 2}},
		{"1 x 2", []int{1, 1, 2}},
	}
	for _, tc := range cases {
		t.Run(tc.keys, func(t *testing.T) {
			m := openList(t, m)
			for i, k := range strings.Fields(tc.keys) {
				var cmd tea.Cmd
				m, cmd = press(m, k)
				want := tc.want[i]
				if isQuit(cmd) || m.view != viewList || m.listCursor != want {
					t.Fatalf("key %d (%s): view %d, cursor %d, want the list on %d", i, k, m.view, m.listCursor, want)
				}
				mark := "○"
				if want == 0 {
					mark = "▶"
				}
				b, _ := viewParts(m)
				if line := fmt.Sprintf("  > %2d %s Synthetic lesson number %d", want, mark, want); !strings.Contains(b, line) {
					t.Fatalf("key %d (%s): the cursor line is not visible:\n%s", i, k, b)
				}
			}
		})
	}

	for _, away := range []string{"esc enter", "esc 3", "enter n"} {
		t.Run(away, func(t *testing.T) {
			m := openList(t, m)
			m, _ = press(m, "1")
			for _, k := range strings.Fields(away) {
				m, _ = press(m, k)
			}
			if m.view != viewList {
				t.Fatalf("view %d, want the list again", m.view)
			}
			m, _ = press(m, "2")
			if m.listCursor != 2 {
				t.Fatalf("cursor = %d, want 2", m.listCursor)
			}
		})
	}
	noAction(t, c)
}

// The numbers are aligned to the right, and a title loses its "Lesson N: "
// only when N is its row's number.
func TestListNumberColumn(t *testing.T) {
	ls := synthetic(11)
	ls[1].Title = "Lesson 1: Dropped"
	ls[2].Title = "Lesson 7: Kept"
	ls[10].Title = "Lesson 10: " + strings.Repeat("Very long title ", 8)
	m, _ := newModelWith(t, ls, lessonState(ls[0], 0, false), 62, 20)
	for _, style := range []string{"notty", DefaultStyle} {
		t.Run(style, func(t *testing.T) {
			b, _ := viewParts(openList(t, restyle(m, style)))
			lines := strings.Split(trimLines(b), "\n")
			if len(lines) != 2+len(ls) {
				t.Fatalf("list view:\n%s", b)
			}
			for i, want := range []string{
				"  >  0 ▶ Synthetic lesson number 0",
				"     1 ○ Dropped",
				"     2 ○ Lesson 7: Kept",
				"     3 ○ Synthetic lesson number 3",
			} {
				if lines[2+i] != want {
					t.Errorf("row %d = %q, want %q", i, lines[2+i], want)
				}
			}
			last := lines[len(lines)-1]
			if !strings.HasPrefix(last, "    10 ○ Very long title ") || !strings.HasSuffix(last, "…") || lipgloss.Width(last) != 60 {
				t.Errorf("row 10 = %q (%d columns)", last, lipgloss.Width(last))
			}
		})
	}
}

func restyle(m Model, style string) Model {
	m.style = style
	m.layout(m.width, m.height, false)
	return m
}

// looks renders every view of the popup, at the size of an 80-column terminal,
// for lesson 2 at step 3, in the given style.
func looks(t *testing.T, style string) map[string]Model {
	t.Helper()
	ls := firstFiveLessons(t)
	states := map[string]progress.LessonState{
		"tour":              {Step: 4, Completed: true},
		"prefix-and-prompt": {Step: 5, Completed: true},
	}
	m, _ := newModelWith(t, ls, withLessons(ls[2], 2, false, states), 62, 24)
	m = restyle(m, style)
	out := map[string]Model{"lesson": m}
	menuOn := func(id string) Model {
		n, _ := press(m, "m")
		for n.available()[n.cursor].id != id {
			n, _ = press(n, "down")
		}
		return n
	}
	out["menu"] = menuOn("restart-step")
	out["confirm"], _ = press(menuOn("restart"), "enter")
	out["start over"], _ = press(menuOn("start-over"), "enter")
	list := openList(t, m)
	out["list"] = list
	out["list on done"] = listAt(list, 0)
	out["goto"], _ = press(listAt(list, 1), "enter")
	return out
}

// At 62 columns and without color, the views look like the approved mockups.
func TestViewsInPlainMode(t *testing.T) {
	views := looks(t, "notty")
	want := map[string]struct{ body, footer string }{
		"menu": {
			"  ## Actions\n\n" +
				"  > 1 Restart this step\n" +
				"    2 Restart this lesson\n" +
				"    3 Go to a lesson\n" +
				"    4 Start over\n\n" +
				"  Set this step up again from a clean session and do it\n" +
				"  again.",
			footerMenu,
		},
		"list": {listExample, footerList},
		"goto": {
			"  ## Go to this lesson?\n\n" +
				"  Lesson 1: Prefix, help and the command prompt\n\n" +
				"  Everything open in the tutorial session is closed.\n" +
				"  It starts at step 1.\n" +
				"  The lesson you leave keeps its place at step 3.",
			footerConfirm,
		},
	}
	for name, w := range want {
		lines := strings.Split(views[name].View().Content, "\n")
		body := trimLines(strings.Join(lines[:len(lines)-1], "\n"))
		footer := strings.TrimRight(lines[len(lines)-1], " ")
		if body != w.body {
			t.Errorf("%s:\n%q\nwant:\n%q", name, body, w.body)
		}
		if footer != "  "+w.footer {
			t.Errorf("%s: footer line = %q, want %q", name, footer, "  "+w.footer)
		}
	}
	for name, m := range views {
		if out := m.View().Content; strings.Contains(out, "\x1b") {
			t.Errorf("%s has an escape character in plain mode: %q", name, out)
		}
	}
	if out := restyle(views["menu"], "ascii").View().Content; strings.Contains(out, "\x1b") {
		t.Errorf("ascii style has an escape character: %q", out)
	}
}

// Color changes only the look: without the ANSI, each view and footer is the
// same as in plain mode.
func TestViewsStyledTextEqualsPlain(t *testing.T) {
	plainViews := looks(t, "notty")
	for name, m := range looks(t, DefaultStyle) {
		out := m.View().Content
		if !strings.Contains(out, "\x1b[") {
			t.Errorf("%s has no styling", name)
		}
		if name == "lesson" {
			// glamour's notty page differs from its dark one; only the footer
			// is compared.
			_, got := viewParts(m)
			_, want := viewParts(plainViews[name])
			if got != want {
				t.Errorf("lesson footer = %q, want %q", got, want)
			}
			continue
		}
		if got, want := plain(out), plainViews[name].View().Content; got != want {
			t.Errorf("%s: stripped text differs from plain mode:\n%q\nwant:\n%q", name, got, want)
		}
	}
}

// cell is one character of a rendered line and the attributes it has.
type cell struct {
	r      rune
	bold   bool
	fg, bg string // 256-color numbers, or ""
}

// cells parses the SGR sequences of a line, which must set only bold and
// 256-color foreground and background.
func cells(t *testing.T, line string) []cell {
	t.Helper()
	var out []cell
	var cur cell
	add := func(s string) {
		for _, r := range s {
			c := cur
			c.r = r
			out = append(out, c)
		}
	}
	end := 0
	for _, loc := range ansiRE.FindAllStringIndex(line, -1) {
		add(line[end:loc[0]])
		end = loc[1]
		seq := line[loc[0]:loc[1]]
		params := strings.Split(seq[2:len(seq)-1], ";")
		for i := 0; i < len(params); i++ {
			switch p := params[i]; {
			case p == "" || p == "0":
				cur = cell{}
			case p == "1":
				cur.bold = true
			case (p == "38" || p == "48") && i+2 < len(params) && params[i+1] == "5":
				if p == "38" {
					cur.fg = params[i+2]
				} else {
					cur.bg = params[i+2]
				}
				i += 2
			default:
				t.Fatalf("unexpected SGR %q in %q", seq, line)
			}
		}
	}
	add(line[end:])
	return out
}

func check(t *testing.T, what string, line []cell, from, to int, bold bool, fg, bg string) {
	t.Helper()
	if from < 0 || to > len(line) || from >= to {
		t.Fatalf("%s: columns %d..%d of a line of %d", what, from, to, len(line))
	}
	for i := from; i < to; i++ {
		if c := line[i]; c.bold != bold || c.fg != fg || c.bg != bg {
			t.Errorf("%s: column %d (%q): bold=%v fg=%q bg=%q, want bold=%v fg=%q bg=%q",
				what, i, c.r, c.bold, c.fg, c.bg, bold, fg, bg)
			return
		}
	}
}

// find returns the parsed line of the view that contains text, and the column
// where the text starts.
func find(t *testing.T, m Model, text string) ([]cell, int) {
	t.Helper()
	for _, ln := range strings.Split(m.View().Content, "\n") {
		if before, _, ok := strings.Cut(plain(ln), text); ok {
			c := cells(t, ln)
			if len(c) != lipgloss.Width(plain(ln)) {
				t.Fatalf("line %q has a wide character", plain(ln))
			}
			return c, len([]rune(before))
		}
	}
	t.Fatalf("no line with %q:\n%s", text, plain(m.View().Content))
	return nil, 0
}

// No color profile needs forcing: lipgloss renders 256-color sequences whatever
// the terminal is, and only Bubble Tea's output writer downsamples them.
func TestViewsColors(t *testing.T) {
	views := looks(t, DefaultStyle)
	text := func(name, s string, bold bool, fg, bg string) {
		t.Helper()
		line, at := find(t, views[name], s)
		check(t, name+": "+s, line, at, at+len([]rune(s)), bold, fg, bg)
	}
	for name, m := range views {
		if name == "lesson" {
			continue
		}
		for _, ln := range strings.Split(m.View().Content, "\n") {
			if strings.TrimSpace(plain(ln)) != "" {
				check(t, name+": margin of "+plain(ln), cells(t, ln), 0, 2, false, "", "")
			}
		}
	}

	text("menu", "## Actions", true, "39", "")
	text("list", "## Lessons", true, "39", "")
	text("goto", "## Go to this lesson?", true, "39", "")
	text("confirm", "## Restart this lesson?", true, "39", "")
	text("start over", "## Start over?", true, "39", "")

	// The cursor row is a bar from the margin to column 60 (W−4 wide).
	bar := func(name, s string) []cell {
		t.Helper()
		line, _ := find(t, views[name], s)
		for i, c := range line {
			want := ""
			if i >= 2 && i < 60 {
				want = "236"
			}
			if c.bg != want || c.bold != (want != "") {
				t.Errorf("%s: cursor row column %d: bg=%q bold=%v, want bg=%q", name, i, c.bg, c.bold, want)
				break
			}
		}
		if len(line) < 60 {
			t.Errorf("%s: cursor row is %d columns", name, len(line))
		}
		return line
	}
	check(t, "menu marker", bar("menu", "> 1 Restart this step"), 2, 4, true, "39", "236")
	text("menu", "1 ", true, "244", "236")
	text("menu", "2 ", false, "244", "")
	text("menu", "Restart this step", true, "252", "236")
	text("menu", "Restart this lesson", false, "252", "")
	text("menu", "Set this step up again from a clean session", false, "244", "")
	text("menu", "again.", false, "244", "")

	check(t, "list marker", bar("list", "> 2 ▶ Create"), 2, 4, true, "39", "236")
	text("list", "2 ", true, "244", "236")
	text("list", "0 ", false, "244", "")
	text("list", "▶", true, "39", "236")
	text("list", "Create and move between panes", true, "252", "236")
	text("list", " · step 3 of 9", true, "244", "236")
	text("list", "✓", false, "35", "")
	text("list", "○", false, "244", "")
	text("list", "Tour: how this tutorial works", false, "252", "")

	bar("list on done", "> 0 ✓ Tour")
	text("list on done", "0 ", true, "244", "236")
	text("list on done", "✓", true, "35", "236")
	text("list on done", "▶", false, "39", "")
	text("list on done", " · step 3 of 9", false, "244", "")

	text("goto", "Lesson 1: Prefix, help and the command prompt", true, "252", "")
	text("goto", "Everything open in the tutorial session is closed.", false, "252", "")
	text("goto", "It starts at step 1.", false, "252", "")
	text("confirm", "You start again at step 1, and everything open in", false, "252", "")
	text("start over", "the first lesson.", false, "252", "")

	for name, m := range views {
		lines := strings.Split(m.View().Content, "\n")
		footer := cells(t, lines[len(lines)-1])
		check(t, name+" footer margin", footer, 0, 2, false, "", "")
		// The first key; TestFooterColors has the rest of the footer.
		key, _, _ := strings.Cut(m.Footer(), " ")
		fg := "252"
		if key == "y" {
			fg = "39"
		}
		check(t, name+" footer key", footer, 2, 2+len([]rune(key)), true, fg, "")
	}
}

// footerLine is the footer as the view shows it, margin included.
func footerLine(m Model) string {
	lines := strings.Split(m.View().Content, "\n")
	return lines[len(lines)-1]
}

// In the footer the keys are bold, the words and separators dim, and the main
// action blue. Color changes only the look.
func TestFooterColors(t *testing.T) {
	tour, last := allLessons(t)
	lessonView := func(l lesson.Lesson, step int, done bool) Model {
		m, _ := newModelAll(t, lessonState(l, step, done))
		return m
	}
	views := looks(t, DefaultStyle)
	cases := []struct {
		name string
		m    Model
		main string // the main action's item, if the view has one
	}{
		{"step not done", lessonView(last, 0, false), ""},
		{"step done", lessonView(last, 1, true), "Enter next step"},
		{"lesson complete with next", lessonView(tour, len(tour.Steps), false), "Enter next lesson"},
		{"skip offered", lessonView(tour, 0, false), ""},
		{"menu", views["menu"], ""},
		{"list", views["list"], ""},
		{"confirm", views["confirm"], "y yes"},
		{"goto", views["goto"], "y yes"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			line := cells(t, footerLine(tc.m))
			check(t, "margin", line, 0, 2, false, "", "")
			at := 2
			for i, item := range strings.Split(tc.m.Footer(), " · ") {
				if i > 0 {
					check(t, "separator before "+item, line, at, at+3, false, "244", "")
					at += 3
				}
				keyFg, wordsFg := "252", "244"
				if item == tc.main {
					keyFg, wordsFg = "39", "39"
				}
				key, _, _ := strings.Cut(item, " ")
				k, n := len([]rune(key)), len([]rune(item))
				check(t, "key of "+item, line, at, at+k, true, keyFg, "")
				check(t, "words of "+item, line, at+k, at+n, false, wordsFg, "")
				at += n
			}
			if at != len(line) {
				t.Errorf("footer is %d columns, checked %d", len(line), at)
			}

			got := footerLine(restyle(tc.m, "notty"))
			if want := "  " + tc.m.Footer(); got != want {
				t.Errorf("plain mode footer = %q, want %q", got, want)
			}
			if stripped := plain(footerLine(tc.m)); stripped != got {
				t.Errorf("stripped footer = %q, want %q", stripped, got)
			}
		})
	}
}

// Every line of every view fits its width, the margins included, for the real
// lessons in every state; wrapped lines keep the margin.
func TestViewsFitTheWidth(t *testing.T) {
	ls := realLessons(t)
	states := map[string]progress.LessonState{}
	for _, l := range ls {
		states[l.ID] = progress.LessonState{Step: len(l.Steps) - 1, Completed: true}
	}
	for _, width := range []int{62, 30} {
		fits := func(what, s string) {
			t.Helper()
			for _, ln := range strings.Split(plain(s), "\n") {
				if n := lipgloss.Width(ln); n > width-2 {
					t.Errorf("width %d, %s: line %q is %d columns", width, what, ln, n)
				}
				if ln != "" && !strings.HasPrefix(ln, "  ") {
					t.Errorf("width %d, %s: line %q has no margin", width, what, ln)
				}
			}
		}
		footer := func(m Model) {
			t.Helper()
			if n := lipgloss.Width("  " + m.Footer()); width == 62 && n > 62 {
				t.Errorf("footer %q is %d columns with its margin", m.Footer(), n)
			}
		}
		for _, cur := range ls {
			for step := 0; step <= len(cur.Steps); step++ {
				for _, done := range []bool{false, true} {
					if done && step == len(cur.Steps) {
						continue // the engine never marks a complete lesson done
					}
					m := Model{lessons: ls, style: DefaultStyle, width: width, current: cur,
						state: State{LessonID: cur.ID, Step: step, Done: done, Known: true, Lessons: states}}
					at := fmt.Sprintf("%s step %d done %v", cur.ID, step, done)
					footer(m)
					m.view = viewMenu
					footer(m)
					for i, it := range m.available() {
						m.cursor = i
						fits(at+" menu", m.menuText())
						if it.confirm != nil {
							m.view = viewConfirm
							footer(m)
							fits(at+" confirm "+it.id, m.confirmPage())
							m.view = viewMenu
						}
					}
					m.view = viewList
					footer(m)
					for i := range ls {
						m.listCursor = i
						fits(at+" list", m.listText())
						fits(at+" goto "+ls[i].ID, m.gotoText())
					}
				}
			}
		}
		fits("no actions", Model{style: DefaultStyle, width: width}.menuText())
	}
}

// Titles are cut by the columns they take, not by their number of characters:
// a CJK character takes two.
func TestViewsFitWideTitles(t *testing.T) {
	wide := strings.Repeat("漢字の課題", 10)
	ls := []lesson.Lesson{
		{ID: "a", Title: wide, Steps: make([]lesson.Step, 9)},
		{ID: "b", Title: "A" + wide, Steps: make([]lesson.Step, 9)},
		{ID: "c", Title: wide, Steps: make([]lesson.Step, 9)},
	}
	states := map[string]progress.LessonState{"b": {Step: 4}, "c": {Step: 9, Completed: true}}
	suffixes := []string{" · step 3 of 9", " · step 5 of 9", ""}

	for _, width := range []int{62, 30} {
		m := Model{lessons: ls, style: DefaultStyle, width: width, current: ls[0],
			state: State{LessonID: "a", Step: 2, Known: true, Lessons: states}}
		lines := func(what, s string) []string {
			t.Helper()
			out := strings.Split(plain(s), "\n")
			for _, ln := range out {
				if n := lipgloss.Width(ln); n > width-2 {
					t.Errorf("width %d, %s: line %q is %d columns, want at most %d", width, what, ln, n, width-2)
				}
				if ln != "" && !strings.HasPrefix(ln, "  ") {
					t.Errorf("width %d, %s: line %q has no margin", width, what, ln)
				}
			}
			return out
		}

		for cursor := range ls {
			m.listCursor = cursor
			list := lines("list", m.listText())
			if len(list) != 2+len(ls) {
				t.Fatalf("width %d: list view:\n%s", width, strings.Join(list, "\n"))
			}
			for i, ln := range list[2:] {
				if want := "…" + suffixes[i]; !strings.HasSuffix(strings.TrimRight(ln, " "), want) {
					t.Errorf("width %d: row %d = %q, want it to end with %q", width, i, ln, want)
				}
			}

			title := lines("goto", m.gotoText())[2]
			if !strings.HasPrefix(title, "  ") || strings.HasPrefix(title, "   ") || !strings.HasSuffix(title, "…") {
				t.Errorf("width %d: goto title line = %q, want it at the margin and cut", width, title)
			}
		}
	}
}
