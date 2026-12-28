// Package engine watches the learner's tmux session, decides when a lesson
// step is done and keeps the status lines and progress options up to date.
// It is the only writer of tutorial progress.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/shalva-chkuaselidze/learn-tmux/internal/lesson"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/popup"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/progress"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/tmux"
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
	// OptBuild is the build ID of the binary that started the server, written
	// by the launcher's config.
	OptBuild = "@ltx_build"
	// OptComplete is "1" when the lesson is complete, otherwise "0".
	OptComplete = "@ltx_complete"
	// OptIntro holds the ID of the lesson whose intro popup was opened.
	OptIntro = "@ltx_intro"
	// OptAction is a reader request: "<action>:<lesson-id>", for example
	// "restart:tour". The lesson ID keeps a stale request from acting on another
	// lesson. The restart-step action adds the 0-based step the reader showed:
	// "restart-step:<lesson-id>:<step>". The goto action adds the ID of the
	// lesson to open: "goto:<lesson-id>:<target-id>". The start-over action
	// clears all progress: "start-over:<lesson-id>".
	OptAction = "@ltx_action"
	// OptNext is "1" when the lesson is complete and a next lesson exists,
	// otherwise "0".
	OptNext = "@ltx_next"
	// OptLessons holds the JSON of the per-lesson states, a map from lesson ID
	// to progress.LessonState: the place of each lesson that has one and
	// whether it has been completed.
	OptLessons = "@ltx_lessons"
	// OptSwitched, OptAttached and OptDetached are client-event marks, written
	// by the hooks in the launcher's config and cleared when a step starts, so a
	// mark means "during this step". OptSwitched holds the name of the session
	// a client switched to; OptAttached and OptDetached are "1" once a client
	// has attached or detached.
	OptSwitched = "@ltx_switched"
	OptAttached = "@ltx_attached"
	OptDetached = "@ltx_detached"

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

// ErrReplaced is returned by Run when another engine has taken over: the
// recorded engine PID is not this process's.
var ErrReplaced = errors.New("engine was replaced by another engine")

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
	// Exe is the path of the learn-tmux binary, used to open the intro popup.
	// With it empty the intro never opens by itself.
	Exe string
	// ProgressPath is the file that keeps the progress across tmux servers.
	// With it empty, progress is neither loaded nor saved.
	ProgressPath string

	client  tmux.Client
	lessons []lesson.Lesson
	now     func() time.Time
	pid     func() int

	// Seams for tests: the attached clients, and starting the popup (without
	// waiting for it to close) on one client.
	listClients func() ([]string, error)
	startPopup  func(client, command string)

	started bool
	li      int       // index of the current lesson
	step    int       // index of the current step; len(Steps) when complete
	done    bool      // current step is done and waiting to advance
	passAt  time.Time // when the current step was marked done

	lastTask, lastInfo string // last status text written, to skip no-op writes
	lastComplete       string // last @ltx_complete value written
	lastNext           string // last @ltx_next value written
	lastLessons        string // last @ltx_lessons value written
	introSeen          bool   // @ltx_intro is known to name the current lesson

	// states is the place and completed mark of every lesson that has one, by
	// lesson ID. The current lesson's entry is brought up to date by every
	// saveProgress.
	states map[string]progress.LessonState

	saved   progress.Progress // last progress known to be in the file
	savedOK bool              // saved is valid
}

// New creates an engine for the given lessons. It panics if lessons is empty.
func New(c tmux.Client, lessons []lesson.Lesson) *Engine {
	if len(lessons) == 0 {
		panic("engine: no lessons")
	}
	e := &Engine{
		AdvanceDelay: DefaultAdvanceDelay,
		client:       c,
		lessons:      lessons,
		now:          time.Now,
		pid:          os.Getpid,
		states:       map[string]progress.LessonState{},
	}
	e.listClients = e.clientNames
	e.startPopup = e.runPopup
	return e
}

