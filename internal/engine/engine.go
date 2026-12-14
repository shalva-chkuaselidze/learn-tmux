// Package engine watches the learner's tmux session, decides when a lesson
// step is done and keeps the status lines and progress options up to date.
// It is the only writer of tutorial progress.
package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Cptnprice/learn-tmux/internal/lesson"
	"github.com/Cptnprice/learn-tmux/internal/tmux"
)

// Names shared by the engine, launcher and reader.
const (
	// Session is the tutorial's tmux session name.
	Session = "learn-tmux"

	OptLesson  = "@ltx_lesson"
	OptStep    = "@ltx_step"
	OptDone    = "@ltx_done"
	OptAdvance = "@ltx_advance"
	OptPID     = "@ltx_engine_pid"

	// StatusTaskOpt and StatusInfoOpt are the two custom status lines.
	StatusTaskOpt = "status-format[1]"
	StatusInfoOpt = "status-format[2]"
)

// DefaultAdvanceDelay is how long a finished step waits before the next one.
const DefaultAdvanceDelay = 30 * time.Second

// PollInterval is how often Run calls Tick.
const PollInterval = 250 * time.Millisecond

// maxServerErrors is how many consecutive "server gone" errors end Run.
const maxServerErrors = 3

// ErrServerGone is returned by Run when the tmux server has stopped.
var ErrServerGone = errors.New("tmux server is gone")

// Escape makes text safe to embed in a tmux status format: `#` would start a
// format, style or shell command and `%` would be expanded by strftime.
func Escape(s string) string {
	s = strings.ReplaceAll(s, "#", "##")
	return strings.ReplaceAll(s, "%", "%%")
}

// Engine drives the lessons. Create it with New.
type Engine struct {
	// AdvanceDelay is how long a done step waits before the next one starts.
	AdvanceDelay time.Duration
	// Logf, if set, receives non-fatal errors from Run.
	Logf func(format string, args ...any)

	client  tmux.Client
	lessons []lesson.Lesson
	now     func() time.Time

	started bool
	li      int       // index of the current lesson
	step    int       // index of the current step; len(Steps) when complete
	done    bool      // current step is done and waiting to advance
	passAt  time.Time // when the current step was marked done

	lastTask, lastInfo string // last status text written, to skip no-op writes
}

// New creates an engine for the given lessons. It panics if lessons is empty.
func New(c tmux.Client, lessons []lesson.Lesson) *Engine {
	if len(lessons) == 0 {
		panic("engine: no lessons")
	}
	return &Engine{
		AdvanceDelay: DefaultAdvanceDelay,
		client:       c,
		lessons:      lessons,
		now:          time.Now,
	}
}

// Tick runs one deterministic pass: check the current step, advance if due
// and refresh the status lines.
func (e *Engine) Tick() error {
	if !e.started {
		if err := e.start(); err != nil {
			return err
		}
		e.started = true
	}
	cur := e.lessons[e.li]

	req, err := e.takeAdvanceRequest()
	if err != nil {
		return err
	}
	if e.step >= len(cur.Steps) {
		return e.render()
	}

	wasDone := e.done
	if !e.done {
		out, err := e.client.Display(Session+":", cur.Steps[e.step].Check)
		if err != nil {
			return err
		}
		if out == "1" {
			e.done = true
			e.passAt = e.now()
			if err := e.client.SetGlobalOption(OptDone, "1"); err != nil {
				return err
			}
		}
	}
	// Only a step that was already done when this pass began can advance, so a
	// stale request never skips a step that has just been completed.
	if wasDone && (req || e.now().Sub(e.passAt) >= e.AdvanceDelay) {
		if err := e.advance(); err != nil {
			return err
		}
	}
	return e.render()
}

