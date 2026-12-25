package launcher

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Cptnprice/learn-tmux/internal/engine"
	"github.com/Cptnprice/learn-tmux/internal/testutil"
	"github.com/Cptnprice/learn-tmux/internal/tmux"
)

func TestRenderConfig(t *testing.T) {
	got := RenderConfig("/opt/bin/learn-tmux", "sock")
	for _, want := range []string{
		`set -g default-terminal "tmux-256color"`,
		"set -g status 3\n",
		"set -g status-left-length 20\n",
		"set -g detach-on-destroy off\n",
		`set-hook -g client-session-changed 'set -gF @ltx_switched "#{client_session}"'` + "\n",
		"set-hook -g client-attached 'set -g @ltx_attached 1'\n",
		"set-hook -g client-detached 'set -g @ltx_detached 1'\n",
		`set -g status-format[1] "Starting learn-tmux…"`,
		`set -g status-format[2] ""`,
		`bind T display-popup -E -w 80% -h 80% "'/opt/bin/learn-tmux' read --socket 'sock'"`,
		`bind Enter if -F '#{||:#{==:#{@ltx_done},1},#{==:#{@ltx_next},1}}' 'set -g @ltx_advance 1' 'display-message "#{?#{==:#{@ltx_complete},1},No more lessons yet,Finish this step first}"'` + "\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("config is missing %q\n%s", want, got)
		}
	}
	if n := strings.Count(got, "\n"); n != 11 {
		t.Errorf("config has %d lines, want exactly 11 (nothing else changed from defaults):\n%s", n, got)
	}
}

func TestQuoting(t *testing.T) {
	if got := tmuxQuote(`a"b$c\d#e`); got != `"a\"b\$c\\d#e"` {
		t.Errorf("tmuxQuote = %s", got)
	}
}

// The popup binding must run the right binary even when the path has spaces,
// quotes, $ and tmux format characters.
func TestPopupBindingWithAwkwardExePath(t *testing.T) {
	testutil.RequireTmux(t)
	root := t.TempDir()
	dir := filepath.Join(root, `we ird'"$HOME #{x} #(echo) %d \n`)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "my exe")
	out := filepath.Join(root, "out.txt")
	script := "#!/bin/sh\nprintf '%s\\n' \"$0\" \"$@\" > '" + out + "'\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	inner := testutil.UniqueSocket("ltx-test-in")
	outer := testutil.UniqueSocket("ltx-test-out")
	conf := filepath.Join(root, "t.conf")
	if err := os.WriteFile(conf, []byte(RenderConfig(exe, inner)), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		testutil.KillServer(inner)
		testutil.KillServer(outer)
	})
	oc := tmux.Client{Socket: outer}
	cmd := "env -u TMUX tmux -L " + inner + " -f '" + conf + "' new-session -s " + engine.Session
	if _, err := oc.Run("-f", "/dev/null", "new-session", "-d", "-x", "100", "-y", "30", cmd); err != nil {
		t.Fatal(err)
	}
	ic := tmux.Client{Socket: inner}
	if !testutil.Eventually(5*time.Second, func() bool { return len(clients(ic)) > 0 }) {
		t.Fatal("inner client never attached")
	}
	if _, err := oc.Run("send-keys", "C-b", "T"); err != nil {
		t.Fatal(err)
	}
	var data []byte
	if !testutil.Eventually(5*time.Second, func() bool {
		data, _ = os.ReadFile(out)
		return len(data) > 0
	}) {
		t.Fatal("the popup binding did not run the binary")
	}
	want := exe + "\nread\n--socket\n" + inner + "\n"
	if string(data) != want {
		t.Fatalf("binary got %q, want %q", data, want)
	}
}

