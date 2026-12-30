# Curriculum

Status: agreed (2026-12-15). The order is the teaching order; each lesson is one TOML file of 4–10 checked steps.
"conf" marks a lesson that adds lines to the learner's config (see "Your config" below).

## Lesson 0 — Tour (skippable)
The current demo: split, split, zoom, unzoom. Shows how the tutorial works: status-line task, popup, ✓, countdown, prefix Enter.

## Part 1 — Fundamentals (default keys, no config)

1. **Prefix, help, command prompt.** `prefix ?` (list keys, quit with q), `prefix :` (type a command, e.g. `display-message hi`), `prefix t` (clock), what "prefix" means when other docs say `C-b`.
2. **Panes I: create and move.** `%`, `"`, arrows, `o`, `;` (last pane), `q` (pane numbers, pick one), close with `exit` and `prefix x`.
3. **Panes II: arrange.** Zoom `z` is taught in the tour and recapped in the intro, not a step. Resize `C-arrow` / `M-arrow` (repeatable keys), layouts `Space` and `M-1..5`, swap `{` `}`, `!` (break pane into window).
4. **Windows.** `c`, `,` rename, `n` / `p` / `0-9` / `l`, `w` tree chooser, `&` close, `f` find; `move-window`, `swap-window` via `:`.
5. **Sessions and the server.** Server → sessions → windows → panes. `$` rename, `s` chooser, `(` `)`, `:new -s work`, `kill-session`. Detach `d`, then reattach by running learn-tmux again (the engine sees the client leave and return).
6. **Copy mode.** `prefix [`, move, search `/` and `?` (vi) or `C-s` (emacs), select, copy, `prefix ]` paste, `=` buffers, scroll history with the mouse off. Starts with default (emacs) keys; vi keys come in Part 2.
7. **tmux from the shell.** `tmux ls`, `tmux new -s`, `tmux a -t`, `tmux kill-server`; targets `-t session:window.pane`; `send-keys`; `display-message -p '#{pane_current_path}'`. Done against a practice socket so the learner's real server is never touched.

## Part 2 — Your config (conf)

8. **Config basics.** Where the file lives, `source-file`, `show-options -g`, `set -g` vs `-w` vs `-s`, comments. conf: a reload binding (`bind r source-file … \; display "reloaded"`).
9. **Quality-of-life options.** conf: `mouse on`, `base-index 1` + `pane-base-index 1`, `renumber-windows on`, `history-limit`, `escape-time 10` (why vim users care), `focus-events on`.
10. **Key bindings.** `bind`, `unbind`, `-n` (no prefix), `-r` (repeat), key tables, `list-keys`. conf: splits that keep the current directory (`-c "#{pane_current_path}"`), optional vim-style `h j k l` pane moves, optional prefix change (`C-a` / `C-Space`), each one the learner opts into.
11. **Copy mode, configured.** conf: `mode-keys vi`, `v` / `y` in `copy-mode-vi`, copy to the system clipboard (`set-clipboard on` / OSC 52; `xclip`/`wl-copy` fallback).
12. **Colors and terminal.** `default-terminal`, true color (`terminal-features ...:RGB`), checking with a test command; why things look wrong inside vim/neovim.
13. **Status line.** `status-left` / `status-right`, `window-status-format` / `-current-format`, styles (`fg`, `bg`, `bold`), a few `#{}` variables. conf: the learner's own status line.

## Part 3 — Advanced

14. **Formats and conditionals.** `#{?cond,a,b}`, `#{==:…}`, `#{P:…}` loops, `display -p` to test them.
15. **Scripting a workspace.** `new-session -d`, `split-window`, `send-keys`, `select-layout`; a shell script that opens "my project" layout; `has-session` guard.
16. **Moving things around.** `join-pane`, `move-pane`, `link-window`, `swap-pane -s/-t`, `synchronize-panes`.
17. **Hooks, popups, menus.** `set-hook` (e.g. `after-new-window`), `display-popup` (e.g. a git status popup), `display-menu`. conf: one popup binding the learner picks.
18. **Multiple clients and sharing.** Two clients on one session, session groups (`new -t`), `aggressive-resize`, read-only attach.
19. **Remote and nested.** tmux over ssh, nested tmux and sending the prefix through (`send-prefix`), why a different prefix on the remote helps.
20. **Plugins and persistence (optional).** TPM, tmux-resurrect / continuum: what they do; set up only if the learner wants.

## Your config (conf lessons)
- The learner edits a practice file: `~/.config/learn-tmux/tmux.conf`. It persists across runs, and the tutorial server loads it after its own config whenever the tutorial session runs, so changes take effect there; the engine checks both the file text and the live option values.
- The learner's real config is never written without asking. At the end of Part 2 (and from a menu command later), the tutorial offers to install the result: copy to `~/.config/tmux/tmux.conf` (you have no tmux config today, so nothing is overwritten); if one exists later, it backs it up first.
- Every conf lesson shows the diff it expects, so the learner types it themselves; a "show solution" fills it in for those who just want the result.

## Not covered
Building tmux from source, tmux internals, Windows/WSL quirks, tmux ≤ 3.1 differences.

## Decisions
1. Config: the practice file above, persistent, loaded in the tutorial session. Installing it as the real config is offered at the end of Part 2.
2. Prefix: the learner changes it in lesson 10. Lesson texts keep saying `prefix (Ctrl+b)` for now; showing the learner's actual prefix is deferred (fine while the user is the only learner).
3. Keys: the tutorial's config pins `mode-keys emacs` and `status-keys emacs`, so `EDITOR` or `VISUAL` can't change the keys the lessons teach. In Part 2 the practice config, loaded after it, overrides them.

Feasibility notes (to verify in the plan that builds each lesson, not yet probed): loading the practice config after the tutorial's own. Detach and reattach (lesson 5), and copies and pastes (lesson 6), are detected by tmux hooks that write marks, which the engine clears when each step starts.