// clientNames lists the names of the attached tmux clients.
func (e *Engine) clientNames() ([]string, error) {
	out, err := e.client.Run("list-clients", "-F", "#{client_name}")
	if err != nil {
		return nil, err
	}
	if out == "" {
		return nil, nil
	}
	return strings.Split(out, "\n"), nil
}

// runPopup starts `tmux display-popup` on client without waiting: from outside
// tmux the command blocks until the popup closes, and the engine must keep
// running meanwhile. A goroutine reaps the process and logs a failure.
func (e *Engine) runPopup(client, command string) {
	cmd := exec.Command("tmux", "-L", e.client.Socket, "display-popup",
		"-c", client, "-E", "-w", "80%", "-h", "80%", command)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		e.logf("intro popup: %v", err)
		return
	}
	go func() {
		if err := cmd.Wait(); err != nil {
			e.logf("intro popup: %v: %s", err, strings.TrimSpace(stderr.String()))
		}
	}()
}

func (e *Engine) logf(format string, args ...any) {
	if e.Logf != nil {
		e.Logf(format, args...)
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
	if err := e.checkReplaced(); err != nil {
		return err
	}
	if err := e.rebuildSession(); err != nil {
		return err
	}

	req, err := e.takeAdvanceRequest()
	if err != nil {
		return err
	}
	moved, err := e.takeActionRequest()
	if err != nil {
		return err
	}
	if !moved && req && e.step >= len(e.lessons[e.li].Steps) && e.hasNext() {
		if err := e.nextLesson(); err != nil {
			return err
		}
		moved = true
	}
	if moved {
		// The intro of the new lesson opens on the next tick, not now: the
		// transition was usually asked for from the reader's popup, and tmux
		// ignores display-popup (without an error) while another popup is open
		// on that client. The poll interval gives that popup time to close.
		return e.render()
	}

	cur := e.lessons[e.li]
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
			e.saveProgress()
		}
	}
	// Only a step that was already done when this pass began can advance, so a
	// stale request never skips a step that has just been completed.
	if wasDone && (req || e.now().Sub(e.passAt) >= e.AdvanceDelay) {
		if err := e.advance(); err != nil {
			return err
		}
	}
	if err := e.render(); err != nil {
		return err
	}
	return e.openIntro()
}

// openIntro opens the lesson popup once per lesson: while the lesson is at
// step 1, that step is not done and a client is attached. @ltx_intro records
// the lesson, so the popup stays closed after the learner closes it, and after
// an engine restart.
func (e *Engine) openIntro() error {
	if e.step != 0 || e.done || e.introSeen || e.Exe == "" {
		return nil
	}
	id := e.lessons[e.li].ID
	seen, _, err := e.client.GlobalOption(OptIntro)
	if err != nil {
		return err
	}
	if seen == id {
		e.introSeen = true
		return nil
	}
	names, err := e.listClients()
	if err != nil {
		return err
	}
	if len(names) == 0 {
		return nil
	}
	if err := e.client.SetGlobalOption(OptIntro, id); err != nil {
		return err
	}
	e.introSeen = true
	e.startPopup(names[0], popup.Command(e.Exe, e.client.Socket))
	return nil
}