func clients(c tmux.Client) []string {
	out, err := c.Run("list-clients")
	if err != nil || out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

func TestRefusesInsideTmux(t *testing.T) {
	var stderr bytes.Buffer
	socket := testutil.UniqueSocket("ltx-test-refuse")
	code := Run(Options{
		Socket: socket,
		Stderr: &stderr,
		Getenv: func(k string) string {
			if k == "TMUX" {
				return "/tmp/tmux-1000/default,1,0"
			}
			return ""
		},
		Exec: func(string, []string, []string) error { t.Fatal("must not attach"); return nil },
	})
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if got := strings.TrimSpace(stderr.String()); got != InsideTmuxMessage {
		t.Fatalf("message = %q", got)
	}
	if (tmux.Client{Socket: socket}).HasSession(engine.Session) {
		t.Fatal("a session was created")
	}
}

func TestShouldStartEngine(t *testing.T) {
	alive := func(int) bool { return true }
	dead := func(int) bool { return false }
	cases := []struct {
		name string
		opt  string
		set  bool
		live func(int) bool
		want bool
	}{
		{"missing", "", false, alive, true},
		{"alive", "1234", true, alive, false},
		{"dead", "1234", true, dead, true},
		{"garbage", "abc", true, alive, true},
		{"zero", "0", true, alive, true},
	}
	for _, c := range cases {
		if got := ShouldStartEngine(c.opt, c.set, c.live); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestRunSessionAndEngineReuse(t *testing.T) {
	testutil.RequireTmux(t)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	socket := testutil.UniqueSocket("ltx-test-run")
	c := tmux.Client{Socket: socket}
	t.Cleanup(func() { testutil.KillServer(socket) })

	engineStarts := 0
	var execArgv []string
	alive := true
	opts := Options{
		Socket: socket,
		Exe:    "/fake/learn-tmux",
		Stderr: &bytes.Buffer{},
		Getenv: func(string) string { return "" },
		StartEngine: func(exe, sock string) (int, error) {
			engineStarts++
			if exe != "/fake/learn-tmux" || sock != socket {
				t.Errorf("StartEngine(%q, %q)", exe, sock)
			}
			return 4242, nil
		},
		Exec: func(path string, argv []string, env []string) error {
			execArgv = argv
			return nil
		},
		Alive: func(int) bool { return alive },
	}

	if code := Run(opts); code != 0 {
		t.Fatalf("first run: exit %d: %s", code, opts.Stderr.(*bytes.Buffer))
	}
	if !c.HasSession(engine.Session) {
		t.Fatal("session was not created")
	}
	if engineStarts != 1 {
		t.Fatalf("engine started %d times, want 1", engineStarts)
	}
	if v, _, _ := c.GlobalOption(engine.OptPID); v != strconv.Itoa(4242) {
		t.Fatalf("recorded engine pid = %q", v)
	}
	want := []string{"tmux", "-L", socket, "attach", "-t", engine.Session}
	if strings.Join(execArgv, " ") != strings.Join(want, " ") {
		t.Fatalf("exec argv = %v, want %v", execArgv, want)
	}
	if v, _, _ := c.GlobalOption("status"); v != "3" {
		t.Fatalf("status = %q, want 3 from the generated config", v)
	}
	if v, _, _ := c.GlobalOption(engine.StatusTaskOpt); v != "Starting learn-tmux…" {
		t.Fatalf("status-format[1] = %q", v)
	}

	// Existing session, engine alive: attach only.
	execArgv = nil
	if code := Run(opts); code != 0 {
		t.Fatalf("second run: exit %d", code)
	}
	if engineStarts != 1 {
		t.Fatalf("engine started again (%d starts) although the recorded engine is alive", engineStarts)
	}
	if execArgv == nil {
		t.Fatal("second run did not attach")
	}

	// Existing session, engine dead: a new engine is started.
	alive = false
	if code := Run(opts); code != 0 {
		t.Fatalf("third run: exit %d", code)
	}
	if engineStarts != 2 {
		t.Fatalf("engine starts = %d, want 2 after the recorded engine died", engineStarts)
	}
}
