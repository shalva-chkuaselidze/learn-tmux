# 006: Resume at the exact step after the tmux server ends

Status: done
Created: 2026-12-16
Base: 3a5b863ad209df175f58ecf2a1b8ea29f8c30c5d

## Goal
- **Resume where the learner left off.** When the tutorial's tmux server ends, the next run resumes at the same step of the same lesson, not at step 1. The server can end through `exit` in the last pane, `kill-server` or a reboot.
- **Rebuild the session state that step needs.** On the new server, the engine replays the earlier steps' commands.

## Background
- Plan 004 resumed a new server at step 1 of the saved lesson, because later steps' checks depend on the session state built by earlier steps. For example, tour step 2 expects the 3 panes that step 1's split plus step 2's own split create.
- The user hit this: on lesson 1, step 3, they typed `exit` in the only pane. That ended the session, and with it the server. The relaunch started lesson 1 at step 1.
- `exit` ending the session stays as it is: it's real tmux behavior.

## Assumptions
- **Saved position.** The progress file stores the index of the step to resume at, which equals the number of steps already done in the lesson.
  - A step counts as done as soon as its check passed, even if the 30 s countdown hadn't run out. Leaving during the countdown resumes at the next step.
  - When all steps are done, the lesson resumes as complete.
- **File format:** `{"lesson":"<id>","step":<n>,"complete":<bool>}`.
  - A file from plan 004 has no `step` field. It reads as step 0, so its resume behavior stays the same.
  - `complete:true` still means the lesson is complete, whatever `step` says.
- **Restore commands.** On a new server, resuming at step `n` (0 < n < number of steps) runs the restore commands of steps 1..n in order.
  - Without its own `restore`, a step restores with its `solution`.
  - A step can declare `restore = []` to restore nothing. This is for steps whose effect later steps don't need, such as entering the clock or the key list; otherwise the learner would come back to a clock on screen.
- **Restore failure.** If a restore command fails, the engine logs it, resets the window (as on a lesson change) and resumes at step 1 of that lesson. It never stays half-restored.
- **No intro on a mid-lesson resume.** The intro opens by itself only at step 1, as today.
- **A live server is unchanged:** it resumes from the tmux options exactly as today.

## Open questions
None.

## Approach

### Lesson format
- `Step` gets a `Restore` field, TOML key `restore`.
- **"Absent" must stay distinguishable from "empty".** The implementer picks the representation, for example a pointer to the slice or the TOML metadata, and documents it on the field. Add a `RestoreCommands()` method that returns `Solution` when `restore` is absent.
- **Validation:** every restore command, like every solution command, must have at least one element.

### Lessons
- `lessons/01-prefix-and-prompt.toml`: steps 1 (clock) and 2 (key list) get `restore = []`.
- Every other step keeps the default: restore with its solution.

### Progress
- `progress.Progress` gets `Step int `json:"step"``.
- The doc comment explains that `Step` is the index of the step to resume at, which is also the number of steps already done.

### Engine
- **`saveProgress` writes `{Lesson, Step, Complete}`.**
  - `Step` is `e.step + 1` when the current step is done, otherwise `e.step`, capped at the number of steps.
  - `Complete` is `e.step >= len(Steps)`.
  - It still writes only on change. It is now also called when a step becomes done, in addition to the places that call it today.
- **The new-server path of `start()`, after loading the progress:**
  - `n` is `len(Steps)` when `Complete`; otherwise `Step` clamped to `0..len(Steps)`.
  - If `0 < n < len(Steps)`, run `RestoreCommands()` of steps 0..n-1 through the tmux client, in order.
  - On the first error, log it, run the window reset and use `n = 0`.
  - Then set `e.step = n` and `done=false`, write the options and save, as today.
  - `n == len(Steps)` means complete: nothing is restored.
- **Comments:** the comment that explains the old step-1 rule changes to explain restoring.