// start loads the starting state. First choice: the tmux options, when they
// name a valid lesson and step. Otherwise (a new tmux server) the progress
// file: its lesson and step, after the restore commands of the earlier steps
// have rebuilt the session state. With no usable file, the first lesson at
// step 0.
func (e *Engine) start() error {
	if err := e.client.SetGlobalOption(OptPID, strconv.Itoa(e.pid())); err != nil {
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
	// The progress file also holds the other lessons' places and marks. They are
	// loaded on both paths: the live options only describe the current lesson.
	saved, savedOK := e.loadProgress()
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
				e.saveProgress()
				return nil
			}
		}
	}
	// A new tmux server: resume the lesson and step saved in the progress file.
	// The new server has none of the session state that the earlier steps built,
	// and later steps' checks depend on it, so the earlier steps' restore
	// commands are replayed first.
	e.li, e.step, e.done = 0, 0, false
	if p := saved; savedOK {
		for i, l := range e.lessons {
			if l.ID == p.Lesson {
				e.li = i
			}
		}
		l := e.lessons[e.li]
		n := p.Step
		if p.Complete {
			n = len(l.Steps)
		}
		n = min(max(n, 0), len(l.Steps))
		if n > 0 && n < len(l.Steps) {
			// Start from one window and one pane: if an earlier attempt of
			// start() failed after restoring, a retry must not replay the
			// commands on top of its result.
			err := e.resetSession()
			if err != nil {
				return err
			}
			if err = e.restoreSteps(l, n); err != nil {
				e.logf("restore: %v; starting the lesson from its first step", err)
				if err := e.resetSession(); err != nil {
					return err
				}
				n = 0
			}
		}
		e.step = n
	}
	if err := e.client.SetGlobalOption(OptLesson, e.lessons[e.li].ID); err != nil {
		return err
	}
	if err := e.client.SetGlobalOption(OptStep, strconv.Itoa(e.step)); err != nil {
		return err
	}
	if err := e.client.SetGlobalOption(OptDone, "0"); err != nil {
		return err
	}
	e.saveProgress()
	return nil
}

// restoreSteps runs the restore commands of the first n steps of l, in order,
// and stops at the first error.
func (e *Engine) restoreSteps(l lesson.Lesson, n int) error {
	for i, st := range l.Steps[:n] {
		for _, cmd := range st.RestoreCommands() {
			if _, err := e.client.Run(cmd...); err != nil {
				return fmt.Errorf("step %d: %w", i+1, err)
			}
		}
	}
	return nil
}

// loadProgress reads the progress file and the per-lesson states in it. ok is
// false when there is no usable saved progress: no file path, no file, an
// unreadable or invalid file, or a lesson that no longer exists. Errors are
// logged and never stop the engine.
func (e *Engine) loadProgress() (progress.Progress, bool) {
	if e.ProgressPath == "" {
		return progress.Progress{}, false
	}
	p, ok, err := progress.Load(e.ProgressPath)
	if err != nil {
		e.logf("progress: %v; ignoring the saved progress", err)
		return progress.Progress{}, false
	}
	if !ok {
		return progress.Progress{}, false
	}
	e.saved, e.savedOK = p, true
	e.states = e.statesFrom(p)
	for _, l := range e.lessons {
		if l.ID == p.Lesson {
			return p, true
		}
	}
	return progress.Progress{}, false
}

// statesFrom reads the per-lesson states of a loaded progress file, ignoring
// lessons that no longer exist. A file without them (written before they
// existed) is migrated: every lesson before the file's lesson is completed and
// finished, and the file's lesson has the file's step and completeness. A file
// whose lesson no longer exists gives no states.
func (e *Engine) statesFrom(p progress.Progress) map[string]progress.LessonState {
	out := map[string]progress.LessonState{}
	if p.Lessons != nil {
		for _, l := range e.lessons {
			if st, ok := p.Lessons[l.ID]; ok {
				st.Step = min(max(st.Step, 0), len(l.Steps))
				out[l.ID] = st
			}
		}
		return out
	}
	cur := -1
	for i, l := range e.lessons {
		if l.ID == p.Lesson {
			cur = i
		}
	}
	for i := 0; i < cur; i++ {
		out[e.lessons[i].ID] = progress.LessonState{Step: len(e.lessons[i].Steps), Completed: true}
	}
	if cur >= 0 {
		l := e.lessons[cur]
		n := p.Step
		if p.Complete {
			n = len(l.Steps)
		}
		n = min(max(n, 0), len(l.Steps))
		out[l.ID] = progress.LessonState{Step: n, Completed: n >= len(l.Steps)}
	}
	return out
}

