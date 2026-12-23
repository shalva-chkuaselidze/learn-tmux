// Package reader is the popup that shows the full lesson text. It only reads
// progress from tmux options; the only things it writes are the requests to
// advance and to run an action (skip, restart or start over, go to another
// lesson, or restart a step), which the engine acts on.
package reader

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"

	"github.com/Cptnprice/learn-tmux/internal/engine"
	"github.com/Cptnprice/learn-tmux/internal/lesson"
	"github.com/Cptnprice/learn-tmux/internal/progress"
	"github.com/Cptnprice/learn-tmux/internal/tmux"
)

// DefaultStyle is the glamour style used for lesson text.
const DefaultStyle = "dark"

// State is the tutorial progress as published by the engine.
type State struct {
	LessonID string
	Step     int
	Done     bool
	// Known is false when the engine has not published any state yet.
	Known bool
	// Lessons is the place and completed mark of every lesson that has one, by
	// lesson ID. It is nil when the engine published none or invalid ones.
	Lessons map[string]progress.LessonState
}

// ReadState reads the progress options from tmux.
func ReadState(c tmux.Client) (State, error) {
	id, ok, err := c.GlobalOption(engine.OptLesson)
	if err != nil {
		return State{}, err
	}
	stepStr, stepOK, err := c.GlobalOption(engine.OptStep)
	if err != nil {
		return State{}, err
	}
	done, _, err := c.GlobalOption(engine.OptDone)
	if err != nil {
		return State{}, err
	}
	step, convErr := strconv.Atoi(stepStr)
	if !ok || !stepOK || convErr != nil {
		return State{}, nil
	}
	lessonsJSON, _, err := c.GlobalOption(engine.OptLessons)
	if err != nil {
		return State{}, err
	}
	var lessons map[string]progress.LessonState
	if json.Unmarshal([]byte(lessonsJSON), &lessons) != nil {
		lessons = nil
	}
	return State{LessonID: id, Step: step, Done: done == "1", Known: true, Lessons: lessons}, nil
}

// mdEscape escapes characters that Markdown would treat as formatting.
func mdEscape(s string) string {
	return strings.NewReplacer(
		`\`, `\\`, "`", "\\`", "*", `\*`, "_", `\_`, "[", `\[`, "]", `\]`,
		"<", `\<`, ">", `\>`, "#", `\#`, "|", `\|`,
	).Replace(s)
}

// section is one rendered part of the lesson page: the header or one step.
type section struct {
	markdown string
	step     int // step index, or -1 for the header
}

func sections(l lesson.Lesson, st State) []section {
	var out []section
	out = append(out, section{
		markdown: "# " + mdEscape(l.Title) + "\n\n" + l.Intro,
		step:     -1,
	})
	for i, s := range l.Steps {
		var b strings.Builder
		switch {
		case i < st.Step || (i == st.Step && st.Done):
			fmt.Fprintf(&b, "## ✓ %s\n\n%s", mdEscape(s.Task), s.Explain)
		case i == st.Step:
			fmt.Fprintf(&b, "## ▶ %s\n\n%s", mdEscape(s.Task), s.Explain)
		default:
			fmt.Fprintf(&b, "## ○ %s", mdEscape(s.Task))
		}
		out = append(out, section{markdown: b.String(), step: i})
	}
	if st.Step >= len(l.Steps) {
		out = append(out, section{markdown: "## ✓ Lesson complete", step: len(l.Steps)})
	}
	return out
}

// Content renders the lesson page for the given state at the given width. It
// returns the text (with ANSI styling, unless style is "notty" or "ascii") and
// the line where the current step starts.
func Content(l lesson.Lesson, st State, width int, style string) (string, int, error) {
	if width < 20 {
		width = 20
	}
	r, err := glamour.NewTermRenderer(glamour.WithStandardStyle(style), glamour.WithWordWrap(width))
	if err != nil {
		return "", 0, err
	}
	var b strings.Builder
	line, currentLine := 0, 0
	for _, s := range sections(l, st) {
		if s.step == st.Step {
			currentLine = line
		}
		out, err := r.Render(s.markdown)
		if err != nil {
			return "", 0, err
		}
		b.WriteString(out)
		line += strings.Count(out, "\n")
	}
	return strings.TrimRight(b.String(), "\n") + "\n", currentLine, nil
}

