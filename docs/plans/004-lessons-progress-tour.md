# 004: Multiple lessons, saved progress, skippable tour, lesson 1

Status: done
Created: 2026-12-15
Base: 9cd4cf1145bf898a61672478d2fd12e3eca165bc

## Goal
- The tutorial runs a sequence of lessons: the tour (lesson 0), then lesson 1. After a lesson is complete, `prefix (Ctrl+b) Enter` starts the next one.
- The tour can be skipped with `s` in its popup.
- Progress survives the tmux server ending (kill-server, reboot): the next run resumes at the start of the current lesson.
- Lesson 1 from `docs/curriculum.md` exists: prefix, help (`prefix ?`), clock (`prefix t`) and the command prompt (`prefix :`).

## Assumptions
- **Moving to the next lesson is manual.** After the last step, the existing 30 s countdown leads to the "lesson complete" state. That state waits for `prefix (Ctrl+b) Enter`, or Enter in the popup. There's no automatic jump to the next lesson.
- **Each new lesson starts in a fresh session state.** When the engine moves to another lesson (next or skip), it runs `new-window -t learn-tmux:` and then `kill-window -a -t learn-tmux:`. That leaves one window with one pane: no zoom, no mode. Lesson checks may assume this start. The tour intro says so. A new server is already in that state, so it isn't reset again.
- **Resume granularity is the lesson.** While the tmux server lives, the engine resumes exactly as today: lesson, step and done, from the tmux options. On a new server it resumes at step 1 of the saved lesson, because later steps' checks depend on the session state built by the earlier steps. A lesson saved as complete resumes as complete.
- **Only lessons marked `skippable = true` can be skipped,** and only the tour has the flag. Going back to a skipped lesson needs the lesson menu, which is planned later.
- **The progress file** is `$XDG_STATE_HOME/learn-tmux/progress-<socket>.json`. When `XDG_STATE_HOME` is unset or not absolute, it is `~/.local/state/learn-tmux/progress-<socket>.json`. The file is per socket, so tests with unique sockets never touch the learner's progress. Content: `{"lesson":"<id>","complete":<bool>}`.
- **A missing progress file means a first run.** An unreadable or invalid file is logged, and the run starts from the first lesson; it never crashes. A saved lesson ID that no longer exists counts as a first run.
- **Lesson IDs and file names:** the demo becomes the tour, with ID `tour`, file `lessons/00-tour.toml` and title `Tour: how this tutorial works`. Lesson 1 has ID `prefix-and-prompt`, file `lessons/01-prefix-and-prompt.toml` and title `Lesson 1: Prefix, help and the command prompt`. LoadAll's file-name order is the lesson order.

## Open questions
None.

## Approach

### Lesson format
`lesson.Lesson` gets `Skippable bool` (TOML key `skippable`). Validation is unchanged.

### Progress (new package `internal/progress`)
- `type Progress struct { Lesson string `json:"lesson"`; Complete bool `json:"complete"` }`
- `Path(socket string) (string, error)`: the path described in Assumptions.
- `Load(path) (Progress, bool, error)`: `ok` is false when the file doesn't exist.
- `Save(path, Progress) error`: creates the directory (0755), writes a temp file in the same directory, then renames it over the target.

### Engine
- **New field `ProgressPath string`.** When it is empty, nothing is loaded or saved (most unit tests). `main.go` sets it from `progress.Path(socket)` in engine mode; on error it logs and leaves it empty.
- **New options:**
  - `OptSkip = "@ltx_skip"`: a reader request holding the ID of the lesson to skip.
  - `OptNext = "@ltx_next"`: "1" when the lesson is complete and a next lesson exists, otherwise "0". `render` writes it when it changes, like `@ltx_complete`.
- **`start()` order:**
  1. Valid tmux options: as today.
  2. Otherwise the progress file: if it names a known lesson, start that lesson at step 0, or at `len(Steps)` when `Complete`.
  3. Otherwise the first lesson.

  Cases 2 and 3 write the options as today. After any case, save the progress, so the file matches the session.
