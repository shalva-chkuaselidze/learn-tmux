package launcher

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/shalva-chkuaselidze/learn-tmux/internal/engine"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/popup"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/tmux"
)

const DefaultSocket = "learn-tmux"

// MinMajor and MinMinor are the oldest supported tmux version (display-popup).
const (
	MinMajor = 3
	MinMinor = 2
)

const serverExitTimeout = 5 * time.Second

const InsideTmuxMessage = "learn-tmux starts its own tmux; run it from a terminal that is not inside tmux."

// Zero values select the real behavior; the function fields exist so tests can
// run the launcher without replacing the process or starting a real engine.
type Options struct {
	Socket string
	// Exe is the path of the learn-tmux binary; default os.Executable().
	Exe string
	// Build identifies the binary; default BuildID(Exe). A running server that
	// another build started is restarted. Empty (no ID) skips that.
	Build       string
	Stderr      io.Writer
	Getenv      func(string) string
	StartEngine func(exe, socket string) (int, error)
	// Exec replaces the process (syscall.Exec). It only returns on failure.
	Exec  func(path string, argv []string, env []string) error
	Alive func(pid int) bool
}

// Run returns the process exit code; on success it does not return because the
// process is replaced by `tmux attach`.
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

	if o.Build == "" {
		// On error Build stays empty: there is nothing to compare or stamp.
		o.Build, _ = BuildID(exe)
	}

	// Only the folder: the file is the learner's to write.
	configPath, err := PracticeConfigPath()
	if err != nil {
		return fail("cannot find the practice config: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		return fail("cannot create the practice config folder: %v", err)
	}

	c := tmux.Client{Socket: o.Socket}
	running := c.HasSession(engine.Session)
	if running {
		// A server reads its config only when it starts, so one from another
		// build is restarted; the new engine resumes at the saved step.
		stamp, set, err := c.GlobalOption(engine.OptBuild)
		if err != nil {
			return fail("cannot read tmux state: %v", err)
		}
		if ShouldRestart(stamp, set, o.Build) {
			if err := stopServer(c); err != nil {
				return fail("cannot restart the tutorial server for the new version: %v", err)
			}
			running = false
		}
	}
	if !running {
		conf, err := writeConfig(exe, o.Socket, configPath, o.Build)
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

// BuildID returns an ID of the binary at exe. Any change to the code or the
// lessons changes it.
func BuildID(exe string) (string, error) {
	f, err := os.Open(exe)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil))[:16], nil
}

// With no build ID there is nothing to compare, and the server is kept.
func ShouldRestart(stamp string, set bool, build string) bool {
	if build == "" {
		return false
	}
	return !set || stamp != build
}