const missingText = "The lesson state is not available yet. Is the engine running?\n\nPress q to close."

// view is what the popup shows.
type view int

const (
	viewLesson  view = iota // the lesson text
	viewMenu                // the list of actions
	viewConfirm             // the question for the selected action
	viewList                // the list of lessons
	viewGoto                // the question for going to the lesson chosen in the list
)

// menuItem is one action in the menu. The engine needs a handler of the same
// ID.
type menuItem struct {
	id string
	// label is the text of the item in the menu.
	label func(Model) string
	help  string
	// confirm is the question shown before the action runs; nil runs the
	// action at once.
	confirm func(Model) string
	// step, if set, is the 0-based step that the request carries after the
	// lesson ID.
	step func(Model) int
	// available reports whether the action is offered in the shown state.
	available func(Model) bool
	// toList opens the lesson list instead of running an action.
	toList bool
}

// text returns a fixed string as a label or confirmation function.
func text(s string) func(Model) string { return func(Model) string { return s } }

// skipItem is also run by the s key, without opening the menu.
var skipItem = menuItem{
	id:        "skip",
	label:     text("Skip this lesson"),
	help:      "Go to the next lesson without doing this one.",
	available: Model.canSkip,
}

// menuItems is the list of actions, in the order they are shown.
var menuItems = []menuItem{
	{
		id: "restart-step",
		label: func(m Model) string {
			if m.complete() {
				return "Restart the last step"
			}
			return "Restart this step"
		},
		help:      "Set this step up again from a clean session and do it again.",
		confirm:   Model.restartStepConfirm,
		step:      Model.restartStepIndex,
		available: func(m Model) bool { return m.state.Known },
	},
	{
		id:      "restart",
		label:   text("Restart this lesson"),
		help:    "Start this lesson again from step 1, in a fresh window.",
		confirm: text("Restart this lesson?\n\nYou start again at step 1, and everything open in\nthe tutorial session is closed."),
		available: func(m Model) bool {
			return m.state.Known
		},
	},
	{
		id:        "goto",
		label:     text("Go to a lesson"),
		help:      "Open any lesson. The one you leave keeps its place.",
		toList:    true,
		available: func(m Model) bool { return m.state.Known },
	},
	skipItem,
	{
		id:        "start-over",
		label:     text("Start over"),
		help:      "Clear all ✓ marks and places, and begin at the first lesson.",
		confirm:   text(startOverText),
		available: func(m Model) bool { return m.state.Known },
	},
}

const startOverText = "Start over?\n\nAll ✓ marks and places are cleared, everything open in\nthe tutorial session is closed, and you begin again at\nthe first lesson."

// restartStepIndex is the 0-based step that Restart this step restarts: the
// shown step, or the last one when the lesson is complete.
func (m Model) restartStepIndex() int {
	if m.complete() {
		return len(m.current.Steps) - 1
	}
	return m.state.Step
}

// restartStepConfirm is the question for Restart this step.
func (m Model) restartStepConfirm() string {
	n := m.restartStepIndex() + 1
	switch n {
	case 1:
		return "Restart step 1?\n\nThe session is reset to one window and one pane, and\neverything open in it is closed."
	case 2:
		return "Restart step 2?\n\nThe session is reset, everything open in it is closed,\nand step 1 is set up again for you."
	}
	return fmt.Sprintf("Restart step %d?\n\nThe session is reset, everything open in it is closed,\nand steps 1 to %d are set up again for you.", n, n-1)
}

const noActionsText = "No actions available."

// Model is the Bubble Tea model of the popup.
type Model struct {
	client  tmux.Client
	lessons []lesson.Lesson
	style   string

	view       view
	cursor     int // index into the available menu items
	listCursor int // index into the lessons, in the list and goto views
	savedY     int // the lesson view's scroll position while another view shows

	state   State
	current lesson.Lesson
	vp      viewport.Model
	width   int
	height  int
	sized   bool
	err     error
}