- **Lesson transitions.** A new method `nextLesson()`:
  - resets the session window (the two commands in Assumptions),
  - sets `li++`, `step=0`, `done=false`, `introSeen=false`,
  - writes the lesson, step and done options,
  - saves the progress.
- **In `Tick`, after `takeAdvanceRequest`:**
  - **Skip.** Read `@ltx_skip`. If it is set, unset it. If it equals the current lesson ID, the lesson is `Skippable`, not complete, and a next lesson exists, call `nextLesson()`. Otherwise ignore it.
  - **Next lesson.** When the lesson is complete (`step >= len(Steps)`), an advance request and an existing next lesson call `nextLesson()`.
  - **Saving.** When `advance()` makes the lesson complete, save `{lesson, complete:true}`.
  - The existing `render()` then `openIntro()` sequence follows. The new lesson is at step 0 and not done, so its intro opens by itself.
- **Save on change only.** The engine remembers the last progress it saved and only writes when it changes. Save errors are logged; they don't end the tick.
- **Replaced engine.** Each tick reads `@ltx_engine_pid`. If it is set and isn't this process's PID, the engine has been replaced (e.g. the server was killed and a new one started on the same socket, with a new engine). `Run` then returns a new `ErrReplaced`, and engine mode exits 0. The PID is taken from a seam `pid func() int` (default `os.Getpid`), so tests can set it.

### Status line 2 formats
The step formats from plan 003 are unchanged. The complete state now has two forms:
- **Next lesson exists:** `#[bg=yellow,fg=black,bold] prefix (Ctrl+b), then Enter: next lesson #[default]#[dim] · next: <next title>`
- **Last lesson:** `#[dim]all lessons done, more are coming · prefix (Ctrl+b), then T (Shift+t): open lesson`

Status line 1 for the complete state is unchanged: `#[fg=green]✓ Lesson complete: <title>`.

### Launcher config
The `bind Enter` line becomes exactly:
```
bind Enter if -F '#{||:#{==:#{@ltx_done},1},#{==:#{@ltx_next},1}}' 'set -g @ltx_advance 1' 'display-message "#{?#{==:#{@ltx_complete},1},No more lessons yet,Finish this step first}"'
```
Verified on tmux 3.4: `#{||:#{==:#{@a},1},#{==:#{@b},1}}` gives 1 with `@b=1`, and 0 when the second option is unset.

### Reader
- **Footer additions, in this order after the existing text:**
  - ` · Enter: next lesson` when the lesson is complete and a next lesson exists. The reader knows this from its lesson list and the current lesson's index.
  - ` · s: skip lesson` when the lesson is `Skippable`, not complete, and a next lesson exists.
- **`enter`:** the existing behavior when Done. When complete and a next lesson exists, it sets `@ltx_advance 1` and quits.
- **`s`:** under the footer's condition, it sets `@ltx_skip` to the lesson ID and quits. Otherwise it does nothing.

