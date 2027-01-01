package lesson

import (
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
)

// The status line shows "▶ " plus the task and must fit an 80-column terminal.
const MaxTaskLen = 76

type Step struct {
	Task    string
	Explain string
	// Check is a tmux format string, evaluated by tmux itself. Config is a
	// list of regular expressions (RE2) for the text of the practice config. A
	// step needs at least one of the two, and is done when Check, if set,
	// expands to exactly "1" and every expression in Config matches.
	Check  string
	Config []string
	// Solution is a list of tmux commands (each a name plus arguments) that
	// perform the step. Tests use it to prove the check.
	Solution [][]string
	// Restore is the list of tmux commands that rebuild this step's effect on
	// a new tmux server, when the learner resumes at a later step. It is a
	// pointer so that "absent" (nil: use Solution) differs from an empty list
	// (restore = [] in TOML: restore nothing). Use RestoreCommands to read it.
	Restore *[][]string
}

func (s Step) RestoreCommands() [][]string {
	if s.Restore == nil {
		return s.Solution
	}
	return *s.Restore
}

type Lesson struct {
	ID        string
	Title     string
	Intro     string
	Skippable bool
	Steps     []Step
}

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
		if strings.TrimSpace(s.Check) == "" && len(s.Config) == 0 {
			return fmt.Errorf("lesson %q step %d: no check and no config", l.ID, n)
		}
		for _, expr := range s.Config {
			if expr == "" {
				return fmt.Errorf("lesson %q step %d: empty config expression", l.ID, n)
			}
			if _, err := regexp.Compile(expr); err != nil {
				return fmt.Errorf("lesson %q step %d: config: %w", l.ID, n, err)
			}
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
