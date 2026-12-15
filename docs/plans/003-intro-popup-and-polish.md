# 003: Intro popup on lesson start, "lesson complete" message, 80-column status line

Status: done
Created: 2026-12-14
Base: e510d40ea393375b2c92f5870869584218f074fe

## Goal
- When a lesson starts, its popup opens by itself at the top, so the intro works as the introduction.
- `prefix (Ctrl+b) Enter` after the last step says the lesson is complete.
- The countdown badge's action stays fully visible on an 80-column terminal.

## Assumptions
- **Auto-open (user's choice).** The popup opens once per lesson: when the lesson is at step 1, that step isn't done, and a client is attached. Closing it with `q` doesn't bring it back. `prefix (Ctrl+b) T` reopens it as before.
- **Scroll position.** At step 1 while it isn't done, the popup opens at the top, whether it was opened automatically or by hand. Otherwise it scrolls to the current step, as now.
- **The complete message is "Lesson complete".** Moving on to the next lesson comes with multi-lesson support in a later plan.
- **80 columns is the design width,** GNOME Terminal's default. Task lines must fit: `▶ ` plus the task ≤ 78 characters, so tasks are limited to 76 characters (counted as runes). The longest current task is 62.

## Open questions
None.

## Approach
Facts verified on tmux 3.4 while writing this plan:
- `tmux display-popup -c <client> ...` run from outside tmux blocks its caller until the popup closes (it returned after 2.04 s for a popup running `sleep 2`). The engine must therefore start it without waiting, or the engine would freeze while the intro is open.
- In a key binding, `display-message "#{?#{==:#{@ltx_complete},1},Lesson complete,Finish this step first}"` shows the right message depending on the option.
- At 80×24, a status line starting with the badge, ` next step in 28s · prefix (Ctrl+b), then Enter: continue now `, shows the whole badge. Only the lesson title after it is cut.

Design:
- **The engine opens the intro.** It already polls every 250 ms. Each Tick checks the auto-open condition and starts `display-popup -c <first client> -E -w 80% -h 80% "<exe> read --socket <socket>"` without waiting (a goroutine reaps the process and logs a non-zero exit). It records `@ltx_intro` = lesson ID when it starts the popup, so the popup opens only once per lesson, including across engine restarts.
- The popup command string is built by one function shared by the launcher's `T` binding and the engine. It lives in a package both can import without a cycle.
- **`@ltx_complete`** (`1` when the lesson is complete, otherwise `0`) is written by the engine and read by the `Enter` binding.

Rejected alternative: a tmux `client-attached` hook. It would fire on every attach and needs extra state to fire once, while the engine already polls and has that state.

## Steps
1. **Shared popup command.** Move the function that builds the quoted `"<exe> read --socket <socket>"` command (now in `internal/launcher`) to a package that both `internal/launcher` and `internal/engine` can import. Keep its existing tests passing; they move with it.
2. **Engine** (`internal/engine`):
   - **Auto-open.** In Tick, when the current step index is 0, the step isn't done, `@ltx_intro` isn't the current lesson ID, and at least one client is attached (`list-clients -F '#{client_name}'`), set `@ltx_intro` to the lesson ID and start the popup for the first client without waiting. The client list and the popup start are injectable seams for tests. The exe path is `os.Executable()` in engine mode, also injectable.
   - **`@ltx_complete`.** Set it to `1` when the lesson becomes complete and `0` otherwise. Write it on start and on every state change, like the other options.
   - **Status line 2**, three states:
     - not done: `#[dim]step <n>/<total> · prefix (Ctrl+b), then T (Shift+t): open lesson · <title>`
     - done: `#[bg=yellow,fg=black,bold] next step in <s>s · prefix (Ctrl+b), then Enter: continue now #[default]#[dim] · step <n>/<total> · <title>`
     - complete: `#[dim]all <total> steps done · prefix (Ctrl+b), then T (Shift+t): open lesson · <title>`
3. **Launcher** (`internal/launcher`): replace the `Enter` binding with
   ```
   bind Enter if -F '#{==:#{@ltx_done},1}' 'set -g @ltx_advance 1' 'display-message "#{?#{==:#{@ltx_complete},1},Lesson complete,Finish this step first}"'
   ```
4. **Reader** (`internal/reader`): when the current step index is 0 and the step isn't done, open at the top. Otherwise keep scrolling to the current step.
5. **Lesson validation** (`internal/lesson`): lower the task length limit from 100 to 76 runes.
6. **Tests:** as listed in the Test plan. Restore the reader test window height that plan 002 raised from 30 to 60 back to 30. The title assertion should now pass at 30 rows because of the top-opening rule.

## Files
- `internal/engine/engine.go`, `internal/engine/engine_test.go`
- `internal/launcher/launcher.go`, `internal/launcher/launcher_test.go`
- the new shared package for the popup command, with the moved tests
- `internal/reader/reader.go`, `internal/reader/reader_test.go`
- `internal/lesson/lesson.go`, `internal/lesson/lesson_test.go`
- `cmd/learn-tmux/main.go`, if engine mode must pass the exe path
- `e2e/e2e_test.go`

## Acceptance criteria
1. `go build ./...`, `go vet ./...` and `gofmt -l .` (empty output) succeed, and `go test ./...` passes, including e2e.
2. Engine auto-open, through the seams:
   - With a client present, at step 1 not done and `@ltx_intro` unset, one Tick starts the popup once for that client and sets `@ltx_intro` to the lesson ID. Later Ticks don't start it again.
   - With no client, nothing starts and `@ltx_intro` stays unset.
   - When `@ltx_intro` already equals the lesson ID (resume), nothing starts.
   - At step 2 or later, nothing starts.
3. `@ltx_complete` is `0` until the last step advances and `1` after it (engine test).
4. Status line 2 matches the three formats in step 2 exactly for a given title, step and countdown (engine test).
5. The rendered config contains the exact `bind Enter` line from step 3 (launcher test).
6. Reader: at step 1 not done, a 30-row view contains the lesson title. At a later step, the view still scrolls to the current step (existing test).
7. Validation rejects a 77-rune task and accepts a 76-rune task, with multi-byte characters counted as one.
8. Every step of every embedded lesson is still proven (existing test).
9. E2E, with the outer terminal at **80×24**:
   - After launch, the popup appears by itself and shows the lesson title and the first intro line.
   - While it is still open, completing step 1 through a tmux command on the inner server shows the `✓` line in the status area. This proves the engine didn't block on the popup.
   - `q` closes it.
   - In the done state, the captured status line contains `continue now`.
   - The plan 002 paths still work: `C-b Enter` advances, `C-b T` then Enter advances, and an early `C-b Enter` says "Finish this step first".
   - After the last step advances, `C-b Enter` shows `Lesson complete`.
10. Manual check, done by the user: the intro popup on start feels right, and the status lines read well in their terminal.

## Test plan
- Criterion 1: run the four commands.
- Criteria 2–4: `internal/engine/engine_test.go`, using a fake client list and a fake popup starter.
- Criterion 5: the launcher config test.
- Criterion 6: `internal/reader/reader_test.go`, with the window height restored to 30.
- Criterion 7: `internal/lesson/lesson_test.go`.
- Criterion 8: the existing `TestEveryStepIsProven`.
- Criterion 9: `e2e/e2e_test.go`, switched to an 80×24 outer terminal. Messages that show for about 750 ms are polled about every 50 ms, as in plan 002.
- Criterion 10: the lead asks the user at handoff.

## Out of scope
The skippable tour, multiple lessons, saved progress, the curriculum, looking up the session by ID, glamour's heading style.

## Risks
- **Popup on the wrong client** when several are attached: the first client is used. Acceptable while there's one learner.
- **A leaked popup process if the engine exits** while the intro is open: the process belongs to the tmux client call and ends when the server ends. Cleanup in the e2e test already checks for leftovers.
- **Popup and keys:** while the intro popup is open, keys go to the popup, not the panes. That's intended. The e2e test closes it with `q` before sending lesson keys.