// New creates the popup model and reads the current state from tmux.
func New(c tmux.Client, lessons []lesson.Lesson) Model {
	m := Model{client: c, lessons: lessons, style: DefaultStyle, vp: viewport.New()}
	st, err := ReadState(c)
	if err != nil {
		m.err = err
		return m
	}
	m.state = st
	if st.Known {
		for _, l := range lessons {
			if l.ID == st.LessonID {
				m.current = l
			}
		}
		if m.current.ID == "" {
			m.state.Known = false
		}
	}
	return m
}

// Init implements tea.Model.
func (m Model) Init() tea.Cmd { return nil }

func (m *Model) layout(width, height int, scrollToCurrent bool) {
	m.width, m.height = width, height
	footerRows := 1
	m.vp.SetWidth(width)
	if h := height - footerRows; h > 0 {
		m.vp.SetHeight(h)
	}
	text := missingText
	cur := 0
	switch {
	case m.err != nil:
		text = "Cannot read the lesson state: " + m.err.Error() + "\n\nPress q to close."
	case m.view == viewMenu:
		text = m.menuText()
	case m.view == viewConfirm:
		text = m.available()[m.cursor].confirm(*m)
	case m.view == viewList:
		text = m.listText()
	case m.view == viewGoto:
		text = m.gotoText()
	case m.state.Known:
		out, line, err := Content(m.current, m.state, width-2, m.style)
		if err != nil {
			text = "Cannot render the lesson: " + err.Error() + "\n\nPress q to close."
		} else {
			text, cur = out, line
			if m.state.Step == 0 && !m.state.Done {
				// The first step is not done yet: open at the top, so the
				// lesson title and intro are what the learner sees.
				cur = 0
			}
		}
	}
	m.vp.SetContent(text)
	switch {
	case m.view == viewList:
		m.vp.SetYOffset(m.listOffset())
	case m.view != viewLesson:
		m.vp.SetYOffset(0)
	case scrollToCurrent:
		m.vp.SetYOffset(cur)
	}
	m.sized = true
}

// show switches to another view. The lesson view keeps its scroll position
// while the menu or the confirmation is open.
func (m *Model) show(v view) {
	if m.view == viewLesson {
		m.savedY = m.vp.YOffset()
	}
	m.view = v
	m.layout(m.width, m.height, false)
	if v == viewLesson {
		m.vp.SetYOffset(m.savedY)
	}
}

// available lists the menu items offered in the shown state.
func (m Model) available() []menuItem {
	var out []menuItem
	for _, it := range menuItems {
		if it.available(m) {
			out = append(out, it)
		}
	}
	return out
}

// menuText is the content of the menu view.
func (m Model) menuText() string {
	items := m.available()
	if len(items) == 0 {
		return noActionsText
	}
	var b strings.Builder
	b.WriteString("Actions\n\n")
	for i, it := range items {
		if i == m.cursor {
			b.WriteString("> ")
		} else {
			b.WriteString("  ")
		}
		b.WriteString(it.label(m) + "\n")
	}
	b.WriteString("\n" + items[m.cursor].help)
	return b.String()
}

// runAction asks the engine to run the item on the shown lesson, and closes
// the popup.
func (m Model) runAction(it menuItem) (tea.Model, tea.Cmd) {
	req := it.id + ":" + m.current.ID
	if it.step != nil {
		req += ":" + strconv.Itoa(it.step(m))
	}
	return m.request(req)
}

// request writes an action request for the engine, and closes the popup.
func (m Model) request(req string) (tea.Model, tea.Cmd) {
	if err := m.client.SetGlobalOption(engine.OptAction, req); err != nil {
		m.err = err
		m.layout(m.width, m.height, false)
		return m, nil
	}
	return m, tea.Quit
}

