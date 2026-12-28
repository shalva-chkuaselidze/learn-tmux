// Package testutil has helpers for tests that need a real tmux server.
package testutil

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/shalva-chkuaselidze/learn-tmux/internal/tmux"
)

// RequireTmux skips the test when tmux is not on PATH.
func RequireTmux(t testing.TB) {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not on PATH; skipping")
	}
}

// UniqueSocket returns a socket name that no other test uses.
func UniqueSocket(prefix string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return prefix + "-" + hex.EncodeToString(b)
}

// StartServer starts an isolated detached tmux server with one session on a
// unique socket and kills it when the test ends. Extra args are passed to
// new-session after the fixed ones (for example "-x", "100").
func StartServer(t testing.TB, session string, extra ...string) tmux.Client {
	t.Helper()
	RequireTmux(t)
	c := tmux.Client{Socket: UniqueSocket("ltx-test")}
	t.Cleanup(func() { KillServer(c.Socket) })
	args := append([]string{"-f", "/dev/null", "new-session", "-d", "-s", session}, extra...)
	if _, err := c.Run(args...); err != nil {
		t.Fatalf("start tmux server: %v", err)
	}
	return c
}

// Eventually polls cond every 50 ms until it returns true or timeout passes.
// It reports whether cond became true.
func Eventually(timeout time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// KillServer stops the tmux server on socket (if any) and removes its socket
// file, which tmux leaves behind after kill-server.
func KillServer(socket string) {
	_ = exec.Command("tmux", "-L", socket, "kill-server").Run()
	dir := os.Getenv("TMUX_TMPDIR")
	if dir == "" {
		dir = "/tmp"
	}
	_ = os.Remove(filepath.Join(dir, fmt.Sprintf("tmux-%d", os.Getuid()), socket))
}
