package tmux_test

import (
	"strings"
	"testing"

	"github.com/shalva-chkuaselidze/learn-tmux/internal/testutil"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/tmux"
)

func TestParseVersion(t *testing.T) {
	cases := []struct {
		in         string
		major, min int
	}{
		{"tmux 3.4", 3, 4},
		{"tmux 3.3a", 3, 3},
		{"tmux next-3.5", 3, 5},
		{"tmux 2.9", 2, 9},
		{"3.2", 3, 2},
	}
	for _, c := range cases {
		ma, mi, err := tmux.ParseVersion(c.in)
		if err != nil || ma != c.major || mi != c.min {
			t.Errorf("%q: got %d.%d err=%v, want %d.%d", c.in, ma, mi, err, c.major, c.min)
		}
	}
	if _, _, err := tmux.ParseVersion("garbage"); err == nil {
		t.Error("want error for garbage")
	}
}

func TestVersionRealTmux(t *testing.T) {
	testutil.RequireTmux(t)
	ma, _, err := tmux.Version()
	if err != nil || ma < 1 {
		t.Fatalf("Version() = %d, %v", ma, err)
	}
}

func TestClient(t *testing.T) {
	c := testutil.StartServer(t, "s1")
	if !c.HasSession("s1") {
		t.Fatal("HasSession(s1) = false")
	}
	if c.HasSession("s") || c.HasSession("nope") {
		t.Fatal("HasSession must match exactly")
	}

	if _, ok, err := c.GlobalOption("@ltx_x"); err != nil || ok {
		t.Fatalf("unset option: ok=%v err=%v", ok, err)
	}
	if err := c.SetGlobalOption("@ltx_x", "hello world"); err != nil {
		t.Fatal(err)
	}
	v, ok, err := c.GlobalOption("@ltx_x")
	if err != nil || !ok || v != "hello world" {
		t.Fatalf("GlobalOption = %q, %v, %v", v, ok, err)
	}

	out, err := c.Display("s1:", "#{session_name}-#{window_panes}")
	if err != nil || out != "s1-1" {
		t.Fatalf("Display = %q, %v", out, err)
	}

	_, err = c.Run("no-such-command")
	if err == nil || !strings.Contains(err.Error(), "unknown command") {
		t.Fatalf("want stderr in error, got %v", err)
	}
}

func TestServerGone(t *testing.T) {
	testutil.RequireTmux(t)
	c := tmux.Client{Socket: testutil.UniqueSocket("ltx-test-none")}
	_, err := c.Run("list-sessions")
	if err == nil {
		t.Fatal("want error with no server")
	}
	if !tmux.ServerGone(err) {
		t.Fatalf("ServerGone(%v) = false", err)
	}
	if tmux.ServerGone(nil) {
		t.Fatal("ServerGone(nil) = true")
	}
}
