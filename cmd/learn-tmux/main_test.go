package main

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shalva-chkuaselidze/learn-tmux/internal/testutil"
)

// A positional argument must be rejected with exit code 2 in every mode, and
// nothing may be started: the flag package would otherwise ignore a later
// --socket and launch on the default socket.
func TestPositionalArgumentIsRejected(t *testing.T) {
	testutil.RequireTmux(t)
	bin := filepath.Join(t.TempDir(), "learn-tmux")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	for _, mode := range [][]string{{}, {"engine"}, {"read"}} {
		sock := testutil.UniqueSocket("ltx-test-args")
		t.Cleanup(func() { testutil.KillServer(sock) })
		args := append(append([]string{}, mode...), "extra-arg", "--socket", sock)
		cmd := exec.Command(bin, args...)
		cmd.Env = append(cmd.Environ(), "TMUX=", "XDG_CACHE_HOME="+t.TempDir())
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