## Steps
1. Lesson: the `Restore` field, `RestoreCommands()` and validation, with tests.
2. Progress: the `Step` field, with tests. One test checks that a plan-004 file without `step` loads as step 0.
3. Engine: saving the step and done state, the restore on resume and the fallback.
4. Lessons: `restore = []` on lesson 1 steps 1 and 2, and the new proof test.
5. e2e: the resume test now uses `exit` at a mid-lesson step.

## Files
- `internal/lesson/lesson.go`, `internal/lesson/lesson_test.go`
- `internal/progress/progress.go`, `internal/progress/progress_test.go`
- `internal/engine/engine.go`, `internal/engine/engine_test.go`
- `lessons/01-prefix-and-prompt.toml`, `lessons/lessons_test.go`
- `e2e/e2e_test.go`

No new dependencies.

## Acceptance criteria
1. **Checks:** `gofmt -l .` prints nothing; `go vet ./...` and `go test -count=1 ./...` (including e2e) pass; `go test -count=3 ./e2e` passes.
2. **Resume proof (new test in `lessons/`):** for every lesson and every step index k:
   - start a fresh server;
   - run the restore commands of steps 0..k-1;
   - step k's check gives 0;
   - run step k's solution;
   - step k's check gives 1.

   The existing sequential proof test still passes.
3. **Lesson parsing:**
   - with `restore` absent, `RestoreCommands()` equals `Solution`;
   - with `restore = []` it is empty;
   - an explicit list is returned as written;
   - an empty command inside `restore` fails validation.
4. **Engine tests** (real tmux, unique sockets, temp `ProgressPath`):
   - **Saving:**
     - when a step becomes done, the file holds `step` = its index + 1;
     - after `advance`, the index of the new current step;
     - when the lesson is complete, `complete:true`.
   - **Resume on a new server with `{tour, step:3}`:**
     - the session has 3 panes and is zoomed;
     - the engine is at step index 3, not done;
     - no intro popup starts.
   - **Resume with `{prefix-and-prompt, step:4}`:**
     - the current window is `notes`, and a window `lab` exists;
     - the pane isn't in a mode;
     - the engine is at step index 4.
   - **Resume with a failing restore** (a test lesson whose restore command is invalid) resumes at step 0 with 1 window and 1 pane, and logs the error.
   - **Resume with a plan-004 file without `step`** resumes at step 0.
   - **A live server ignores the file**, as today.
5. **e2e at 80×24 (TestSkipAndResume, changed):**
   - after skipping to lesson 1, do steps 1–3 with real keys (`C-b t`; `C-b ?`; `q`; `C-b :` + `rename-window lab` + Enter), continuing each time with `C-b Enter`;
   - at step 4, type `exit` + Enter in the shell;
   - wait until the inner server and the old engine are gone;
   - relaunch with the same socket and state directory.

   After the relaunch:
   - the status shows `step 4/5` and `New window`;
   - the inner server's current window is named `lab`;
   - no popup opens by itself (check for 1 s that no popup border appears).
6. **Manual check by the user:** in the middle of a lesson, type `exit` in the last pane, then relaunch; the lesson continues at the same step.

## Test plan
- Unit tests and e2e as in the acceptance criteria.
- Safety rules as in plans 004 and 005:
  - unique sockets;
  - never the `learn-tmux` socket or the default server;
  - temp `XDG_STATE_HOME` and `XDG_CACHE_HOME`.

## Out of scope
- Restoring things the learner did outside the steps.
- A learner-created extra session keeping the server alive after the `learn-tmux` session is closed. That relates to the deferred "look up the session by ID" item and to curriculum lesson 5.
- Resuming the 30 s countdown.

## Risks
- **Restore fidelity.** Replaying solutions rebuilds the state the checks need, not the learner's exact screen (pane sizes, shell history). The new proof test guarantees the checks; anything else is cosmetic.
- **Restore timing.** On a new server, restore runs while the launcher attaches the terminal. Splits made before the client attaches are resized to the terminal when it attaches. That is harmless, and the e2e covers it at 80×24.
