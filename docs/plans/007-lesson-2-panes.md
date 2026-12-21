# 007: Lesson 2, create and move between panes

Status: done
Created: 2026-12-17
Base: b5fc91d1f6e96d8e6a11516a1b8ea2282d093943

## Goal
- Lesson 2 of `docs/curriculum.md` ("Panes I: create and move") exists and runs after lesson 1.
- In 9 checked steps, the learner splits a window into 3 panes, moves between them with the arrows, `o`, `;` and `q`, then closes panes with `exit` and `prefix x`.
- A test drives every step with the real default keys.

## Background
- Lessons are TOML files in `lessons/`, embedded in the binary and run in file-name order (`internal/lesson/lesson.go`). Lesson 1 (`lessons/01-prefix-and-prompt.toml`) is the pattern to follow.
- A step's `check` is a tmux format, evaluated with `display-message -p -t learn-tmux:`. It describes the current state, not the key pressed: any way of reaching that state passes, as in lesson 1.
- Every lesson starts in a fresh window with 1 pane (plan 004).
- On a new server, resuming at step n replays the `solution` of steps 1..n−1 (plan 006).
- Generic tests already cover every lesson:
  - `TestEveryStepIsProven`: each check is 0 before its solution and 1 after.
  - `TestEveryStepIsProvenAfterRestore`.
  - `TestTasksNamePrefixKey`.
  - The 76-character limit on tasks.
- tmux 3.4 defaults, probed on a throwaway server with `-f /dev/null`:
  - `prefix ;` → `last-pane`; `o` → `select-pane -t :.+`; `q` → `display-panes`.
  - `x` → `confirm-before -p "kill-pane #P? (y/n)" kill-pane`.
  - `bind -r Up/Down/Left/Right select-pane -U/-D/-L/-R`.
  - `display-panes-time 1000` (ms), `repeat-time 500` (ms), `pane-base-index 0`.
  - After `split-window -h` then `split-window -v`: pane 0 is the left pane (full height), 1 is top right, 2 is bottom right and active.
  - Typing `exit` in pane 2 closes it and makes pane 0 (the previously active pane) active; pane 1 then fills the right side.

## Assumptions
- **ID and title.** ID `panes-create-move`, file `lessons/02-panes-create-move.toml`, title `Lesson 2: Create and move between panes`.
- **Overlap with the tour.** `%` and `"` are taught again even though the tour shows them: the tour is skippable, and this lesson is the full version.
- **`q` keeps tmux's 1-second default.** The step's text says to press the number while the numbers show and to press `prefix q` again if they vanish. Making them stay longer is a config option for Part 2. The tutorial config is not changed.
- **Recovering a broken layout.** Checks use pane positions, so a learner who splits the wrong pane can get stuck. The intro says how to recover: open the popup and press `m` for the restart options. The hint does not name a specific option, so it stays correct when plan 008 adds "restart this step" next to "restart lesson".
- **Restore.** No step needs `restore`. Every step's effect, including pane focus and the last-pane history, is something later steps depend on, so the default (replay the solution) is right.

## Open questions
None.

## Approach
One new lesson file, written in the style of lesson 1. No engine or format changes.

Each movement step starts from a state where its target pane is not active. The checks then can't pass early, and `TestEveryStepIsProven` enforces that.

The positions used in the checks: L = left pane, TR = top right, BR = bottom right.
- **Full height:** `pane_at_top` and `pane_at_bottom`.
- **L:** `pane_at_left` and full height.
- **TR:** `pane_at_top` and `pane_at_right`, not `pane_at_bottom`, not `pane_at_left`.
- **BR:** `pane_at_bottom` and `pane_at_right`, not `pane_at_top`, not `pane_at_left`.

The implementer writes the format strings. A position test (below) proves each one matches exactly one of the three panes.

Rejected alternative: checking which key was pressed, with a hook or a key-table trick. It would need engine changes, and it would reject equivalent ways of doing the step (lesson 1 accepts `prefix ,` for a rename too). State checks match the rest of the tutorial.