// start loads the starting state: from the tmux options when they name a valid
// lesson and step, otherwise the first lesson at step 0.
func (e *Engine) start() error {
	if err := e.client.SetGlobalOption(OptPID, strconv.Itoa(os.Getpid())); err != nil {
		return err
	}
	id, idOK, err := e.client.GlobalOption(OptLesson)
	if err != nil {
		return err
	}
	stepStr, stepOK, err := e.client.GlobalOption(OptStep)
	if err != nil {
		return err
	}
	doneStr, _, err := e.client.GlobalOption(OptDone)
	if err != nil {
		return err
	}
	if idOK && stepOK {
		for i, l := range e.lessons {
			if l.ID != id {
				continue
			}
			n, convErr := strconv.Atoi(stepStr)
			if convErr == nil && n >= 0 && n <= len(l.Steps) {
				e.li, e.step = i, n
				e.done = doneStr == "1" && n < len(l.Steps)
				e.passAt = e.now()
				return nil
			}
		}
	}
	e.li, e.step, e.done = 0, 0, false
	if err := e.client.SetGlobalOption(OptLesson, e.lessons[0].ID); err != nil {
		return err
	}
	if err := e.client.SetGlobalOption(OptStep, "0"); err != nil {
		return err
	}
	return e.client.SetGlobalOption(OptDone, "0")
}

// takeAdvanceRequest reports whether the reader asked to advance, and clears
// the request.
func (e *Engine) takeAdvanceRequest() (bool, error) {
	v, ok, err := e.client.GlobalOption(OptAdvance)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	if v != "1" {
		return false, nil
	}
	if err := e.client.UnsetGlobalOption(OptAdvance); err != nil {
		return false, err
	}
	return true, nil
}

func (e *Engine) advance() error {
	e.step++
	e.done = false
	if err := e.client.SetGlobalOption(OptStep, strconv.Itoa(e.step)); err != nil {
		return err
	}
	return e.client.SetGlobalOption(OptDone, "0")
}

// render writes the two status lines when their text changed.
func (e *Engine) render() error {
	cur := e.lessons[e.li]
	title := Escape(cur.Title)
	total := len(cur.Steps)

	var task, info string
	switch {
	case e.step >= total:
		task = "#[fg=green]✓ Lesson complete: " + title
		info = fmt.Sprintf("#[dim]%s · all %d steps done · prefix (Ctrl+b), then T (Shift+t): open lesson", title, total)
	case e.done:
		secs := int((e.AdvanceDelay - e.now().Sub(e.passAt) + time.Second - 1) / time.Second)
		if secs < 0 {
			secs = 0
		}
		task = "#[fg=green]✓ " + Escape(cur.Steps[e.step].Task)
		info = fmt.Sprintf("#[dim]%s · step %d/%d · #[nodim,bg=yellow,fg=black,bold] next step in %ds · prefix (Ctrl+b), then Enter: continue now #[default]",
			title, e.step+1, total, secs)
	default:
		task = "#[bold]▶ " + Escape(cur.Steps[e.step].Task)
		info = fmt.Sprintf("#[dim]%s · step %d/%d · prefix (Ctrl+b), then T (Shift+t): open lesson", title, e.step+1, total)
	}

	if task != e.lastTask {
		if err := e.client.SetGlobalOption(StatusTaskOpt, task); err != nil {
			return err
		}
		e.lastTask = task
	}
	if info != e.lastInfo {
		if err := e.client.SetGlobalOption(StatusInfoOpt, info); err != nil {
			return err
		}
		e.lastInfo = info
	}
	return nil
}

// Run calls Tick every PollInterval until ctx is cancelled (it then returns
// nil) or the tmux server has been gone for three consecutive ticks (it then
// returns ErrServerGone). Other tick errors are logged and retried.
func (e *Engine) Run(ctx context.Context) error {
	t := time.NewTicker(PollInterval)
	defer t.Stop()
	gone := 0
	for {
		err := e.Tick()
		switch {
		case err == nil:
			gone = 0
		case tmux.ServerGone(err):
			gone++
			if gone >= maxServerErrors {
				return ErrServerGone
			}
		default:
			gone = 0
			if e.Logf != nil {
				e.Logf("tick: %v", err)
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}