// updateMenu handles a key in the menu view.
func (m Model) updateMenu(key string) (tea.Model, tea.Cmd) {
	items := m.available()
	switch key {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "esc", "m":
		m.show(viewLesson)
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
			m.show(viewMenu)
		}
	case "down", "j":
		if m.cursor < len(items)-1 {
			m.cursor++
			m.show(viewMenu)
		}
	case "enter":
		if len(items) == 0 {
			return m, nil
		}
		it := items[m.cursor]
		if it.toList {
			m.listCursor = m.currentIndex()
			m.show(viewList)
			return m, nil
		}
		if it.confirm == nil {
			return m.runAction(it)
		}
		m.show(viewConfirm)
	}
	return m, nil
}

// currentIndex is the index of the shown lesson in the lesson list.
func (m Model) currentIndex() int {
	for i, l := range m.lessons {
		if l.ID == m.current.ID {
			return i
		}
	}
	return 0
}

// place is the step that lesson l would be opened at: the number of steps done
// in it, as the engine saved it. For the shown lesson it comes from the engine
// state, which is newer than the saved places.
func (m Model) place(l lesson.Lesson) int {
	n := m.state.Lessons[l.ID].Step
	if l.ID == m.current.ID {
		n = m.state.Step
		if m.state.Done {
			n++
		}
	}
	return min(max(n, 0), len(l.Steps))
}

// partway reports whether a lesson with place n is left partway: past its
// first step and before its end.
func partway(l lesson.Lesson, n int) bool { return n > 0 && n < len(l.Steps) }

// fit shortens s with … to at most width columns.
func fit(s string, width int) string {
	if utf8.RuneCountInString(s) <= width {
		return s
	}
	r := []rune(s)
	return string(r[:max(width, 1)-1]) + "…"
}

// listText is the content of the lesson list view.
func (m Model) listText() string {
	var b strings.Builder
	b.WriteString("Lessons\n")
	for i, l := range m.lessons {
		b.WriteString("\n")
		head := "  "
		if i == m.listCursor {
			head = "> "
		}
		switch {
		case l.ID == m.current.ID:
			head += "▶ "
		case m.state.Lessons[l.ID].Completed:
			head += "✓ "
		default:
			head += "○ "
		}
		suffix := ""
		if n := m.place(l); partway(l, n) {
			suffix = fmt.Sprintf(" · step %d of %d", n+1, len(l.Steps))
		}
		room := m.width - utf8.RuneCountInString(head) - utf8.RuneCountInString(suffix)
		b.WriteString(head + fit(l.Title, room) + suffix)
	}
	return b.String()
}

// listOffset is the scroll position of the lesson list that shows the cursor
// line, moving as little as possible from the current one.
func (m Model) listOffset() int {
	line := 2 + m.listCursor // after the header and the blank line
	h := m.vp.Height()
	off := m.vp.YOffset()
	if line < h {
		return 0
	}
	if line < off {
		off = line
	}
	if line >= off+h {
		off = line - h + 1
	}
	return off
}

// gotoText is the question for going to the lesson under the list cursor.
func (m Model) gotoText() string {
	target := m.lessons[m.listCursor]
	var start string
	switch n := m.place(target); {
	case !partway(target, n):
		start = "It starts at step 1."
	case n == 1:
		start = fmt.Sprintf("It continues at step 2 of %d; step 1 is set up again.", len(target.Steps))
	default:
		start = fmt.Sprintf("It continues at step %d of %d; steps 1 to %d are set up again.", n+1, len(target.Steps), n)
	}
	lines := []string{
		"Go to this lesson?",
		"",
		"  " + fit(target.Title, m.width-2),
		"",
		"Everything open in the tutorial session is closed.",
		start,
	}
	if n := m.place(m.current); partway(m.current, n) {
		lines = append(lines, fmt.Sprintf("The lesson you leave keeps its place at step %d.", n+1))
	}
	return strings.Join(lines, "\n")
}