// A server that is shutting down stays until its clients have left and drops new
// connections meanwhile, so a new one cannot be started before it is gone.
func stopServer(c tmux.Client) error {
	out, err := c.Run("display-message", "-p", "#{pid}")
	if tmux.ServerGone(err) {
		return nil
	}
	if err != nil {
		return err
	}
	pid, err := strconv.Atoi(out)
	if err != nil || pid <= 0 {
		return fmt.Errorf("unexpected server PID %q", out)
	}
	if _, err := c.Run("kill-server"); err != nil && !tmux.ServerGone(err) {
		return err
	}
	deadline := time.Now().Add(serverExitTimeout)
	for processAlive(pid) {
		if time.Now().After(deadline) {
			return fmt.Errorf("the old server (PID %d) did not exit. Another terminal attached to the tutorial may be stuck; close it and start learn-tmux again", pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil
}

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

// PracticeConfigPath is the config file that the learner writes in the lessons:
// $XDG_CONFIG_HOME/learn-tmux/tmux.conf, or ~/.config/learn-tmux/tmux.conf when
// XDG_CONFIG_HOME is unset or not an absolute path. Not os.UserConfigDir, so
// that the path in the lesson texts holds on macOS too.
func PracticeConfigPath() (string, error) {
	base := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "learn-tmux", "tmux.conf"), nil
}

func writeConfig(exe, socket, configPath, build string) (string, error) {
	dir, err := CacheDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "tmux-"+socket+".conf")
	if err := os.WriteFile(path, []byte(RenderConfig(exe, socket, configPath, build)), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// Nothing besides these lines, and the practice config at configPath that they
// load, differs from tmux defaults. build is the launcher's build ID, or empty
// when it has none.
//
// The order matters: the practice config overrides what is set before it, and
// what the tutorial cannot work without comes after it.
func RenderConfig(exe, socket, configPath, build string) string {
	readerCmd := popup.Command(exe, socket)
	var b strings.Builder
	b.WriteString("set -g default-terminal \"tmux-256color\"\n")
	b.WriteString("set -g status-left-length 20\n")
	// The keys the lessons teach, also when EDITOR or VISUAL contains vi, which
	// would make tmux pick vi keys.
	b.WriteString("set -g mode-keys emacs\n")
	b.WriteString("set -g status-keys emacs\n")
	b.WriteString("set -g " + engine.OptConfig + " " + tmuxQuote(configPath) + "\n")
	// -q: there is no file until the learner writes one. source-file takes the
	// path as a glob pattern, so a home directory with glob characters in its
	// name would not load.
	b.WriteString("source-file -q " + tmuxQuote(configPath) + "\n")
	b.WriteString("set -g status 3\n")
	// Closing the session you are in moves you to another one, not out of tmux.
	b.WriteString("set -g detach-on-destroy off\n")
	// Record what clients do, and copies and pastes, in the options that lesson
	// checks read; the engine clears them when a step starts.
	b.WriteString("set-hook -g client-session-changed 'set -gF " + engine.OptSwitched + " \"#{client_session}\"'\n")
	b.WriteString("set-hook -g client-attached 'set -g " + engine.OptAttached + " 1'\n")
	b.WriteString("set-hook -g client-detached 'set -g " + engine.OptDetached + " 1'\n")
	// No tmux format shows paste buffers, so a copy is seen as the copy-* command
	// that send-keys -X ran, which is what every copy-mode key does.
	b.WriteString("set-hook -g after-send-keys 'if -F \"#{&&:#{hook_flag_X},#{m:copy-*,#{hook_argument_0}}}\" \"set -gF " +
		engine.OptCopied + " \\\"#{hook_argument_0}\\\"\"'\n")
	b.WriteString("set-hook -g after-paste-buffer 'set -gF " + engine.OptPasted + " \"#{?hook_flag_b,named,top}\"'\n")
	// The engine reads its @ltx options with show, and evaluates checks with
	// display -p, on every tick: neither may overwrite what the learner did.
	b.WriteString("set-hook -g after-show-options 'if -F \"#{?#{m:*@ltx_*,#{hook_arguments}},0,1}\" \"set -gF " +
		engine.OptShown + " \\\"#{hook_arguments}\\\"\"'\n")
	b.WriteString("set-hook -g after-display-message 'if -F \"#{?hook_flag_p,0,1}\" \"set -gF " +
		engine.OptDisplayed + " \\\"#{hook_argument_0}\\\"\"'\n")
	b.WriteString("set -g " + engine.StatusTaskOpt + " \"Starting learn-tmux…\"\n")
	b.WriteString("set -g " + engine.StatusInfoOpt + " \"\"\n")
	// No engine yet. An engine of an earlier server on this socket must not
	// adopt this one: it sees a PID that is not its own and exits.
	b.WriteString("set -g " + engine.OptPID + " 0\n")
	if build != "" {
		b.WriteString("set -g " + engine.OptBuild + " " + tmuxQuote(build) + "\n")
	}
	b.WriteString("bind T display-popup -E -w 80% -h 80% " + tmuxQuote(readerCmd) + "\n")
	b.WriteString("bind A display-popup -E -w 80% -h 80% " + tmuxQuote(popup.MenuCommand(exe, socket)) + "\n")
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
