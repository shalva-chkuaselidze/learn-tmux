package main

import (
	"errors"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/shalva-chkuaselidze/learn-tmux/internal/testutil"
)

func buildBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "learn-tmux")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

// A positional argument must be rejected with exit code 2 in every mode, and
// nothing may be started: the flag package would otherwise ignore a later
// --socket and launch on the default socket.
//
// --socket comes before the positional argument, and the cache, state and config
// directories are temporary, so that if the rejection ever breaks, the binary
// runs on the test's socket and files, never on the real tutorial's.
func TestPositionalArgumentIsRejected(t *testing.T) {
	testutil.RequireTmux(t)
	bin := buildBinary(t)
	for _, mode := range [][]string{{}, {"engine"}, {"read"}} {
		sock := testutil.UniqueSocket("ltx-test-args")
		t.Cleanup(func() { testutil.KillServer(sock) })
		args := append(append([]string{}, mode...), "--socket", sock, "extra-arg")
		cmd := exec.Command(bin, args...)
		cmd.Env = append(cmd.Environ(), "TMUX=", "XDG_CACHE_HOME="+t.TempDir(), "XDG_STATE_HOME="+t.TempDir(), "XDG_CONFIG_HOME="+t.TempDir())
		out, err := cmd.CombinedOutput()
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 2 {
			t.Errorf("%v: err = %v, want exit code 2\n%s", args, err, out)
		}
		if !strings.Contains(string(out), "unexpected argument") {
			t.Errorf("%v: output lacks the error message:\n%s", args, out)
		}
		if err := exec.Command("tmux", "-L", sock, "has-session").Run(); err == nil {
			t.Errorf("%v: a tmux server was started on socket %s", args, sock)
		}
	}
}

// Parsed in process: a binary that wrongly accepted one of the rejected lines
// would go on to read from a tmux server.
func TestReadArguments(t *testing.T) {
	for _, tc := range []struct {
		args []string
		menu bool
		code int
	}{
		{[]string{"--socket", "x"}, false, 0},
		{[]string{"--menu", "--socket", "x"}, true, 0},
		{[]string{"--socket", "x", "--menu"}, true, 0},
		{[]string{"--socket", "x", "--menu", "extra"}, false, 2},
		{[]string{"--menu", "extra", "--socket", "x"}, false, 2},
		{[]string{"--socket", "x", "--bogus"}, false, 2},
		{[]string{"--socket", "x", "--version"}, false, 2},
	} {
		socket, menu, code, ok := parseRead(tc.args)
		if code != tc.code || ok != (tc.code == 0) {
			t.Errorf("%v: code %d, ok %v; want code %d", tc.args, code, ok, tc.code)
			continue
		}
		if ok && (socket != "x" || menu != tc.menu) {
			t.Errorf("%v: socket %q, menu %v; want \"x\", %v", tc.args, socket, menu, tc.menu)
		}
	}
}

func TestVersionString(t *testing.T) {
	info := func(v string) *debug.BuildInfo {
		return &debug.BuildInfo{Main: debug.Module{Version: v}}
	}
	for _, tc := range []struct {
		name string
		info *debug.BuildInfo
		ok   bool
		want string
	}{
		{"tag", info("v0.1.0"), true, "v0.1.0"},
		{"pseudo-version", info("v0.0.0-20261228120000-35a7dd876adf+dirty"), true, "v0.0.0-20261228120000-35a7dd876adf+dirty"},
		{"empty", info(""), true, "(devel)"},
		{"no build info", nil, false, "unknown"},
	} {
		if got := versionString(tc.info, tc.ok); got != tc.want {
			t.Errorf("%s: versionString = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// --version must work where the tutorial cannot start: inside tmux and with no
// tmux on PATH. That environment also keeps the binary away from any real tmux
// server and from the user's files.
func TestVersionFlag(t *testing.T) {
	bin := buildBinary(t)
	run := func(args ...string) (stdout string, err error) {
		cmd := exec.Command(bin, args...)
		cmd.Env = []string{"TMUX=/nonexistent/ltx-test,1,0", "PATH=" + t.TempDir(), "HOME=" + t.TempDir()}
		out, err := cmd.Output()
		return string(out), err
	}
	for _, args := range [][]string{
		{"--version"},
		{"--socket", testutil.UniqueSocket("ltx-test-version"), "--version"},
	} {
		out, err := run(args...)
		if err != nil {
			t.Errorf("%v: %v, want exit code 0", args, err)
		}
		if !strings.HasPrefix(out, "learn-tmux ") {
			t.Errorf("%v: stdout = %q, want it to start with %q", args, out, "learn-tmux ")
		}
	}

	out, err := run("--version", "extra")
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 2 {
		t.Errorf("--version extra: err = %v, want exit code 2", err)
	}
	if out != "" {
		t.Errorf("--version extra: stdout = %q, want nothing", out)
	}
}
