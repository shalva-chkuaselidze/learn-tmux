# 005: Actions menu in the lesson popup, first action "Restart this lesson"

Status: done
Created: 2026-12-16
Base: e0952474b94bdceed0e3ba4e898f26470b7a7ed6

## Goal
- **Restart the current lesson from inside the tutorial**, including a completed one. Today the only way is editing the progress file.
- **One place for actions,** built so that later actions (go to lesson, previous lesson, reset progress, …) can be added as list items. Each needs its own engine handler, but no new UI or option per action.

## Assumptions
- **The menu lives in the lesson popup** (user's decision; it may move to a `prefix` key later). `prefix (Ctrl+b) T` opens the popup as today; `m` switches it to an actions list. No new tmux key binding and no status-line space are needed.
- **Restart:**
  - sets step 1, not done, in a fresh window (the same reset as a lesson change);
  - the saved progress becomes `{lesson, complete:false}`;
  - it works from any state of the current lesson, mid-lesson or complete;
  - it does not reopen the intro: the learner just came from the popup, and `prefix T` shows it again.
- **Restart asks for confirmation** (user's decision). Each menu item can carry a confirmation question; an item without one runs at once. Skip has none, which matches the `s` shortcut.
- **Skip uses the same mechanism.** "Skip this lesson" appears in the menu when skipping is allowed. The `s` key stays as a shortcut, because the tour intro tells learners to press `s`.
- **The footer gets shorter.** In an 80-column terminal the popup's inner width is 62 columns. Today's footer can reach 76 (tour, step done) and doesn't fit. The new footers are at most 56.

## Open questions
None. (Resolved: the menu lives in the popup; restart asks for confirmation.)

## Approach

### One request option for actions (engine)
- **Replace `@ltx_skip` with `@ltx_action`.** It holds `<name>:<lesson-id>`, for example `restart:prefix-and-prompt` or `skip:tour`. The lesson ID guards against a stale request acting on another lesson.
- **Remove `OptSkip`; add `OptAction = "@ltx_action"`.**
- **`takeActionRequest`,** called in `Tick` where `takeSkipRequest` is called today:
  1. If the option is set, unset it first.
  2. Split the value at the first `:`. Ignore it when the ID isn't the current lesson.
  3. `skip`: the same conditions and effect as today's skip.
  4. `restart`: call `restartLesson()`.
  5. Any other name: log `unknown action %q` and ignore it.
  6. Report whether the state moved, for the existing `moved` path: render only, intro on a later tick.
- **`restartLesson()`:**
  1. Run the same window reset as `nextLesson()`. Factor it into one helper used by both.
  2. Set `step=0` and `done=false`, and write the lesson, step and done options.
  3. Save `{lesson: current, complete: false}`.
  4. Mark the intro as seen: set `@ltx_intro` to the lesson ID and `introSeen=true`. (Changed in review: leaving them unchanged reopened the intro after resuming a complete lesson from the progress file.)
- `@ltx_complete` and `@ltx_next` follow through `render` as today.

### Reader
- **Three views:** lesson (today's), menu and confirm.
- **Menu items** are defined in one slice in the reader. Each has an ID, a label, a one-line help text, an availability rule and an optional confirmation text:
  - `restart`, "Restart this lesson", help "Start this lesson again from step 1, in a fresh window.", available when the state is known. Confirmation text:
    ```
    Restart this lesson?

    You start again at step 1, and everything open in
    the tutorial session is closed.
    ```
  - `skip`, "Skip this lesson", help "Go to the next lesson without doing this one.", available under today's `canSkip` rule. No confirmation.
- **Keys:**
  - **Lesson view:** `m` opens the menu with the cursor on the first available item. The other keys are unchanged; `s` now sets `@ltx_action` to `skip:<id>`.
  - **Menu view:**
    - `↑`/`k` and `↓`/`j` move between the available items, stopping at the ends.
    - `enter` on an item without a confirmation sets `@ltx_action` to `<item>:<lesson-id>` and quits. On an item with one, it opens the confirm view.
    - `esc` or `m` goes back to the lesson view, at the previous scroll position.
    - `q` and `ctrl+c` close the popup.
  - **Confirm view:**
    - `y` sets `@ltx_action` to `<item>:<lesson-id>` and quits.
    - `n` or `esc` goes back to the menu, with the cursor on the same item.
    - `q` and `ctrl+c` close the popup without writing anything.
    - Any other key, including `enter`, does nothing, so a double Enter can't confirm by accident.
- **Menu content** goes in the viewport, as plain text:
  ```
  Actions

  > Restart this lesson
    Skip this lesson

  Start this lesson again from step 1, in a fresh window.
  ```
  The selected item has `> `; the others have two spaces. The last line is the help of the selected item. With no available item (unknown state), the content is `No actions available.`
- **Footers (exact):**
  - **Lesson view:** `↑/↓ scroll · q close · m menu`, then, in this order:
    - ` · Enter next step` when the step is done,
    - ` · Enter next lesson` when the lesson is complete and a next lesson exists,
    - ` · s skip` when skipping is allowed.
  - **Menu view:** `↑/↓ choose · Enter run · Esc back · q close`
  - **Confirm view:** `y yes · n/Esc back · q close`. The content is the item's confirmation text.

### Tour text
No change. "Press `s` now to skip" stays true.

## Steps
1. **Engine:**
   - `OptAction`; remove `OptSkip`;
   - `takeActionRequest` and `restartLesson`;
   - factor out the window reset;
   - update the skip tests to use `@ltx_action`.
2. **Reader:** the menu and confirm views, the items, the keys, the footers, and `s` writing `@ltx_action`.
3. **Tests and e2e** (see Acceptance criteria).

## Files
- `internal/engine/engine.go`, `internal/engine/engine_test.go`
- `internal/reader/reader.go`, `internal/reader/reader_test.go`
- `e2e/e2e_test.go`

No new dependencies.

## Acceptance criteria
1. **Checks pass:** `gofmt -l .` prints nothing; `go vet ./...` and `go test -count=1 ./...` (including e2e) pass; `go test -count=3 ./e2e` passes.
2. **Engine tests** (real tmux, unique sockets, temp `ProgressPath`):
   - **Restart at step 2 (done, mid-lesson)** gives:
     - step 0, not done;
     - 1 window, 1 pane, not zoomed;
     - progress `{"lesson":"<id>","complete":false}`;
     - `@ltx_action` unset;
     - no popup started, on that tick or the next.
   - **Restart from the complete state of the last lesson** gives step 0, `@ltx_complete`=0, `@ltx_next`=0, and progress `complete:false`.
   - **Restart naming another lesson ID:** cleared and ignored.
   - **Unknown action name:** cleared, ignored and logged.
   - **The existing skip tests pass** using `@ltx_action`=`skip:<id>`, including the non-skippable case.
   - **`OptSkip`** no longer exists; grep finds no `@ltx_skip`.
3. **Reader tests:**
   - **Lesson-view footers:** each of the four combinations has its exact string. The longest is at most 62 characters (rune count).
   - **Menu view:**
     - `m` opens it, with its exact content and footer.
     - On the tour at step 1, both items are listed and `↓` moves the cursor to Skip. On lesson 1, only Restart is listed.
     - `enter` on Restart opens the confirm view, with its exact content and footer, and writes nothing.
     - In the confirm view: `y` sets `@ltx_action`=`restart:<id>` and quits; `n` and `esc` go back to the menu with Restart selected, writing nothing; `enter` and other keys do nothing; `q` quits without writing anything.
     - `enter` on Skip (tour) sets `skip:tour`.
     - `esc` returns to the lesson view without writing anything.
     - `q` quits without writing anything.
   - **Unknown state:** the menu shows `No actions available.`, and `enter` writes nothing.
   - **The `s` key** on the tour sets `skip:tour`.
4. **e2e at 80×24:**
   - **TestFullExperience:** after `No more lessons yet`:
     - `C-b T` opens the popup;
     - `m` shows `Restart this lesson` inside the popup border;
     - `Enter` shows `Restart this lesson?` inside the popup border;
     - `y` closes the popup;
     - the status shows `▶ Show a big clock` and `step 1/5`;
     - the progress file has `"complete":false`.
   - **TestSkipAndResume** still passes, with `s` writing `@ltx_action`.
5. **Manual check by the user:** complete or partly do a lesson, then restart with `prefix T`, `m`, Enter, `y`.

## Test plan
- Unit tests and e2e as in the acceptance criteria.
- The same safety rules as plan 004:
  - unique sockets only;
  - never the `learn-tmux` socket or the default server;
  - a temp `XDG_STATE_HOME` and `XDG_CACHE_HOME` for anything that runs the engine.

## Out of scope
- Other actions: go to lesson, previous lesson, reset all progress.
- A CLI form of actions.
- Mouse support in the menu.
- Shortening the status lines.

## Risks
- **Key conflicts in the popup:** `m` and `s` are free in the viewport's key map today. `j`/`k` scroll the lesson view, but in the menu view they move the cursor, so the menu view must not pass keys to the viewport.
- **Stale requests:** if the popup writes an action just as the engine changes the lesson, the lesson ID in the value makes the engine ignore it.