// updateList handles a key in the lesson list view.
func (m Model) updateList(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "esc":
		m.show(viewMenu)
	case "up", "k":
		if m.listCursor > 0 {
			m.listCursor--
			m.show(viewList)
		}
	case "down", "j":
		if m.listCursor < len(m.lessons)-1 {
			m.listCursor++
			m.show(viewList)
		}
	case "enter":
		if m.lessons[m.listCursor].ID == m.current.ID {
			m.show(viewLesson)
			return m, nil
		}
		m.show(viewGoto)
	}
	return m, nil
}

// updateGoto handles a key in the goto confirmation. Only y confirms.
func (m Model) updateGoto(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "y":
		return m.request("goto:" + m.current.ID + ":" + m.lessons[m.listCursor].ID)
	case "n", "esc":
		m.show(viewList)
	}
	return m, nil
}

// updateConfirm handles a key in the confirm view. Only y confirms, so a
// double Enter cannot.
func (m Model) updateConfirm(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "y":
		return m.runAction(m.available()[m.cursor])
	case "n", "esc":
		m.show(viewMenu)
	}
	return m, nil
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.layout(msg.Width, msg.Height, !m.sized)
		return m, nil
	case tea.KeyPressMsg:
		switch m.view {
		case viewMenu:
			return m.updateMenu(msg.String())
		case viewConfirm:
			return m.updateConfirm(msg.String())
		case viewList:
			return m.updateList(msg.String())
		case viewGoto:
			return m.updateGoto(msg.String())
		}
		switch msg.String() {
		case "q", "esc", "ctrl+c":
			return m, tea.Quit
		case "m":
			m.cursor = 0
			m.show(viewMenu)
			return m, nil
		case "enter":
			if m.canAdvance() {
				if err := m.client.SetGlobalOption(engine.OptAdvance, "1"); err != nil {
					m.err = err
					m.layout(m.width, m.height, false)
					return m, nil
				}
				return m, tea.Quit
			}
			return m, nil
		case "s":
			if m.canSkip() {
				return m.runAction(skipItem)
			}
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.vp, cmd = m.vp.Update(msg)
	return m, cmd
}

// complete reports whether the shown lesson is complete.
func (m Model) complete() bool {
	return m.state.Known && m.state.Step >= len(m.current.Steps)
}

// hasNext reports whether a lesson follows the shown one.
func (m Model) hasNext() bool {
	if !m.state.Known {
		return false
	}
	for i, l := range m.lessons {
		if l.ID == m.current.ID {
			return i+1 < len(m.lessons)
		}
	}
	return false
}

// canAdvance reports whether Enter does something: the step is done, or the
// lesson is complete and a next lesson exists.
func (m Model) canAdvance() bool {
	if !m.state.Known {
		return false
	}
	return m.state.Done || (m.complete() && m.hasNext())
}

// canSkip reports whether s does something: the lesson is skippable, not
// complete, and a next lesson exists.
func (m Model) canSkip() bool {
	return m.state.Known && m.current.Skippable && !m.complete() && m.hasNext()
}

// Footer is the key help line of the shown view. The longest is 56 columns,
// well inside the 62 of a popup in an 80-column terminal.
func (m Model) Footer() string {
	switch m.view {
	case viewMenu:
		return "↑/↓ choose · Enter run · Esc back · q close"
	case viewConfirm, viewGoto:
		return "y yes · n/Esc back · q close"
	case viewList:
		return "↑/↓ choose · Enter open · Esc back · q close"
	}
	f := "↑/↓ scroll · q close · m menu"
	if m.state.Known && m.state.Done {
		f += " · Enter next step"
	}
	if m.complete() && m.hasNext() {
		f += " · Enter next lesson"
	}
	if m.canSkip() {
		f += " · s skip"
	}
	return f
}

// View implements tea.Model.
func (m Model) View() tea.View {
	v := tea.NewView(m.vp.View() + "\n" + m.Footer())
	v.AltScreen = true
	return v
}

// Run shows the popup until the learner closes it.
func Run(c tmux.Client, lessons []lesson.Lesson) error {
	_, err := tea.NewProgram(New(c, lessons)).Run()
	return err
}
