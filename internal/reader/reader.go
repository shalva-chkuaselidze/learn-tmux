// Package reader is the popup that shows the full lesson text. It only reads
// progress from tmux options; the only things it writes are the requests to
// advance and to run an action (skip, restart or start over, go to another
// lesson, or restart a step), which the engine acts on.
package reader

import (
	"encoding/json"
	"fmt"
	"image/color"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"
	"charm.land/lipgloss/v2"

	"github.com/shalva-chkuaselidze/learn-tmux/internal/engine"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/lesson"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/progress"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/tmux"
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
			fmt.Fprintf(&b, "## ○ %s\n\n%s", mdEscape(s.Task), s.Explain)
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

// The colors of the other views and the footer: the 256-color palette of the
// lesson page's glamour style.
var (
	colorHeading = lipgloss.Color("39")
	colorText    = lipgloss.Color("252")
	colorDim     = lipgloss.Color("244")
	colorDone    = lipgloss.Color("35")
	colorBar     = lipgloss.Color("236")
)

// margin is the left margin of those views and the footer, as wide as the
// lesson page's.
const margin = "  "

// styles is how those views look. The zero value adds no ANSI: it is the plain
// look.
type styles struct {
	heading, text, title, dim, done, current lipgloss.Style
	// key and main are a key and the main action in the footer.
	key, main lipgloss.Style
	colored   bool
}

// newStyles is the styles that go with a glamour style.
func newStyles(glamourStyle string) styles {
	if glamourStyle == "notty" || glamourStyle == "ascii" {
		return styles{}
	}
	fg := func(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }
	return styles{
		heading: fg(colorHeading).Bold(true),
		text:    fg(colorText),
		title:   fg(colorText).Bold(true),
		dim:     fg(colorDim),
		done:    fg(colorDone),
		current: fg(colorHeading),
		key:     fg(colorText).Bold(true),
		main:    fg(colorHeading),
		colored: true,
	}
}

// onBar is st as it looks on the cursor row.
func (s styles) onBar(st lipgloss.Style) lipgloss.Style {
	if !s.colored {
		return st
	}
	return st.Background(colorBar).Bold(true)
}

// span is a piece of a row in one style.
type span struct {
	style lipgloss.Style
	text  string
}

// contentWidth is the width inside the margins: like the lesson page's text,
// it ends 2 columns short of the right edge.
func (m Model) contentWidth() int { return max(m.width-2*len(margin), 1) }

// block is text in one style, wrapped to the content width, behind the margin.
func (m Model) block(st lipgloss.Style, text string) string {
	lines := strings.Split(lipgloss.Wrap(text, m.contentWidth(), ""), "\n")
	for i, ln := range lines {
		if ln != "" {
			lines[i] = margin + st.Render(ln)
		}
	}
	return strings.Join(lines, "\n")
}

// page is a view under a heading. The body is already laid out.
func (m Model) page(heading, body string) string {
	out := m.block(newStyles(m.style).heading, "## "+heading)
	if body != "" {
		out += "\n\n" + body
	}
	return out
}

// row is one item of the menu or the lesson list. The cursor row starts with >
// and has a background across the content width.
func (m Model) row(cursor bool, spans ...span) string {
	st := newStyles(m.style)
	marker := span{st.text, "  "}
	if cursor {
		marker = span{st.current, "> "}
	}
	var b strings.Builder
	b.WriteString(margin)
	width := 0
	for _, s := range append([]span{marker}, spans...) {
		if s.text == "" {
			continue
		}
		if cursor {
			s.style = st.onBar(s.style)
		}
		b.WriteString(s.style.Render(s.text))
		width += lipgloss.Width(s.text)
	}
	if pad := m.contentWidth() - width; cursor && pad > 0 {
		b.WriteString(st.onBar(st.text).Render(strings.Repeat(" ", pad)))
	}
	return b.String()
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

// menuItems is the list of actions, in the order they are shown. An item's
// number key is its place among the offered ones, from 1: Skip is last, so the
// others keep their numbers whether it is offered or not.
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
	{
		id:        "start-over",
		label:     text("Start over"),
		help:      "Clear all ✓ marks and places, and begin at the first lesson.",
		confirm:   text(startOverText),
		available: func(m Model) bool { return m.state.Known },
	},
	skipItem,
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
	typed      int // the lesson number typed so far in the list, 0 if none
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
		text = m.confirmPage()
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
		return m.page(noActionsText, "")
	}
	st := newStyles(m.style)
	rows := make([]string, len(items))
	for i, it := range items {
		rows[i] = m.row(i == m.cursor, span{st.dim, strconv.Itoa(i+1) + " "}, span{st.text, it.label(m)})
	}
	return m.page("Actions", strings.Join(rows, "\n")+"\n\n"+m.block(st.dim, items[m.cursor].help))
}

