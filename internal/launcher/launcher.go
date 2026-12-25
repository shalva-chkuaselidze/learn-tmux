// Package launcher starts the tutorial: a dedicated tmux server and session,
// the background engine, and then attaches the learner's terminal.
package launcher

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/Cptnprice/learn-tmux/internal/engine"
	"github.com/Cptnprice/learn-tmux/internal/popup"
	"github.com/Cptnprice/learn-tmux/internal/tmux"
)

// DefaultSocket is the tmux socket name of the tutorial server.
const DefaultSocket = "learn-tmux"

// MinMajor and MinMinor are the oldest supported tmux version (display-popup).
const (
	MinMajor = 3
	MinMinor = 2
)

// Message printed when the launcher is started inside tmux.
const InsideTmuxMessage = "learn-tmux starts its own tmux; run it from a terminal that is not inside tmux."

// Options configure Run. Zero values select the real behavior; the function
// fields exist so tests can run the launcher without replacing the process or
// starting a real engine.
type Options struct {
	Socket string
	// Exe is the path of the learn-tmux binary; default os.Executable().
	Exe    string
	Stderr io.Writer
	Getenv func(string) string
	// StartEngine starts the background engine and returns its PID.
	StartEngine func(exe, socket string) (int, error)
	// Exec replaces the process (syscall.Exec). It only returns on failure.
	Exec func(path string, argv []string, env []string) error
	// Alive reports whether a process exists.
	Alive func(pid int) bool
}

// Run is the launcher. It returns the process exit code; on success it does
// not return because the process is replaced by `tmux attach`.
func Run(o Options) int {
	if o.Stderr == nil {
		o.Stderr = os.Stderr
	}
	if o.Getenv == nil {
		o.Getenv = os.Getenv
	}
	if o.StartEngine == nil {
		o.StartEngine = startEngine
	}
	if o.Exec == nil {
		o.Exec = syscall.Exec
	}
	if o.Alive == nil {
		o.Alive = processAlive
	}
	if o.Socket == "" {
		o.Socket = DefaultSocket
	}
	fail := func(format string, args ...any) int {
		fmt.Fprintf(o.Stderr, format+"\n", args...)
		return 1
	}

	if o.Getenv("TMUX") != "" {
		return fail("%s", InsideTmuxMessage)
	}
	if strings.ContainsAny(o.Socket, "/\x00") || o.Socket == "." || o.Socket == ".." {
		return fail("invalid socket name %q", o.Socket)
	}
	tmuxPath, err := exec.LookPath("tmux")
	if err != nil {
		return fail("tmux was not found on PATH; install tmux %d.%d or newer.", MinMajor, MinMinor)
	}
	major, minor, err := tmux.Version()
	if err != nil {
		return fail("could not determine the tmux version: %v", err)
	}
	if major < MinMajor || (major == MinMajor && minor < MinMinor) {
		return fail("tmux %d.%d is too old; learn-tmux needs %d.%d or newer.", major, minor, MinMajor, MinMinor)
	}

	exe := o.Exe
	if exe == "" {
		exe, err = os.Executable()
		if err != nil {
			return fail("cannot find the learn-tmux binary: %v", err)
		}
	}

	c := tmux.Client{Socket: o.Socket}
	if !c.HasSession(engine.Session) {
		conf, err := writeConfig(exe, o.Socket)
		if err != nil {
			return fail("cannot write the tmux config: %v", err)
		}
		if _, err := c.Run("-f", conf, "new-session", "-d", "-s", engine.Session); err != nil {
			return fail("cannot start tmux: %v", err)
		}
	}

	pidStr, set, err := c.GlobalOption(engine.OptPID)
	if err != nil {
		return fail("cannot read tmux state: %v", err)
	}
	if ShouldStartEngine(pidStr, set, o.Alive) {
		pid, err := o.StartEngine(exe, o.Socket)
		if err != nil {
			return fail("cannot start the engine: %v", err)
		}
		// Record the PID now so a second launcher does not race the engine's
		// own first write.
		if err := c.SetGlobalOption(engine.OptPID, strconv.Itoa(pid)); err != nil {
			return fail("cannot record the engine: %v", err)
		}
	}

	if err := o.Exec(tmuxPath, []string{"tmux", "-L", o.Socket, "attach", "-t", engine.Session}, os.Environ()); err != nil {
		return fail("cannot attach: %v", err)
	}
	return 0
}

// ShouldStartEngine decides from the recorded @ltx_engine_pid whether a new
// engine is needed: it is when the option is missing or invalid, or when the
// recorded process is not alive.
func ShouldStartEngine(pidOpt string, set bool, alive func(pid int) bool) bool {
	if !set {
		return true
	}
	pid, err := strconv.Atoi(strings.TrimSpace(pidOpt))
	if err != nil || pid <= 0 {
		return true
	}
	return !alive(pid)
}

func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

// startEngine launches `exe engine --socket socket` detached from this
// terminal and returns its PID.
func startEngine(exe, socket string) (int, error) {
	devnull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return 0, err
	}
	defer devnull.Close()
	cmd := exec.Command(exe, "engine", "--socket", socket)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = devnull, devnull, devnull
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	// Release so the Go runtime keeps no handle; the engine is on its own.
	_ = cmd.Process.Release()
	return pid, nil
}

// CacheDir returns <os.UserCacheDir()>/learn-tmux, creating it if needed.
func CacheDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "learn-tmux")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

func writeConfig(exe, socket string) (string, error) {
	dir, err := CacheDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "tmux-"+socket+".conf")
	if err := os.WriteFile(path, []byte(RenderConfig(exe, socket)), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// RenderConfig returns the tmux config for the tutorial server. Nothing
// besides these lines differs from tmux defaults.
func RenderConfig(exe, socket string) string {
	readerCmd := popup.Command(exe, socket)
	var b strings.Builder
	b.WriteString("set -g default-terminal \"tmux-256color\"\n")
	b.WriteString("set -g status 3\n")
	b.WriteString("set -g status-left-length 20\n")
	// Closing the session you are in moves you to another one, not out of tmux.
	b.WriteString("set -g detach-on-destroy off\n")
	// Record what clients do in the options that lesson checks read; the engine
	// clears them when a step starts.
	b.WriteString("set-hook -g client-session-changed 'set -gF " + engine.OptSwitched + " \"#{client_session}\"'\n")
	b.WriteString("set-hook -g client-attached 'set -g " + engine.OptAttached + " 1'\n")
	b.WriteString("set-hook -g client-detached 'set -g " + engine.OptDetached + " 1'\n")
	b.WriteString("set -g " + engine.StatusTaskOpt + " \"Starting learn-tmux…\"\n")
	b.WriteString("set -g " + engine.StatusInfoOpt + " \"\"\n")
	b.WriteString("bind T display-popup -E -w 80% -h 80% " + tmuxQuote(readerCmd) + "\n")
	// prefix Enter continues to the next step once the current one is done, and
	// to the next lesson once the lesson is complete and one exists; otherwise
	// it only says why nothing happens.
	b.WriteString("bind Enter if -F '#{||:#{==:#{" + engine.OptDone + "},1},#{==:#{" + engine.OptNext + "},1}}' 'set -g " + engine.OptAdvance +
		" 1' 'display-message \"#{?#{==:#{" + engine.OptComplete + "},1},No more lessons yet,Finish this step first}\"'\n")
	return b.String()
}

// tmuxQuote quotes s as one double-quoted word of the tmux config language.
// display-popup does not format-expand its shell command, so `#` stays as is.
func tmuxQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`)
	return `"` + r.Replace(s) + `"`
}
