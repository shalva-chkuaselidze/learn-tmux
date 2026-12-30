package launcher

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/shalva-chkuaselidze/learn-tmux/internal/engine"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/lesson"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/testutil"
	"github.com/shalva-chkuaselidze/learn-tmux/internal/tmux"
	"github.com/shalva-chkuaselidze/learn-tmux/lessons"
)

func TestRenderConfig(t *testing.T) {
	got := RenderConfig("/opt/bin/learn-tmux", "sock", "0123456789abcdef")
	for _, want := range []string{
		`set -g default-terminal "tmux-256color"`,
		"set -g status 3\n",
		"set -g status-left-length 20\n",
		"set -g detach-on-destroy off\n",
		"set -g mode-keys emacs\n",
		"set -g status-keys emacs\n",
		`set-hook -g client-session-changed 'set -gF @ltx_switched "#{client_session}"'` + "\n",
		"set-hook -g client-attached 'set -g @ltx_attached 1'\n",
		"set-hook -g client-detached 'set -g @ltx_detached 1'\n",
		`set-hook -g after-send-keys 'if -F "#{&&:#{hook_flag_X},#{m:copy-*,#{hook_argument_0}}}" "set -gF @ltx_copied \"#{hook_argument_0}\""'` + "\n",
		`set-hook -g after-paste-buffer 'set -gF @ltx_pasted "#{?hook_flag_b,named,top}"'` + "\n",
		`set -g status-format[1] "Starting learn-tmux…"`,
		`set -g status-format[2] ""`,
		"set -g @ltx_engine_pid 0\n",
		`set -g @ltx_build "0123456789abcdef"` + "\n",
		`bind T display-popup -E -w 80% -h 80% "'/opt/bin/learn-tmux' read --socket 'sock'"`,
		`bind A display-popup -E -w 80% -h 80% "'/opt/bin/learn-tmux' read --socket 'sock' --menu"` + "\n",
		`bind Enter if -F '#{||:#{==:#{@ltx_done},1},#{==:#{@ltx_next},1}}' 'set -g @ltx_advance 1' 'display-message "#{?#{==:#{@ltx_complete},1},No more lessons yet,Finish this step first}"'` + "\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("config is missing %q\n%s", want, got)
		}
	}
	if n := strings.Count(got, "\n"); n != 18 {
		t.Errorf("config has %d lines, want exactly 18 (nothing else changed from defaults):\n%s", n, got)
	}

	got = RenderConfig("/opt/bin/learn-tmux", "sock", "")
	if strings.Contains(got, engine.OptBuild) {
		t.Errorf("config has a build stamp although there is no build ID:\n%s", got)
	}
	if n := strings.Count(got, "\n"); n != 17 {
		t.Errorf("config without a build ID has %d lines, want exactly 17:\n%s", n, got)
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
	if err := os.WriteFile(conf, []byte(RenderConfig(exe, inner, "a")), 0o644); err != nil {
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

	alive = false
	if code := Run(opts); code != 0 {
		t.Fatalf("third run: exit %d", code)
	}
	if engineStarts != 2 {
		t.Fatalf("engine starts = %d, want 2 after the recorded engine died", engineStarts)
	}
}

func TestShouldRestart(t *testing.T) {
	cases := []struct {
		name  string
		stamp string
		set   bool
		build string
		want  bool
	}{
		{"no build ID, no stamp", "", false, "", false},
		{"no build ID, stamped", "a", true, "", false},
		{"no stamp", "", false, "a", true},
		{"different", "a", true, "b", true},
		{"equal", "a", true, "a", false},
	}
	for _, c := range cases {
		if got := ShouldRestart(c.stamp, c.set, c.build); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestBuildID(t *testing.T) {
	dir := t.TempDir()
	id := func(name, content string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
		got, err := BuildID(path)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	a := id("a", "binary")
	if len(a) != 16 {
		t.Errorf("BuildID = %q, want 16 hex digits", a)
	}
	if got := id("same", "binary"); got != a {
		t.Errorf("same bytes gave %q and %q", a, got)
	}
	if got := id("other", "binarY"); got == a {
		t.Errorf("different bytes both gave %q", a)
	}
	if got, err := BuildID(filepath.Join(dir, "missing")); err == nil || got != "" {
		t.Errorf("missing file: %q, %v; want an error", got, err)
	}
}

type restartFixture struct {
	t      *testing.T
	c      tmux.Client
	opts   Options
	starts int
}

func newRestartFixture(t *testing.T) *restartFixture {
	t.Helper()
	testutil.RequireTmux(t)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	socket := testutil.UniqueSocket("ltx-test-build")
	t.Cleanup(func() { testutil.KillServer(socket) })
	f := &restartFixture{t: t, c: tmux.Client{Socket: socket}}
	f.opts = Options{
		Socket: socket,
		Exe:    "/fake/learn-tmux",
		Build:  "a",
		Getenv: func(string) string { return "" },
		StartEngine: func(string, string) (int, error) {
			f.starts++
			return 4242, nil
		},
		Exec:  func(string, []string, []string) error { return nil },
		Alive: func(int) bool { return true },
	}
	return f
}

// launch runs the launcher as the given build and returns the server's PID.
func (f *restartFixture) launch(build string) string {
	f.t.Helper()
	var stderr bytes.Buffer
	f.opts.Build, f.opts.Stderr = build, &stderr
	if code := Run(f.opts); code != 0 {
		f.t.Fatalf("run of build %q: exit %d: %s", build, code, &stderr)
	}
	pid, err := f.c.Display(engine.Session+":", "#{pid}")
	if err != nil {
		f.t.Fatal(err)
	}
	if v, _, _ := f.c.GlobalOption(engine.OptBuild); v != build {
		f.t.Fatalf("@ltx_build = %q, want %q", v, build)
	}
	return pid
}

func TestRunRestartsOnNewBuild(t *testing.T) {
	f := newRestartFixture(t)

	first := f.launch("a")
	if f.starts != 1 {
		t.Fatalf("engine starts = %d, want 1", f.starts)
	}

	if pid := f.launch("a"); pid != first {
		t.Fatalf("the same build restarted the server: PID %s, was %s", pid, first)
	}
	if f.starts != 1 {
		t.Fatalf("the same build started the engine again (%d starts)", f.starts)
	}

	// The recorded engine, although alive, belonged to the old server.
	if pid := f.launch("b"); pid == first {
		t.Fatalf("a new build kept the server (PID %s)", pid)
	}
	if f.starts != 2 {
		t.Fatalf("engine starts = %d, want 2 after the restart", f.starts)
	}

	// A server from a build that did not stamp it restarts too.
	testutil.KillServer(f.c.Socket)
	if _, err := f.c.Run("-f", "/dev/null", "new-session", "-d", "-s", engine.Session); err != nil {
		t.Fatal(err)
	}
	if err := f.c.SetGlobalOption(engine.OptPID, "4242"); err != nil {
		t.Fatal(err)
	}
	unstamped, err := f.c.Display(engine.Session+":", "#{pid}")
	if err != nil {
		t.Fatal(err)
	}
	if pid := f.launch("b"); pid == unstamped {
		t.Fatalf("a server without a stamp was kept (PID %s)", pid)
	}
	if f.starts != 3 {
		t.Fatalf("engine starts = %d, want 3 after the restart", f.starts)
	}
}

// Another terminal attached to the old server delays its exit, and until then
// it drops new connections. The new server is started only once it is gone.
func TestRunRestartWaitsForTheOldServer(t *testing.T) {
	f := newRestartFixture(t)
	first := f.launch("a")

	outer := tmux.Client{Socket: testutil.UniqueSocket("ltx-test-build-out")}
	t.Cleanup(func() { testutil.KillServer(outer.Socket) })
	// "; true" keeps the shell as the client's parent: tmux itself resumes a
	// stopped child of its own at once.
	attach := "env -u TMUX tmux -L " + f.c.Socket + " attach -t " + engine.Session + "; true"
	if _, err := outer.Run("-f", "/dev/null", "new-session", "-d", attach); err != nil {
		t.Fatal(err)
	}
	if !testutil.Eventually(5*time.Second, func() bool { return len(clients(f.c)) > 0 }) {
		t.Fatal("the client never attached")
	}
	out, err := f.c.Run("list-clients", "-F", "#{client_pid}")
	if err != nil {
		t.Fatal(err)
	}
	client, err := strconv.Atoi(out)
	if err != nil {
		t.Fatal(err)
	}

	// A stopped client cannot leave, so the old server lingers until it runs
	// again.
	if err := syscall.Kill(client, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	resume := time.AfterFunc(500*time.Millisecond, func() { _ = syscall.Kill(client, syscall.SIGCONT) })
	t.Cleanup(func() {
		if resume.Stop() {
			_ = syscall.Kill(client, syscall.SIGCONT)
		}
	})

	start := time.Now()
	if pid := f.launch("b"); pid == first {
		t.Fatalf("a new build kept the server (PID %s)", pid)
	}
	if waited := time.Since(start); waited < 400*time.Millisecond {
		t.Fatalf("the launch took %v; the old server did not linger, so nothing was tested", waited)
	}
}

// An engine of an earlier server exits on its first tick against a new one
// instead of adopting it.
func TestConfigRetiresAnEarlierEngine(t *testing.T) {
	testutil.RequireTmux(t)
	ls, err := lesson.LoadAll(lessons.FS)
	if err != nil {
		t.Fatal(err)
	}
	socket := testutil.UniqueSocket("ltx-test-retire")
	t.Cleanup(func() { testutil.KillServer(socket) })
	conf := filepath.Join(t.TempDir(), "t.conf")
	if err := os.WriteFile(conf, []byte(RenderConfig("/fake/learn-tmux", socket, "a")), 0o644); err != nil {
		t.Fatal(err)
	}
	c := tmux.Client{Socket: socket}
	start := func() {
		t.Helper()
		if _, err := c.Run("-f", conf, "new-session", "-d", "-s", engine.Session); err != nil {
			t.Fatal(err)
		}
	}

	start()
	e := engine.New(c, ls)
	if err := e.Tick(); err != nil {
		t.Fatal(err)
	}
	testutil.KillServer(socket)
	start()
	if err := e.Tick(); !errors.Is(err, engine.ErrReplaced) {
		t.Fatalf("tick against the new server: %v, want %v", err, engine.ErrReplaced)
	}
}

// The pinned keys and the copy and paste marks, on a server that loaded the
// config the way the tutorial's does.
func TestConfigHooksAndKeys(t *testing.T) {
	testutil.RequireTmux(t)
	// With either of these naming vi, tmux would pick vi keys by itself.
	t.Setenv("EDITOR", "vim")
	t.Setenv("VISUAL", "vim")
	socket := testutil.UniqueSocket("ltx-test-keys")
	t.Cleanup(func() { testutil.KillServer(socket) })
	conf := filepath.Join(t.TempDir(), "t.conf")
	if err := os.WriteFile(conf, []byte(RenderConfig("/fake/learn-tmux", socket, "a")), 0o644); err != nil {
		t.Fatal(err)
	}
	c := tmux.Client{Socket: socket}
	run := func(args ...string) string {
		t.Helper()
		out, err := c.Run(args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	mark := func(name, want, when string) {
		t.Helper()
		got, _, err := c.GlobalOption(name)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s: %s = %q, want %q", when, name, got, want)
		}
	}
	run("-f", conf, "new-session", "-d", "-s", engine.Session)

	// list-keys prints the flags of display-popup in an order of its own.
	menuKey := run("list-keys", "-T", "prefix", "A")
	wantCmd := ` "'/fake/learn-tmux' read --socket '` + socket + `' --menu"`
	if !strings.HasPrefix(menuKey, "bind-key -T prefix A display-popup -E ") || !strings.HasSuffix(menuKey, wantCmd) {
		t.Errorf("prefix A is bound to %q, want a popup running %s", menuKey, wantCmd)
	}

	for _, args := range [][]string{{"show-options", "-gwv", "mode-keys"}, {"show-options", "-gv", "status-keys"}} {
		if got := run(args...); got != "emacs" {
			t.Errorf("%s = %q, want emacs", args[len(args)-1], got)
		}
	}

	target := engine.Session + ":"
	run("copy-mode", "-t", target)
	run("send-keys", "-t", target, "-X", "cursor-up")
	mark(engine.OptCopied, "", "after moving the cursor")
	run("send-keys", "-t", target, "-X", "copy-pipe-and-cancel")
	mark(engine.OptCopied, "copy-pipe-and-cancel", "after a copy")

	mark(engine.OptPasted, "", "before any paste")
	run("set-buffer", "x")
	run("paste-buffer", "-t", target)
	mark(engine.OptPasted, "top", "after paste-buffer")
	name := run("list-buffers", "-F", "#{buffer_name}")
	run("paste-buffer", "-t", target, "-b", name)
	mark(engine.OptPasted, "named", "after paste-buffer -b")
}