// saveProgress brings the current lesson's state up to date, then writes the
// current lesson, the step to resume at, completeness and every lesson's state
// to the progress file when they differ from what was last saved. The step to
// resume at is the current step, or the next one once the current step is done.
// A lesson is completed from the moment it is finished (its place is its
// length), and stays so. The top-level completeness is only e.step >= len, which
// resuming depends on. Errors are logged, not returned.
func (e *Engine) saveProgress() {
	l := e.lessons[e.li]
	step := e.step
	if e.done {
		step++
	}
	step = min(step, len(l.Steps))
	st := e.states[l.ID]
	st.Step = step
	// The lesson is finished once its resume step is its length: also when the
	// last step is done and has not advanced yet.
	st.Completed = st.Completed || step >= len(l.Steps)
	e.states[l.ID] = st
	if e.ProgressPath == "" {
		return
	}
	p := progress.Progress{Lesson: l.ID, Step: step, Complete: e.step >= len(l.Steps), Lessons: maps.Clone(e.states)}
	if e.savedOK && reflect.DeepEqual(e.saved, p) {
		return
	}
	if err := progress.Save(e.ProgressPath, p); err != nil {
		e.logf("progress: %v", err)
		return
	}
	e.saved, e.savedOK = p, true
}

// hasNext reports whether a lesson follows the current one.
func (e *Engine) hasNext() bool { return e.li+1 < len(e.lessons) }

// checkReplaced returns ErrReplaced when @ltx_engine_pid names another process.
func (e *Engine) checkReplaced() error {
	v, ok, err := e.client.GlobalOption(OptPID)
	if err != nil {
		return err
	}
	if ok && v != strconv.Itoa(e.pid()) {
		return ErrReplaced
	}
	return nil
}

// takeActionRequest reads and clears the reader's action request. A request
// that names the current lesson and a known action is carried out; any other
// request is ignored (an unknown action name is also logged). It reports true
// when the lesson or its step changed.
func (e *Engine) takeActionRequest() (bool, error) {
	v, ok, err := e.client.GlobalOption(OptAction)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	if err := e.client.UnsetGlobalOption(OptAction); err != nil {
		return false, err
	}
	name, rest, _ := strings.Cut(v, ":")
	id, stepStr, target := rest, "", ""
	switch name {
	case "restart-step":
		// Lesson IDs hold no ":", so the step follows the last one.
		if i := strings.LastIndex(rest, ":"); i >= 0 {
			id, stepStr = rest[:i], rest[i+1:]
		}
	case "goto":
		// The target follows the first ":".
		id, target, _ = strings.Cut(rest, ":")
	}
	cur := e.lessons[e.li]
	if id != cur.ID {
		return false, nil
	}
	switch name {
	case "skip":
		if !cur.Skippable || e.step >= len(cur.Steps) || !e.hasNext() {
			return false, nil
		}
		if err := e.nextLesson(); err != nil {
			return false, err
		}
		return true, nil
	case "restart":
		if err := e.restartLesson(); err != nil {
			return false, err
		}
		return true, nil
	case "restart-step":
		n, convErr := strconv.Atoi(stepStr)
		if convErr != nil {
			e.logf("restart-step: bad step %q", stepStr)
			return false, nil
		}
		// The reader shows the state it read when it opened, so the engine may
		// be one step ahead; a step beyond the engine's is never valid.
		if n < 0 || n > e.step || n >= len(cur.Steps) {
			return false, nil
		}
		if err := e.restartStep(n); err != nil {
			return false, err
		}
		return true, nil
	case "goto":
		if target == cur.ID {
			return false, nil
		}
		for i, l := range e.lessons {
			if l.ID != target {
				continue
			}
			if err := e.openLesson(i); err != nil {
				return false, err
			}
			return true, nil
		}
		e.logf("goto: unknown lesson %q", target)
		return false, nil
	case "start-over":
		e.states = map[string]progress.LessonState{}
		if err := e.openLesson(0); err != nil {
			return false, err
		}
		return true, nil
	default:
		e.logf("unknown action %q", name)
		return false, nil
	}
}

