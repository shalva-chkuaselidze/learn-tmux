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
	if _, set, _ := c.GlobalOption(engine.OptAction); set {
		t.Fatal("s set @ltx_action on a non-skippable lesson")
	}
}

const (
	footerBase    = "↑/↓ scroll · q close · m menu"
	footerMenu    = "↑/↓ choose · Enter run · Esc back · q close"
	footerConfirm = "y yes · n/Esc back · q close"

	helpStep   = "Set this step up again from a clean session and do it again."
	helpLesson = "Start this lesson again from step 1, in a fresh window."
	helpSkip   = "Go to the next lesson without doing this one."

	menuTourStep = "Actions\n\n> Restart this step\n  Restart this lesson\n  Skip this lesson\n\n" + helpStep
	menuTour     = "Actions\n\n  Restart this step\n> Restart this lesson\n  Skip this lesson\n\n" + helpLesson
	menuTourSkp  = "Actions\n\n  Restart this step\n  Restart this lesson\n> Skip this lesson\n\n" + helpSkip
	menuLastStep = "Actions\n\n> Restart this step\n  Restart this lesson\n\n" + helpStep
	menuLast     = "Actions\n\n  Restart this step\n> Restart this lesson\n\n" + helpLesson
	confirmText  = "Restart this lesson?\n\nYou start again at step 1, and everything open in\nthe tutorial session is closed."

	confirmStep1 = "Restart step 1?\n\nThe session is reset to one window and one pane, and\neverything open in it is closed."
	confirmStep2 = "Restart step 2?\n\nThe session is reset, everything open in it is closed,\nand step 1 is set up again for you."
	confirmStep4 = "Restart step 4?\n\nThe session is reset, everything open in it is closed,\nand steps 1 to 3 are set up again for you."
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

// viewParts returns the viewport text and the footer of the model's view.
func viewParts(m Model) (body, footer string) {
	lines := strings.Split(plain(m.View().Content), "\n")
	footer = strings.TrimRight(lines[len(lines)-1], " ")
	body = strings.TrimRight(strings.Join(lines[:len(lines)-1], "\n"), " \n")
	return body, footer
}

// trimLines removes trailing spaces from every line.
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
	// The cursor stops at the ends.
	m, _ = press(m, "up")
	if b, _ := viewParts(m); trimLines(b) != menuTourStep {
		t.Fatalf("up at the top moved the cursor:\n%s", b)
	}
	m, _ = press(m, "down")
	if b, _ := viewParts(m); trimLines(b) != menuTour {
		t.Fatalf("down did not select Restart this lesson:\n%s", b)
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
	if b, _ := viewParts(m); trimLines(b) != menuTour {
		t.Fatalf("k did not select Restart this lesson:\n%s", b)
	}
	noAction(t, c)

	// Lesson 1 cannot be skipped: only the two restarts are listed.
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
	if b, _ := viewParts(m2); trimLines(b) != menuLast {
		t.Fatalf("down moved the cursor past the last item:\n%s", b)
	}
}

// menuLabels returns the item labels of the menu, in order.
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
		{"step not done", tour, 1, false, []string{"Restart this step", "Restart this lesson", "Skip this lesson"}},
		{"step done", tour, 1, true, []string{"Restart this step", "Restart this lesson", "Skip this lesson"}},
		{"not skippable", last, 2, false, []string{"Restart this step", "Restart this lesson"}},
		{"complete with next", tour, len(tour.Steps), false, []string{"Restart the last step", "Restart this lesson"}},
		{"complete last lesson", last, len(last.Steps), false, []string{"Restart the last step", "Restart this lesson"}},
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

// The lesson view returns at the scroll position it was left at.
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

	// y confirms.
	m, c := open()
	if _, cmd := press(m, "y"); !isQuit(cmd) {
		t.Fatal("y must quit")
	}
	if v, _, _ := c.GlobalOption(engine.OptAction); v != "restart:"+tour.ID {
		t.Fatalf("@ltx_action = %q, want restart:%s", v, tour.ID)
	}

	// n and esc go back to the menu with Restart selected.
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

	// Enter and other keys do nothing, even a double Enter.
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

	// q and ctrl+c close the popup without a request.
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
	if _, cmd := press(m, "enter"); !isQuit(cmd) {
		t.Fatal("Enter on Skip must quit")
	}
	if v, _, _ := c.GlobalOption(engine.OptAction); v != "skip:tour" {
		t.Fatalf("@ltx_action = %q, want skip:tour", v)
	}
}

func TestMenuUnknownState(t *testing.T) {
	c := testutil.StartServer(t, engine.Session) // no @ltx_ options set
	var tm tea.Model = New(c, []lesson.Lesson{demo(t)})
	tm, _ = tm.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	m, _ := press(tm.(Model), "m")
	if b, f := viewParts(m); trimLines(b) != "No actions available." || f != footerMenu {
		t.Fatalf("menu:\n%s\nfooter %q", b, f)
	}
	if _, cmd := press(m, "enter"); cmd != nil && isQuit(cmd) {
		t.Fatal("Enter with no action must do nothing")
	}
	noAction(t, c)
}
