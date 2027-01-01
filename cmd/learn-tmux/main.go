// Command learn-tmux is an interactive tmux tutorial.
//
// The internal modes "engine" and "read" are started by the launcher and the
// popup key binding; they are not listed in --help.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"syscall"

	"github.com/shalva-chkuaselidze/learn-tmux/internal/engine"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/launcher"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/lesson"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/progress"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/reader"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/tmux"
	"github.com/shalva-chkuaselidze/learn-tmux/lessons"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "engine":
			os.Exit(runEngine(os.Args[2:]))
		case "read":
			os.Exit(runRead(os.Args[2:]))
		}
	}
	os.Exit(runLauncher(os.Args[1:]))
}

// parseSocket parses `--socket NAME` and rejects anything else, including
// positional arguments (the flag package would otherwise stop at the first one
// and silently ignore a later --socket). A non-nil version also accepts
// `--version` and reports it there, and a non-nil menu does the same for
// `--menu`. ok is false when the caller must exit with code.
func parseSocket(name string, args []string, usage func(), version, menu *bool) (socket string, code int, ok bool) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	sock := fs.String("socket", launcher.DefaultSocket, "tmux socket name of the tutorial server")
	if version != nil {
		fs.BoolVar(version, "version", false, "print the version and exit")
	}
	if menu != nil {
		fs.BoolVar(menu, "menu", false, "open the menu instead of the lesson")
	}
	if usage != nil {
		fs.Usage = usage
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return "", 0, false
		}
		return "", 2, false
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "unexpected argument %q\n", fs.Arg(0))
		fs.Usage()
		return "", 2, false
	}
	return *sock, 0, true
}

// versionString is the version Go stamped into the binary: a tag or
// pseudo-version, or "(devel)" when there is no version control information.
func versionString(info *debug.BuildInfo, ok bool) string {
	if !ok {
		return "unknown"
	}
	if info.Main.Version == "" {
		return "(devel)"
	}
	return info.Main.Version
}

func runLauncher(args []string) int {
	var version bool
	socket, code, ok := parseSocket("learn-tmux", args, func() {
		fmt.Fprintln(os.Stderr, "Usage: learn-tmux [--socket NAME]")
		fmt.Fprintln(os.Stderr, "\nStarts the interactive tmux tutorial in its own tmux server.")
		fmt.Fprintln(os.Stderr, "Run it from a terminal that is not inside tmux.")
		fmt.Fprintln(os.Stderr, "\n  --socket NAME   tmux socket name of the tutorial server (default \""+launcher.DefaultSocket+"\")")
		fmt.Fprintln(os.Stderr, "  --version       print the version and exit")
	}, &version, nil)
	if !ok {
		return code
	}
	// Before launcher.Run: --version works inside tmux and without tmux.
	if version {
		fmt.Println("learn-tmux", versionString(debug.ReadBuildInfo()))
		return 0
	}
	return launcher.Run(launcher.Options{Socket: socket})
}

func runEngine(args []string) int {
	socket, code, ok := parseSocket("engine", args, nil, nil, nil)
	if !ok {
		return code
	}
	if dir, err := launcher.CacheDir(); err == nil {
		path := filepath.Join(dir, "engine-"+socket+".log")
		if f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			defer f.Close()
			log.SetOutput(f)
		}
	}
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		log.Printf("load lessons: %v", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	e := engine.New(tmux.Client{Socket: socket}, ls)
	e.Logf = log.Printf
	if path, err := progress.Path(socket); err == nil {
		e.ProgressPath = path
	} else {
		log.Printf("cannot find the progress file; progress will not be saved: %v", err)
	}
	if path, err := launcher.PracticeConfigPath(); err == nil {
		e.ConfigPath = path
	} else {
		log.Printf("cannot find the practice config; steps that read it will not pass: %v", err)
	}
	if exe, err := os.Executable(); err == nil {
		e.Exe = exe
	} else {
		log.Printf("cannot find the learn-tmux binary; the intro popup will not open by itself: %v", err)
	}
	if err := e.Run(ctx); err != nil && !errors.Is(err, engine.ErrServerGone) && !errors.Is(err, engine.ErrReplaced) {
		log.Printf("engine: %v", err)
		return 1
	}
	return 0
}

func parseRead(args []string) (socket string, menu bool, code int, ok bool) {
	socket, code, ok = parseSocket("read", args, nil, nil, &menu)
	return socket, menu, code, ok
}

func runRead(args []string) int {
	socket, menu, code, ok := parseRead(args)
	if !ok {
		return code
	}
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load lessons: %v\n", err)
		return 1
	}
	run := reader.Run
	if menu {
		run = reader.RunMenu
	}
	if err := run(tmux.Client{Socket: socket}, ls); err != nil {
		fmt.Fprintf(os.Stderr, "reader: %v\n", err)
		return 1
	}
	return 0
}