// rebuildSession brings back the tutorial session when it has disappeared from
// a running server (the learner closed or renamed it): it creates the session
// and starts the current step again in it, as "Restart this step" does. A
// complete lesson stays complete, with all of its steps set up again.
func (e *Engine) rebuildSession() error {
	// "=": only the exact name, not a session whose name merely starts with it.
	_, err := e.client.Run("has-session", "-t", "="+Session)
	if err == nil || tmux.ServerGone(err) {
		return err
	}
	// -N: never start a new server, should this one have just stopped.
	if _, err := e.client.Run("-N", "new-session", "-d", "-s", Session); err != nil {
		return err
	}
	e.logf("the %s session was gone; rebuilt it", Session)
	return e.restartStep(e.step)
}

// resetSession leaves the tutorial session as the only session, with one window,
// at the first index, with one pane, so every lesson starts the same way. A
// client in another session moves to the tutorial session (the launcher's
// config sets detach-on-destroy off).
func (e *Engine) resetSession() error {
	if _, err := e.client.Run("kill-session", "-a", "-t", "="+Session); err != nil {
		return err
	}
	if _, err := e.client.Run("new-window", "-t", Session+":"); err != nil {
		return err
	}
	if _, err := e.client.Run("kill-window", "-a", "-t", Session+":"); err != nil {
		return err
	}
	// The new window took the first free index, which is not the first one
	// when the old window held it.
	_, err := e.client.Run("move-window", "-r", "-t", Session+":")
	return err
}

// startLesson makes the current lesson (e.li) start at step 1, not done, and
// publishes and saves that.
func (e *Engine) startLesson() error { return e.startAt(0) }

// startAt makes the current lesson (e.li) start at step n, not done, and
// publishes and saves that.
func (e *Engine) startAt(n int) error {
	if err := e.clearMarks(); err != nil {
		return err
	}
	e.step, e.done = n, false
	e.passAt = e.now()
	if err := e.client.SetGlobalOption(OptLesson, e.lessons[e.li].ID); err != nil {
		return err
	}
	if err := e.client.SetGlobalOption(OptStep, strconv.Itoa(n)); err != nil {
		return err
	}
	if err := e.client.SetGlobalOption(OptDone, "0"); err != nil {
		return err
	}
	e.saveProgress()
	return nil
}

// clearMarks unsets the client-event marks. It runs whenever a step starts,
// after any reset and restore, so the marks those caused are gone too.
func (e *Engine) clearMarks() error {
	for _, name := range []string{OptSwitched, OptAttached, OptDetached} {
		if err := e.client.UnsetGlobalOption(name); err != nil {
			return err
		}
	}
	return nil
}

// nextLesson moves to the next lesson, in a reset session: where it was left,
// or its first step.
func (e *Engine) nextLesson() error { return e.openLesson(e.li + 1) }

// openLesson makes lesson i the current one, in a reset session. A lesson left
// partway (its saved place is after step 1 and before its end) continues there,
// with the restore commands of the earlier steps replayed, and never opens its
// intro. Any other lesson (never started, or finished) starts at step 1, and
// its intro opens on a following tick. If a restore command fails, the lesson
// starts at step 1 in a reset session.
func (e *Engine) openLesson(i int) error {
	if err := e.resetSession(); err != nil {
		return err
	}
	e.li = i
	e.introSeen = false
	l := e.lessons[i]
	n := 0
	if st := e.states[l.ID]; st.Step > 0 && st.Step < len(l.Steps) {
		n = st.Step
	}
	if n > 0 {
		if err := e.restoreSteps(l, n); err != nil {
			e.logf("restore: %v; starting the lesson from its first step", err)
			if err := e.resetSession(); err != nil {
				return err
			}
			n = 0
		}
	}
	if n == 0 {
		// @ltx_intro may still name this lesson from an earlier visit; the intro
		// of a lesson that starts at step 1 must open.
		if err := e.client.UnsetGlobalOption(OptIntro); err != nil {
			return err
		}
	}
	return e.startAt(n)
}

