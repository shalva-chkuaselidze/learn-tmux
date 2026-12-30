package popup

import "testing"

func TestShellQuote(t *testing.T) {
	if got := ShellQuote(`a'b c`); got != `'a'\''b c'` {
		t.Errorf("ShellQuote = %s", got)
	}
}

func TestCommand(t *testing.T) {
	if got := Command("/opt/my bin/learn-tmux", "sock"); got != `'/opt/my bin/learn-tmux' read --socket 'sock'` {
		t.Errorf("Command = %s", got)
	}
}

func TestMenuCommand(t *testing.T) {
	want := `'/opt/it'\''s here/learn-tmux' read --socket 'sock' --menu`
	if got := MenuCommand("/opt/it's here/learn-tmux", "sock"); got != want {
		t.Errorf("MenuCommand = %s, want %s", got, want)
	}
}