// confirmPage is the content of the confirm view. The first line of the
// question is its heading.
func (m Model) confirmPage() string {
	heading, body, _ := strings.Cut(m.available()[m.cursor].confirm(m), "\n\n")
	return m.page(heading, m.block(newStyles(m.style).text, body))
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

// digit returns the value of a digit key.
func digit(key string) (int, bool) {
	if len(key) != 1 || key[0] < '0' || key[0] > '9' {
		return 0, false
	}
	return int(key[0] - '0'), true
}

// updateMenu handles a key in the menu view.
func (m Model) updateMenu(key string) (tea.Model, tea.Cmd) {
	items := m.available()
	// An item's number does what Enter on that item does.
	if n, ok := digit(key); ok && n >= 1 && n <= len(items) {
		m.cursor, key = n-1, "enter"
	}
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
	if lipgloss.Width(s) <= width {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && lipgloss.Width(string(r)+"…") > width {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}

// listText is the content of the lesson list view.
func (m Model) listText() string {
	st := newStyles(m.style)
	rows := make([]string, len(m.lessons))
	// Lesson numbers count from 0 and are aligned to the right.
	digits := len(strconv.Itoa(len(m.lessons) - 1))
	for i, l := range m.lessons {
		number := span{st.dim, fmt.Sprintf("%*d ", digits, i)}
		mark := span{st.dim, "○ "}
		switch {
		case l.ID == m.current.ID:
			mark = span{st.current, "▶ "}
		case m.state.Lessons[l.ID].Completed:
			mark = span{st.done, "✓ "}
		}
		suffix := ""
		if n := m.place(l); partway(l, n) {
			suffix = fmt.Sprintf(" · step %d of %d", n+1, len(l.Steps))
		}
		// The number column already says what a "Lesson N: " prefix says.
		title := strings.TrimPrefix(l.Title, fmt.Sprintf("Lesson %d: ", i))
		// The row starts with the 2 columns of the cursor marker.
		room := m.contentWidth() - 2 - lipgloss.Width(number.text) - lipgloss.Width(mark.text) - lipgloss.Width(suffix)
		rows[i] = m.row(i == m.listCursor, number, mark, span{st.text, fit(title, room)}, span{st.dim, suffix})
	}
	return m.page("Lessons", strings.Join(rows, "\n"))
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
		"Everything open in the tutorial session is closed.",
		start,
	}
	if n := m.place(m.current); partway(m.current, n) {
		lines = append(lines, fmt.Sprintf("The lesson you leave keeps its place at step %d.", n+1))
	}
	st := newStyles(m.style)
	title := margin + "  " + st.title.Render(fit(target.Title, m.contentWidth()-2))
	return m.page("Go to this lesson?", title+"\n\n"+m.block(st.text, strings.Join(lines, "\n")))
}

// typeNumber moves the list cursor to the lesson whose number is typed. Digits
// in a row make one number while it names a lesson; otherwise the digit starts
// a new one. A digit that names no lesson changes nothing.
func (m *Model) typeNumber(d int) {
	n := m.typed*10 + d
	if n >= len(m.lessons) {
		n = d
	}
	if n >= len(m.lessons) {
		return
	}
	m.typed, m.listCursor = n, n
	m.show(viewList)
}

// updateList handles a key in the lesson list view.
func (m Model) updateList(key string) (tea.Model, tea.Cmd) {
	if d, ok := digit(key); ok {
		m.typeNumber(d)
		return m, nil
	}
	// Any other key ends the typed number; the list is only left by one.
	m.typed = 0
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

// footerItem is one key of the footer and what it does.
type footerItem struct {
	key, words string
	main       bool // the main action of the view
}

// footerItems is the content of the footer of the shown view, in order.
func (m Model) footerItems() []footerItem {
	quit := footerItem{key: "q", words: "close"}
	back := footerItem{key: "Esc", words: "back"}
	choose := footerItem{key: "↑/↓", words: "choose"}
	switch m.view {
	case viewMenu:
		return []footerItem{choose, {key: "Enter", words: "run"}, back, quit}
	case viewConfirm, viewGoto:
		return []footerItem{{key: "y", words: "yes", main: true}, {key: "n/Esc", words: "back"}, quit}
	case viewList:
		return []footerItem{choose, {key: "Enter", words: "open"}, back, quit}
	}
	items := []footerItem{{key: "↑/↓", words: "scroll"}, quit, {key: "m", words: "menu"}}
	if m.state.Known && m.state.Done {
		items = append(items, footerItem{key: "Enter", words: "next step", main: true})
	}
	if m.complete() && m.hasNext() {
		items = append(items, footerItem{key: "Enter", words: "next lesson", main: true})
	}
	if m.canSkip() {
		items = append(items, footerItem{key: "s", words: "skip"})
	}
	return items
}

const footerSep = " · "

// Footer is the key help line of the shown view, without its margin and style.
// The longest is 56 columns, 58 with the margin, inside the 62 of a popup in an
// 80-column terminal.
func (m Model) Footer() string {
	var parts []string
	for _, it := range m.footerItems() {
		parts = append(parts, it.key+" "+it.words)
	}
	return strings.Join(parts, footerSep)
}

// styledFooter is Footer as it is shown: behind the margin, with bold keys, dim
// words and the main action in color.
func (m Model) styledFooter() string {
	st := newStyles(m.style)
	var b strings.Builder
	b.WriteString(margin)
	for i, it := range m.footerItems() {
		if i > 0 {
			b.WriteString(st.dim.Render(footerSep))
		}
		key, words := st.key, st.dim
		if it.main {
			key, words = st.main, st.main
			if st.colored {
				key = key.Bold(true)
			}
		}
		b.WriteString(key.Render(it.key) + words.Render(" "+it.words))
	}
	return b.String()
}

// View implements tea.Model.
func (m Model) View() tea.View {
	v := tea.NewView(m.vp.View() + "\n" + m.styledFooter())
	v.AltScreen = true
	return v
}

// Run shows the popup until the learner closes it.
func Run(c tmux.Client, lessons []lesson.Lesson) error {
	_, err := tea.NewProgram(New(c, lessons)).Run()
	return err
}
