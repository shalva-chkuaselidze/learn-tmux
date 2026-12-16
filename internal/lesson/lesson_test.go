package lesson

import (
	"strings"
	"testing"
	"testing/fstest"
)

const valid = `
id = "a"
title = "A"
intro = "hi"
[[steps]]
task = "t"
explain = "e"
check = "#{==:1,1}"
solution = [["split-window", "-h"]]
`

func TestParseValid(t *testing.T) {
	l, err := Parse([]byte(valid))
	if err != nil {
		t.Fatal(err)
	}
	if l.ID != "a" || l.Title != "A" || len(l.Steps) != 1 {
		t.Fatalf("unexpected lesson: %+v", l)
	}
	s := l.Steps[0]
	if s.Task != "t" || s.Check != "#{==:1,1}" || len(s.Solution) != 1 || s.Solution[0][1] != "-h" {
		t.Fatalf("unexpected step: %+v", s)
	}
}

func TestValidateRejects(t *testing.T) {
	good := func() Lesson {
		return Lesson{ID: "a", Title: "A", Steps: []Step{{Task: "t", Check: "c", Solution: [][]string{{"x"}}}}}
	}
	cases := map[string]func(*Lesson){
		"empty id":        func(l *Lesson) { l.ID = "" },
		"empty title":     func(l *Lesson) { l.Title = "" },
		"no steps":        func(l *Lesson) { l.Steps = nil },
		"empty task":      func(l *Lesson) { l.Steps[0].Task = "" },
		"empty check":     func(l *Lesson) { l.Steps[0].Check = "" },
		"newline in task": func(l *Lesson) { l.Steps[0].Task = "a\nb" },
		"long task":       func(l *Lesson) { l.Steps[0].Task = strings.Repeat("x", MaxTaskLen+1) },
		"no solution":     func(l *Lesson) { l.Steps[0].Solution = nil },
	}
	if err := good().Validate(); err != nil {
		t.Fatalf("good lesson rejected: %v", err)
	}
	for name, mutate := range cases {
		l := good()
		mutate(&l)
		if err := l.Validate(); err == nil {
			t.Errorf("%s: want error, got nil", name)
		}
	}
	l := good()
	l.Steps[0].Task = strings.Repeat("x", MaxTaskLen)
	if err := l.Validate(); err != nil {
		t.Errorf("task of exactly %d chars rejected: %v", MaxTaskLen, err)
	}
}

func TestTaskLengthCountsRunes(t *testing.T) {
	if MaxTaskLen != 76 {
		t.Fatalf("MaxTaskLen = %d, want 76", MaxTaskLen)
	}
	mk := func(n int) Lesson {
		return Lesson{ID: "a", Title: "A", Steps: []Step{{Task: strings.Repeat("é", n), Check: "c", Solution: [][]string{{"x"}}}}}
	}
	if err := mk(76).Validate(); err != nil {
		t.Errorf("76-rune task rejected: %v", err)
	}
	if err := mk(77).Validate(); err == nil {
		t.Error("77-rune task accepted")
	}
}

func TestLoadAllSortedAndDuplicates(t *testing.T) {
	mk := func(id string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte(strings.Replace(valid, `id = "a"`, `id = "`+id+`"`, 1))}
	}
	fsys := fstest.MapFS{"02-b.toml": mk("b"), "01-a.toml": mk("a"), "ignored.txt": mk("z")}
	ls, err := LoadAll(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) != 2 || ls[0].ID != "a" || ls[1].ID != "b" {
		t.Fatalf("unexpected order: %+v", ls)
	}
	dup := fstest.MapFS{"01.toml": mk("a"), "02.toml": mk("a")}
	if _, err := LoadAll(dup); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("want duplicate error, got %v", err)
	}
	bad := fstest.MapFS{"01.toml": {Data: []byte("id = ")}}
	if _, err := LoadAll(bad); err == nil {
		t.Fatal("want parse error")
	}
}

func TestParseSkippable(t *testing.T) {
	l, err := Parse([]byte(valid))
	if err != nil {
		t.Fatal(err)
	}
	if l.Skippable {
		t.Error("skippable defaults to true, want false")
	}
	l, err = Parse([]byte(strings.Replace(valid, `intro = "hi"`, "intro = \"hi\"\nskippable = true", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if !l.Skippable {
		t.Error("skippable = true was not parsed")
	}
}