### Lessons
- **`lessons/00-tour.toml`** (moved from `01-panes-demo.toml`, `git mv` is the user's job, so create the new file and delete the old one):
  - ID, title and `skippable = true` as in Assumptions.
  - The steps are unchanged.
  - The intro keeps its text and adds a first paragraph: "This tour shows how the tutorial works, using four quick pane tricks. Already know how it works? Press `s` now to skip to Lesson 1." It also adds a last paragraph: "Each new lesson starts with a fresh window; whatever is open in this tutorial session is closed."
- **`lessons/01-prefix-and-prompt.toml`:** five steps.

  | # | task (≤ 76 chars) | check | solution |
  |---|---|---|---|
  | 1 | `Show a big clock: prefix (Ctrl+b), release, then t` | `#{==:#{pane_mode},clock-mode}` | `[["clock-mode"]]` |
  | 2 | `List all key bindings: prefix (Ctrl+b), release, then ? (Shift+/)` | `#{==:#{pane_mode},view-mode}` | `[["run-shell", "-t", "learn-tmux:", "echo keys"]]` |
  | 3 | `Rename: prefix (Ctrl+b), : (Shift+;), type rename-window lab, Enter` | `#{==:#{window_name},lab}` | `[["rename-window", "lab"]]` |
  | 4 | `New window: prefix (Ctrl+b), : (Shift+;), type new-window -n notes, Enter` | `#{==:#{window_name},notes}` | `[["new-window", "-n", "notes"]]` |
  | 5 | `Close it: prefix (Ctrl+b), : (Shift+;), type kill-window, Enter` | `#{&&:#{==:#{session_windows},1},#{==:#{window_name},lab}}` | `[["kill-window"]]` |

  - **Intro, in the same tone as the tour:**
    - The prefix in two sentences, for learners who skipped the tour.
    - Every key binding runs a tmux command.
    - `prefix ?` shows them all.
    - `prefix :` lets you type any command yourself.
  - **Each step's explain:**
    1. Any key leaves the clock; q is the habit.
    2. Scroll with arrows and PgUp/PgDn, leave with q. The list shows what each key does.
    3. The prompt takes a command and Enter; Escape cancels. `prefix ,` does the same rename.
    4. `prefix c` runs exactly `new-window`. Most keys are shortcuts for commands like this one.
    5. `kill-window` closes the current window. `prefix &` does the same and asks first.

  Verified on tmux 3.4:
  - `prefix t` gives `pane_mode` `clock-mode`.
  - `prefix ?` (bound to `list-keys -N`) gives `view-mode`.
  - `q` leaves both.
  - The CLI `clock-mode` and `run-shell -t learn-tmux: 'echo keys'` give the same modes immediately.
  - Renaming through the prompt sets `window_name`.

## Steps
1. Add `Skippable` to `lesson.Lesson`.
2. Add `internal/progress` with tests:
   - Path with `XDG_STATE_HOME` set, unset and relative;
   - Load of a missing file;
   - Save then Load round trip;
   - Load of a corrupt file returns an error;
   - Save creates missing directories.
3. Engine:
   - the options `OptSkip`, `OptNext` and the error `ErrReplaced`;
   - `ProgressPath`, the `start()` order, `nextLesson()`, skip and next handling, saving progress, the replaced-engine check, the two complete-state formats.
4. `main.go`:
   - set `ProgressPath`;
   - treat `ErrReplaced` like `ErrServerGone` (exit 0).
5. Launcher: the new `bind Enter` line.
6. Reader: the footer, `enter` and `s`, as above.
7. Lessons:
   - create `00-tour.toml` and `01-prefix-and-prompt.toml`, and delete `01-panes-demo.toml`;
   - in `TestTasksNamePrefixKey`, change `panes-demo` to `tour`.
8. Tests (see Test plan).
9. e2e (see Test plan).

## Files
- `internal/lesson/lesson.go`, `internal/lesson/lesson_test.go`
- `internal/progress/progress.go`, `internal/progress/progress_test.go` (new)
- `internal/engine/engine.go`, `internal/engine/engine_test.go`
- `cmd/learn-tmux/main.go`
- `internal/launcher/launcher.go`, `internal/launcher/launcher_test.go`
- `internal/reader/reader.go`, `internal/reader/reader_test.go`
- `lessons/00-tour.toml` (new), `lessons/01-prefix-and-prompt.toml` (new), `lessons/01-panes-demo.toml` (delete), `lessons/lessons_test.go`
- `e2e/e2e_test.go`

No new dependencies. JSON uses `encoding/json`.

## Acceptance criteria
1. `gofmt -l .` prints nothing, and `go vet ./...` and `go test -count=1 ./...` (including e2e) pass. `go test -count=3 ./e2e` passes.
2. **Lessons:**
   - `LoadAll` returns `tour` and then `prefix-and-prompt`;
   - every step of both is proven (check 0 before its solution, 1 after);
   - only the tour is `Skippable`;
   - every task is at most 76 characters;
   - `TestTasksNamePrefixKey` checks `tour`.
3. **Engine unit tests (real tmux, unique sockets, a temp `ProgressPath`):**
   - Completing all tour steps reaches the complete state with `@ltx_next`=1 and the next-lesson status format exactly. An advance request then starts `prefix-and-prompt` at step 0: the options are updated, the session has 1 window and 1 pane, and the progress file holds `{"lesson":"prefix-and-prompt","complete":false}`.
   - At the last lesson's complete state, `@ltx_next`=0, the status shows the last-lesson format exactly, and an advance request changes nothing. The progress file has `complete: true`.
   - **Skip:**
     - `@ltx_skip`=`tour` at tour step 1 moves to lesson 1 and clears the option.
     - `@ltx_skip` with any other ID is cleared and ignored.
     - Skipping a non-skippable lesson is ignored.
   - **Resume from file:** a new server without options and a file naming `prefix-and-prompt` starts at step 0 of that lesson. With `complete:true` it starts complete. A file naming an unknown ID, a corrupt file and a missing file each start at the tour. Live tmux options win over the file.
   - **Replaced engine:** with `@ltx_engine_pid` set to another PID, `Run` returns `ErrReplaced`.
   - The existing intro tests still pass. After a lesson transition, the intro opens for the new lesson once.
4. **Launcher test:** the config contains the exact `bind Enter` line above.
5. **Reader tests:**
   - The footer contains `s: skip lesson` for the tour at step 1, and not for lesson 1. It contains `Enter: next lesson` when the tour is complete, and not when lesson 1 (the last) is complete.
   - `s` on the tour sets `@ltx_skip`=`tour` and quits, and does nothing on lesson 1.
   - Enter on the complete tour sets `@ltx_advance`=1 and quits.
6. **E2E at 80×24.** Every process gets a temp `XDG_STATE_HOME` in addition to the temp `XDG_CACHE_HOME`.
   - **Full run** (the existing test, extended):
     - The tour flow passes as today, with the new title.
     - After the last tour step, `C-b Enter` shows `next lesson` on the status line. Another `C-b Enter` starts lesson 1: the popup opens by itself with `Lesson 1: Prefix, help and the command prompt` inside the popup border, and the status shows `Show a big clock`.
     - Lesson 1 is done with real keys, using `C-b Enter` to move on after each step:
       - `C-b t`;
       - `C-b ?` then `q`;
       - `C-b :` + `rename-window lab` + Enter;
       - `C-b :` + `new-window -n notes` + Enter;
       - `C-b :` + `kill-window` + Enter.
     - At the end, `C-b Enter` shows the whole line `No more lessons yet`.
   - **Skip and resume** (new test):
     - The tour popup opens; `s` closes it. Lesson 1's popup opens by itself, the status shows `Show a big clock`, and the progress file names `prefix-and-prompt`.
     - Close the popup and kill the inner server. Wait (pgrep) until the old engine exits.
     - Start the launcher again with the same inner socket name and the same `XDG_STATE_HOME`. Lesson 1's popup opens by itself, and the status shows `step 1/5`.
7. Manual check by the user: first run shows the tour; `s` skips; a quit and relaunch resumes lesson 1.

## Test plan
Unit tests as listed in criteria 2–5. The e2e tests as in criterion 6.

**Safety rules for every test and manual run:**
- unique sockets only;
- never the `learn-tmux` socket or the default server;
- temp `XDG_STATE_HOME` and `XDG_CACHE_HOME` for anything that could write progress or config.

## Out of scope
- A lesson menu: choosing or revisiting lessons, or un-skipping.
- Showing the learner's actual prefix in the texts.
- The practice config file (Part 2).
- Lessons 2 and later.
- Looking up the session by ID.

## Risks
- **e2e runtime grows** with ~15 more key sequences. Mitigation: no fixed sleeps beyond the existing one; every wait polls.
- **The reset kills processes:** anything running in the tutorial session dies on a lesson change. That's intended, and the tour intro tells the learner.
- **Window names and the shell:** step 3's check needs the auto-named window not to be called `lab`. It is the shell's name, so the check is 0 before.