// restartLesson starts the current lesson again from step 1, in a reset
// session. It does not reopen the intro: the learner has just come from the
// lesson popup, and prefix T shows the intro again. So the intro counts as
// seen even if it never opened, as after resuming a complete lesson from the
// progress file.
func (e *Engine) restartLesson() error {
	if err := e.resetSession(); err != nil {
		return err
	}
	if err := e.client.SetGlobalOption(OptIntro, e.lessons[e.li].ID); err != nil {
		return err
	}
	e.introSeen = true
	return e.startLesson()
}

// restartStep starts step n (0-based) of the current lesson again: the session
// is reset and the restore commands of the steps before n are replayed, as when
// resuming. If a restore command fails, the lesson starts over from step 1 in a
// reset session. Like restartLesson, it never reopens the intro.
func (e *Engine) restartStep(n int) error {
	l := e.lessons[e.li]
	if err := e.resetSession(); err != nil {
		return err
	}
	if err := e.restoreSteps(l, n); err != nil {
		e.logf("restore: %v; starting the lesson from its first step", err)
		if err := e.resetSession(); err != nil {
			return err
		}
		n = 0
	}
	if err := e.client.SetGlobalOption(OptIntro, l.ID); err != nil {
		return err
	}
	e.introSeen = true
	return e.startAt(n)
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
	if err := e.clearMarks(); err != nil {
		return err
	}
	e.step++
	e.done = false
	if err := e.client.SetGlobalOption(OptStep, strconv.Itoa(e.step)); err != nil {
		return err
	}
	if err := e.client.SetGlobalOption(OptDone, "0"); err != nil {
		return err
	}
	e.saveProgress()
	return nil
}

// render writes the two status lines when their text changed.
func (e *Engine) render() error {
	cur := e.lessons[e.li]
	title := Escape(cur.Title)
	total := len(cur.Steps)

	var task, info string
	complete, next := "0", "0"
	switch {
	case e.step >= total:
		complete = "1"
		task = "#[fg=green]✓ Lesson complete: " + title
		if e.hasNext() {
			next = "1"
			info = "#[bg=yellow,fg=black,bold] prefix (Ctrl+b), then Enter: next lesson #[default]#[dim] · next: " +
				Escape(e.lessons[e.li+1].Title)
		} else {
			info = "#[dim]all lessons done, more are coming · prefix (Ctrl+b), then T (Shift+t): open lesson"
		}
	case e.done:
		secs := int((e.AdvanceDelay - e.now().Sub(e.passAt) + time.Second - 1) / time.Second)
		if secs < 0 {
			secs = 0
		}
		task = "#[fg=green]✓ " + Escape(cur.Steps[e.step].Task)
		info = fmt.Sprintf("#[bg=yellow,fg=black,bold] next step in %ds · prefix (Ctrl+b), then Enter: continue now #[default]#[dim] · step %d/%d · %s",
			secs, e.step+1, total, title)
	default:
		task = "#[bold]▶ " + Escape(cur.Steps[e.step].Task)
		info = fmt.Sprintf("#[dim]step %d/%d · prefix (Ctrl+b), then T (Shift+t): open lesson · %s", e.step+1, total, title)
	}

	if complete != e.lastComplete {
		if err := e.client.SetGlobalOption(OptComplete, complete); err != nil {
			return err
		}
		e.lastComplete = complete
	}
	if next != e.lastNext {
		if err := e.client.SetGlobalOption(OptNext, next); err != nil {
			return err
		}
		e.lastNext = next
	}
	lessonsJSON, err := json.Marshal(e.states)
	if err != nil {
		return err
	}
	if s := string(lessonsJSON); s != e.lastLessons {
		if err := e.client.SetGlobalOption(OptLessons, s); err != nil {
			return err
		}
		e.lastLessons = s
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
// returns ErrServerGone) or another engine has replaced this one (it then
// returns ErrReplaced). Other tick errors are logged and retried.
func (e *Engine) Run(ctx context.Context) error {
	t := time.NewTicker(PollInterval)
	defer t.Stop()
	gone := 0
	for {
		err := e.Tick()
		switch {
		case err == nil:
			gone = 0
		case errors.Is(err, ErrReplaced):
			return ErrReplaced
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
