// Package reader is the popup that shows the full lesson text. It only reads
// progress from tmux options; the only things it writes are the requests to
// advance and to skip a lesson, which the engine acts on.
package reader

import (
	"fmt"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"

	"github.com/Cptnprice/learn-tmux/internal/engine"
	"github.com/Cptnprice/learn-tmux/internal/lesson"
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
	return State{LessonID: id, Step: step, Done: done == "1", Known: true}, nil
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

// Model is the Bubble Tea model of the popup.
type Model struct {
	client  tmux.Client
	lessons []lesson.Lesson
	style   string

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
	if scrollToCurrent {
		m.vp.SetYOffset(cur)
	}
	m.sized = true
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.layout(msg.Width, msg.Height, !m.sized)
		return m, nil
	case tea.KeyPressMsg:
		switch msg.String() {
		case "q", "esc", "ctrl+c":
			return m, tea.Quit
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
				if err := m.client.SetGlobalOption(engine.OptSkip, m.current.ID); err != nil {
					m.err = err
					m.layout(m.width, m.height, false)
					return m, nil
				}
				return m, tea.Quit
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

// Footer is the key help line.
func (m Model) Footer() string {
	f := "↑/↓ j/k PgUp/PgDn: scroll · q/Esc: close"
	if m.state.Known && m.state.Done {
		f += " · Enter: next step"
	}
	if m.complete() && m.hasNext() {
		f += " · Enter: next lesson"
	}
	if m.canSkip() {
		f += " · s: skip lesson"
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
