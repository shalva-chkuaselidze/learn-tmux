// Package lesson defines lesson content and loads it from TOML files.
package lesson

import (
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
)

// MaxTaskLen is the longest allowed Task in characters. The status line shows
// "▶ " plus the task and must fit an 80-column terminal.
const MaxTaskLen = 76

// Step is one task the learner performs.
type Step struct {
	Task    string
	Explain string
	// Check is a tmux format string, evaluated by tmux itself. The step is
	// done when it expands to exactly "1".
	Check string
	// Solution is a list of tmux commands (each a name plus arguments) that
	// perform the step. Tests use it to prove the check.
	Solution [][]string
	// Restore is the list of tmux commands that rebuild this step's effect on
	// a new tmux server, when the learner resumes at a later step. It is a
	// pointer so that "absent" (nil: use Solution) differs from an empty list
	// (restore = [] in TOML: restore nothing). Use RestoreCommands to read it.
	Restore *[][]string
}

// RestoreCommands returns the commands that rebuild this step's effect on a
// new tmux server: Restore when the lesson sets it, otherwise Solution.
func (s Step) RestoreCommands() [][]string {
	if s.Restore == nil {
		return s.Solution
	}
	return *s.Restore
}

// Lesson is an ordered list of steps with an introduction.
type Lesson struct {
	ID    string
	Title string
	Intro string
	// Skippable lets the learner skip the lesson from the popup.
	Skippable bool
	Steps     []Step
}

// Validate checks a lesson for structural problems.
func (l Lesson) Validate() error {
	if strings.TrimSpace(l.ID) == "" {
		return errors.New("lesson has an empty id")
	}
	if strings.Contains(l.ID, ":") {
		return fmt.Errorf("lesson %q: the id must not contain %q", l.ID, ":")
	}
	if strings.TrimSpace(l.Title) == "" {
		return fmt.Errorf("lesson %q has an empty title", l.ID)
	}
	if len(l.Steps) == 0 {
		return fmt.Errorf("lesson %q has no steps", l.ID)
	}
	for i, s := range l.Steps {
		n := i + 1
		if strings.TrimSpace(s.Task) == "" {
			return fmt.Errorf("lesson %q step %d: empty task", l.ID, n)
		}
		if strings.ContainsAny(s.Task, "\r\n") {
			return fmt.Errorf("lesson %q step %d: task contains a newline", l.ID, n)
		}
		if utf8.RuneCountInString(s.Task) > MaxTaskLen {
			return fmt.Errorf("lesson %q step %d: task longer than %d characters", l.ID, n, MaxTaskLen)
		}
		if strings.TrimSpace(s.Check) == "" {
			return fmt.Errorf("lesson %q step %d: empty check", l.ID, n)
		}
		if len(s.Solution) == 0 {
			return fmt.Errorf("lesson %q step %d: no solution", l.ID, n)
		}
		for _, cmd := range s.Solution {
			if len(cmd) == 0 {
				return fmt.Errorf("lesson %q step %d: empty solution command", l.ID, n)
			}
		}
		for _, cmd := range s.RestoreCommands() {
			if len(cmd) == 0 {
				return fmt.Errorf("lesson %q step %d: empty restore command", l.ID, n)
			}
		}
	}
	return nil
}

// Parse decodes and validates one lesson from TOML.
func Parse(data []byte) (Lesson, error) {
	var l Lesson
	if _, err := toml.Decode(string(data), &l); err != nil {
		return Lesson{}, err
	}
	if err := l.Validate(); err != nil {
		return Lesson{}, err
	}
	return l, nil
}

// LoadAll parses every *.toml file in the root of fsys, sorted by file name.
// It fails on invalid lessons and on duplicate IDs.
func LoadAll(fsys fs.FS) ([]Lesson, error) {
	names, err := fs.Glob(fsys, "*.toml")
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	var out []Lesson
	seen := map[string]string{}
	for _, name := range names {
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		l, err := Parse(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if prev, dup := seen[l.ID]; dup {
			return nil, fmt.Errorf("%s: duplicate lesson id %q (also in %s)", name, l.ID, prev)
		}
		seen[l.ID] = name
		out = append(out, l)
	}
	return out, nil
}
