// Package progress saves which lesson the learner is on, so it survives the
// tmux server ending.
package progress

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Progress is the saved position: the lesson, the step to resume at, and
// whether the lesson is complete.
//
// Step is the index of the step to resume at, which is also the number of steps
// already done in the lesson. A file written before Step existed has no "step"
// field and reads as step 0. Complete true means the lesson is complete,
// whatever Step says.
//
// Lessons holds the place and the completed mark of every lesson that has one,
// the current lesson included. A file written before Lessons existed has no
// "lessons" field and reads as a nil map.
type Progress struct {
	Lesson   string                 `json:"lesson"`
	Step     int                    `json:"step"`
	Complete bool                   `json:"complete"`
	Lessons  map[string]LessonState `json:"lessons,omitempty"`
}

// LessonState is the saved state of one lesson. Step is the step to resume
// the lesson at, counted like Progress.Step; Step equal to the lesson's number
// of steps means the lesson is finished. Completed is true once the lesson has
// been finished at least once.
type LessonState struct {
	Step      int  `json:"step"`
	Completed bool `json:"completed,omitempty"`
}

// Path returns the progress file for a tmux socket:
// $XDG_STATE_HOME/learn-tmux/progress-<socket>.json, or
// ~/.local/state/learn-tmux/progress-<socket>.json when XDG_STATE_HOME is unset
// or not an absolute path.
func Path(socket string) (string, error) {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" || !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "learn-tmux", "progress-"+socket+".json"), nil
}

// Load reads the progress file. ok is false (with a nil error) when the file
// does not exist.
func Load(path string) (p Progress, ok bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Progress{}, false, nil
	}
	if err != nil {
		return Progress{}, false, err
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return Progress{}, false, fmt.Errorf("%s: %w", path, err)
	}
	return p, true, nil
}

// Save writes the progress file atomically: a temp file in the same directory
// is renamed over the target. Missing directories are created.
func Save(path string, p Progress) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".progress-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(append(data, '\n'))
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
