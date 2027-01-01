# learn-tmux

[![CI](https://github.com/shalva-chkuaselidze/learn-tmux/actions/workflows/ci.yml/badge.svg?branch=master)](https://github.com/shalva-chkuaselidze/learn-tmux/actions/workflows/ci.yml)

An interactive tmux tutorial that runs inside real tmux. Each lesson gives you
one task at a time in the status line, checks what you actually did, and moves
on when you've done it. Fundamentals come first, advanced topics later.

It's early: a short tour and lessons 1–7 are ready, out of about 20 planned (see
[docs/curriculum.md](docs/curriculum.md)).

## Install

```
go install github.com/shalva-chkuaselidze/learn-tmux/cmd/learn-tmux@latest
```

This puts `learn-tmux` in `$(go env GOPATH)/bin` (usually `~/go/bin`), which
needs to be on your `PATH`.

Requirements:
- Go 1.21 or newer. It downloads the Go toolchain version this module needs by
  itself.
- tmux 3.2 or newer. The lessons were developed and tested on tmux 3.4.
- Linux. macOS should work but is untested. A few steps use `Alt` keys there,
  so set your terminal to send Option as Meta, or use the fallback each step's
  text gives.

## Use

Run `learn-tmux` from a terminal that isn't already inside tmux.

- The status line shows the current task. When it's done, the next one follows
  after a short countdown, or straight away with `prefix (Ctrl+b)`, then
  `Enter`.
- `prefix (Ctrl+b)`, then `T` opens the lesson, with what each step teaches.
  Press `m` there for a menu to restart a step, go to any lesson or start over.
  `prefix (Ctrl+b)`, then `A` (`Shift+a`), opens that menu directly.
- Leave with `prefix (Ctrl+b)`, then `d`. Run `learn-tmux` again to carry on
  where you left off.

The tutorial runs its own tmux server with the default keys, so it never
touches your own tmux sessions or config. Progress is saved in
`~/.local/state/learn-tmux/` (or `$XDG_STATE_HOME/learn-tmux/`).

From lesson 7 on, you write a practice config, `~/.config/learn-tmux/tmux.conf`
(or `$XDG_CONFIG_HOME/learn-tmux/tmux.conf`). Only the tutorial loads it, after
its own settings, and it never edits or deletes the file.

`learn-tmux --version` shows the installed version.

## Lessons

- Tour: how this tutorial works
- 1: Prefix, help and the command prompt
- 2: Create and move between panes
- 3: Resize and arrange panes
- 4: Windows
- 5: Sessions and the server
- 6: Copy mode
- 7: Config basics

## Update

Run the `go install` command again. The next start of `learn-tmux` restarts the
tutorial with the new version, and you keep your place.

## License

MIT, see [LICENSE](LICENSE).