## Steps
1. **Write `lessons/02-panes-create-move.toml`.**
   - Tasks must be exactly these:

   | # | Task (exact text) | Check: done when | Solution |
   |---|---|---|---|
   | 1 | `Split side by side: prefix (Ctrl+b), then % (Shift+5)` | 2 panes; active pane is full height, at right, not at left | `split-window -h` |
   | 2 | `Split this pane: prefix (Ctrl+b), then " (Shift+')` | 3 panes; active is BR | `split-window -v` |
   | 3 | `Move up: prefix (Ctrl+b), then the Up arrow` | 3 panes; active is TR | `select-pane -U` |
   | 4 | `Move left: prefix (Ctrl+b), then the Left arrow` | 3 panes; active is L | `select-pane -L` |
   | 5 | `Next pane by number: prefix (Ctrl+b), then o` | 3 panes; active is TR | `select-pane -t :.+` |
   | 6 | `Back to the last pane: prefix (Ctrl+b), then ; (semicolon)` | 3 panes; active is L | `last-pane` |
   | 7 | `Jump by number: prefix (Ctrl+b), q, then 2 while the numbers show` | 3 panes; active is BR | `select-pane -t :.2` |
   | 8 | `Close this pane: type exit and press Enter` | 2 panes, 1 window | `kill-pane` |
   | 9 | `Close a pane by key: prefix (Ctrl+b), x, then y to confirm` | 1 pane, 1 window | `kill-pane` |

   - Intro (Markdown, in lesson 1's style). It must cover:
     - a pane is one shell inside a window, and the active pane has the green border;
     - what the lesson does: split into 3 panes, move 4 ways, close panes;
     - recovery: if the layout gets out of shape, open this popup (`prefix (Ctrl+b)`, then `T`) and press `m` for the restart options;
     - the same closing line as lesson 1 about `prefix (Ctrl+b)`, then `T`, reopening the lesson.
   - Explains, one per step. Each must say these facts; wording is free:
     1. `%` splits the current pane into left and right. The new pane on the right becomes active.
     2. `"` splits the current pane into top and bottom. tmux numbers panes from 0 in layout order: here the left pane is 0, top right is 1 and bottom right is 2. `o` and `q` use these numbers.
     3. prefix plus an arrow moves to the neighbor in that direction, and all four arrows work. The arrows repeat: for half a second after a move, more arrows move again without the prefix. Wait a moment before using `Up` for shell history, or it moves panes instead.
     4. From the top right, `Left` goes to the left pane, which spans the full height.
     5. `o` goes to the next pane by number, wrapping after the last one. With 2 panes it means "the other pane".
     6. `;` goes back to the previously active pane. Pressing it again toggles between two panes, like `cd -`.
     7. `q` shows each pane's number for 1 second; pressing a number while it shows jumps there. If the numbers vanish first, press `prefix q` again. Part 2 can make them stay longer.
     8. `exit` (or `Ctrl+d` at an empty prompt) ends the shell, and its pane closes; the previously active pane becomes active. Closing the last pane closes its window, and closing the last window ends the session.
     9. `prefix x` closes the active pane from tmux, after asking `kill-pane N? (y/n)`. It is the way out when a program in the pane doesn't respond.
2. **Update `lessons/lessons_test.go`.**
   - `TestLessonOrderAndSkippable` expects `[tour prefix-and-prompt panes-create-move]`, only the tour skippable, and 9 steps in lesson 2.
   - Add `TestPanePositionChecks`:
     - Build the 3-pane layout (`split-window -h`, `split-window -v`) on a test server, then make each of L, TR and BR active in turn.
     - For each, assert that exactly one of the checks of steps 3, 4 and 7 is 1, and that it is the one for that position. Step 3's check is TR, step 4's is L, step 7's is BR.
3. **Update `e2e/e2e_test.go`.**
   - `TestFullExperience`: lesson 1 is no longer the last lesson.
     - Replace the "all lessons done" and "No more lessons yet" assertions after lesson 1 with assertions for the next-lesson state, whatever the status line shows when a next lesson exists.
     - Keep the restart-menu part after it working.
   - New `TestLessonTwoWithKeys`:
     - Seed the progress file in the isolated state directory with `{"lesson":"panes-create-move","step":0,"complete":false}`, launch, and close the intro with `closePopup`.
     - Drive all 9 steps with real keys: `C-b %`, `C-b "`, `C-b Up`, `C-b Left`, `C-b o`, `C-b ;`, `C-b q` then `2` straight after, `exit` + `Enter` typed into the shell, and `C-b x` then `y`.
     - After each step, wait for that step's `✓` on the status line, then press `C-b Enter` and wait for the next task's `▶`.
     - After the last step, assert the "all lessons done" status, then that `C-b Enter` shows "No more lessons yet". These assertions move here from `TestFullExperience`.
     - Finally, assert the inner session has 1 window and 1 pane.
4. **Fix other tests only where they break because lesson 2 exists.** For example, a test that assumes lesson 1 is the last lesson. Keep what each test proves; don't weaken assertions to make them pass.
5. **Run** `gofmt -l .`, `go vet ./...`, `go test -count=1 ./...`.

## Files
- `lessons/02-panes-create-move.toml`: new lesson.
- `lessons/lessons_test.go`: lesson order and step count, plus `TestPanePositionChecks`.
- `e2e/e2e_test.go`: `TestFullExperience` updated for a next lesson, plus `TestLessonTwoWithKeys`.
- `internal/engine/engine_test.go`: only if a test breaks because lesson 1 is no longer last (step 4).

## Acceptance criteria
1. The lesson file exists with the ID and title above, the 9 tasks exactly as in the table, an intro covering the listed points, and an explain per step stating its listed facts.
2. Lesson order is tour, lesson 1, lesson 2. Only the tour is skippable.
3. Every lesson 2 check is 0 before its solution and 1 after, both in order and after a restore (the existing generic tests pass with lesson 2 in them).
4. Each position check (steps 3, 4, 7) matches exactly its own pane among L, TR and BR (`TestPanePositionChecks`).
5. With the real default keys, every lesson 2 step turns ✓ (`TestLessonTwoWithKeys`).
6. After lesson 1, `prefix Enter` leads to lesson 2. After lesson 2, `prefix Enter` shows "No more lessons yet".
7. Every key, default value and behavior named in the lesson text matches tmux 3.4. The reviewer checks them on a throwaway server: `list-keys -T prefix`, `show -g display-panes-time`, `show -g repeat-time`, and the `exit` behavior.
8. `gofmt -l .` prints nothing, and `go vet ./...` and `go test -count=1 ./...` pass.
9. No test or manual check touches the `learn-tmux` socket or the learner's real progress file.

## Test plan
- Criteria 2–4: `go test -count=1 ./lessons`.
- Criteria 5–6: `go test -count=1 ./e2e`. Run it twice to catch flakes from popup timing.
- Criterion 1 and 7: read the file. Probe defaults with `tmux -L <unique> -f /dev/null`.
- Criterion 8: the commands listed.
- Mutation checks, to show the tests have teeth:
  - Loosen step 5's check to only "3 panes": `TestEveryStepIsProven` must fail.
  - Make step 3's check true for L too: `TestPanePositionChecks` must fail.
  - Revert both afterwards.

## Out of scope
- Lesson 3 and later.
- Changing `display-panes-time` or any tutorial config.
- Engine, reader or format changes.
- The launcher's engine-version check, and showing the learner's actual prefix.

## Risks
- **`;` in `send-keys`.** A lone `;` argument is a tmux command separator. The e2e must send it escaped (`\;`). Probe it.
- **The 1-second `display-panes`.** The e2e must send `2` right after `C-b q`, without waiting in between.
- **Popup timing.** Keys sent while the intro popup closes are lost; use `closePopup` as the other e2e tests do.
- **A learner who splits a different pane.** The checks then never pass. The intro's restart hint is the recovery; the checks deliberately stay strict.
- **Test run time.** The new e2e test adds roughly 10–20 s.
