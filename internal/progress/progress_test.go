package progress

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestPath(t *testing.T) {
	t.Run("XDG_STATE_HOME set", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("XDG_STATE_HOME", dir)
		got, err := Path("sock")
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(dir, "learn-tmux", "progress-sock.json"); got != want {
			t.Fatalf("Path = %q, want %q", got, want)
		}
	})
	home := t.TempDir()
	for name, xdg := range map[string]string{"unset": "", "relative": "state/rel"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("HOME", home)
			t.Setenv("XDG_STATE_HOME", xdg)
			got, err := Path("sock")
			if err != nil {
				t.Fatal(err)
			}
			if want := filepath.Join(home, ".local", "state", "learn-tmux", "progress-sock.json"); got != want {
				t.Fatalf("Path = %q, want %q", got, want)
			}
		})
	}
}

func TestLoadMissing(t *testing.T) {
	p, ok, err := Load(filepath.Join(t.TempDir(), "nope.json"))
	if err != nil || ok || !reflect.DeepEqual(p, Progress{}) {
		t.Fatalf("Load = %+v, %v, %v; want zero, false, nil", p, ok, err)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.json")
	for _, want := range []Progress{
		{Lesson: "tour"},
		{Lesson: "tour", Step: 3},
		{Lesson: "prefix-and-prompt", Step: 5, Complete: true},
		{Lesson: "panes-create-move", Step: 2, Lessons: map[string]LessonState{
			"tour":              {Step: 4, Completed: true},
			"prefix-and-prompt": {Step: 5, Completed: true},
			"panes-create-move": {Step: 2},
		}},
	} {
		if err := Save(path, want); err != nil {
			t.Fatal(err)
		}
		got, ok, err := Load(path)
		if err != nil || !ok || !reflect.DeepEqual(got, want) {
			t.Fatalf("Load = %+v, %v, %v; want %+v", got, ok, err, want)
		}
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("directory has %d entries, want only the progress file (no temp files left)", len(entries))
	}
}

func TestLoadCorrupt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := Load(path); err == nil || ok {
		t.Fatalf("Load of a corrupt file: ok=%v err=%v, want an error", ok, err)
	}
}

func TestSaveCreatesDirectories(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "b", "p.json")
	if err := Save(path, Progress{Lesson: "x"}); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := Load(path); err != nil || !ok {
		t.Fatalf("Load after Save: ok=%v err=%v", ok, err)
	}
}

// A file from before the step field existed loads as step 0.
func TestLoadFileWithoutStep(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.json")
	if err := os.WriteFile(path, []byte(`{"lesson":"tour","complete":false}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, ok, err := Load(path)
	if err != nil || !ok || !reflect.DeepEqual(got, Progress{Lesson: "tour"}) {
		t.Fatalf("Load = %+v, %v, %v; want {tour 0 false}", got, ok, err)
	}
}

func TestSaveFormat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.json")
	if err := Save(path, Progress{Lesson: "tour", Step: 2}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"lesson":"tour","step":2,"complete":false}` + "\n"; string(data) != want {
		t.Fatalf("file = %q, want %q", data, want)
	}
}

// A file from before the per-lesson states existed loads with a nil map and
// the top level intact.
func TestLoadFileWithoutLessons(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.json")
	if err := os.WriteFile(path, []byte(`{"lesson":"panes-create-move","step":2,"complete":false}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, ok, err := Load(path)
	if err != nil || !ok {
		t.Fatalf("Load = %+v, %v, %v", got, ok, err)
	}
	if got.Lessons != nil || got.Lesson != "panes-create-move" || got.Step != 2 || got.Complete {
		t.Fatalf("Load = %+v, want the top level intact and no lesson states", got)
	}
}

func TestSaveFormatWithLessons(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.json")
	p := Progress{Lesson: "b", Step: 2, Lessons: map[string]LessonState{
		"a": {Step: 4, Completed: true},
		"b": {Step: 2},
	}}
	if err := Save(path, p); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// "completed" is left out when false.
	want := `{"lesson":"b","step":2,"complete":false,"lessons":{"a":{"step":4,"completed":true},"b":{"step":2}}}` + "\n"
	if string(data) != want {
		t.Fatalf("file = %q, want %q", data, want)
	}
}
