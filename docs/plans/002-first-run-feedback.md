# 002: First-run feedback (physical key names, visible countdown, prefix Enter to continue)

Status: done
Created: 2026-12-14
Base: 2b2cd45b2f557be192c3c20314c3f1bcc0ac8f7b

## Goal
The fixes from the user's first manual run of plan 001:
- Every instruction names the physical keys.
- The countdown after a finished step stands out on the status bar.
- The learner can move to the next step with `Ctrl+b`, then `Enter`, without opening the popup.

## Assumptions
- **What happened in the first run.** The learner (the user) didn't know "prefix" meant `Ctrl+b`. They held Ctrl while pressing the second key: Ctrl+Shift+T opened a new GNOME Terminal tab instead of reaching tmux. They pressed `5` without Shift, and tmux answered "can't find window 5". So the instructions must say what to press physically and must say "release". The physical keys are written for a US keyboard layout, which the user has.
- **The continue key is `Ctrl+b Enter` (user's request).** `prefix Enter` is unbound in default tmux 3.4 (verified), so it doesn't clash with any default binding a lesson teaches. It mirrors the popup's Enter. The popup's Enter keeps working.
- **The countdown is a badge.** tmux's default status style is black text on a green background (`bg=green,fg=black`), so coloring only the text yellow would barely show. The countdown segment gets its own style: yellow background, black bold text.
- **Keys are written as `prefix (Ctrl+b)` (user's choice).** "Prefix" is standard tmux vocabulary worth learning, and the physical key next to it removes the guesswork.

## Open questions
None.

## Approach
Only text, style and one key binding change. The engine already supports advance requests through `@ltx_advance`, so the new key just sets that option.

The binding is conditional, so pressing the key early gives feedback instead of doing nothing (the command was verified to parse on tmux 3.4):

```
bind Enter if -F '#{==:#{@ltx_done},1}' 'set -g @ltx_advance 1' 'display-message "Finish this step first"'
```

Rejected alternative: `prefix N` ("next"). It sits next to `prefix n` (next-window), which the lessons teach, so it invites confusion.

## Steps
1. **Lesson text** (`lessons/01-panes-demo.toml`). Rewrite the four `task` lines to name the keys physically, staying within 100 characters:
   1. `Split side by side: prefix (Ctrl+b), release, then % (Shift+5)`
   2. `Split top/bottom: prefix (Ctrl+b), release, then " (Shift+')`
   3. `Zoom the current pane: prefix (Ctrl+b), release, then z`
   4. `Unzoom it: prefix (Ctrl+b), release, then z again`

   Rewrite the intro so it explains the prefix in plain terms:
   - Every tmux command key starts with the prefix, `Ctrl+b`: press Ctrl and b together, release both, then press the command key.
   - Don't hold Ctrl for the second key. In many terminals, Ctrl+Shift+T, for example, opens a new tab, and tmux never sees it.
   - Shifted keys like `%` need Shift as usual.

   In the explain texts, write keys the same way: `prefix (Ctrl+b)`, then the key. Checks and solutions don't change.
2. **Status line 2** (`internal/engine`):
   - While the step isn't done: `#[dim]<lesson title> · step <n>/<total> · prefix (Ctrl+b), then T (Shift+t): open lesson`.
   - While the step is done: `#[dim]<lesson title> · step <n>/<total> · #[nodim,bg=yellow,fg=black,bold] next step in <s>s · prefix (Ctrl+b), then Enter: continue now #[default]`. The spaces just inside the badge are padding.

   Lesson text stays escaped as before (`#`, `%`). The style codes are the engine's own, not lesson text, so they are not escaped.
3. **Key binding** (`internal/launcher`, config rendering): add the `bind Enter ...` line above to the generated config.
4. **Reader** (`internal/reader`): any key it mentions in its footer or other generated text is written as `prefix (Ctrl+b)`, then the key. The popup's own Enter behavior is unchanged.
5. **Tests:** update expectations and add the new ones listed in the Test plan.

## Files
- `lessons/01-panes-demo.toml`: task, intro and explain text.
- `lessons/lessons_test.go`: new content rule test.
- `internal/engine/engine.go`, `internal/engine/engine_test.go`: status line 2 text and style.
- `internal/launcher/launcher.go`, `internal/launcher/launcher_test.go`: the Enter binding.
- `internal/reader/reader.go`, plus its test if its expected text changes.
- `e2e/e2e_test.go`: the new key path.

## Acceptance criteria
1. `go build ./...`, `go vet ./...` and `gofmt -l .` (empty output) succeed, and `go test ./...` passes, including e2e.
2. In every `task` of every embedded lesson, each occurrence of "prefix" is followed by ` (Ctrl+b)`. Every task in the demo lesson contains `prefix (Ctrl+b)`. A test in `lessons/` enforces both.
3. Every step of every embedded lesson is still proven: check `0` before the solution, `1` after (the existing test).
4. Engine test: in the not-done state, `status-format[2]` contains `prefix (Ctrl+b), then T (Shift+t): open lesson`. In the done state it contains `#[nodim,bg=yellow,fg=black,bold] next step in ` and `prefix (Ctrl+b), then Enter: continue now`.
5. The rendered config contains the exact `bind Enter if -F ...` line from the Approach (launcher test).
6. E2E, through the outer tmux as in plan 001:
   - After step 1 is done, sending `C-b Enter` shows step 2's task without the popup being opened.
   - On step 2, which isn't done, sending `C-b Enter` shows `Finish this step first` (tmux shows it for about 750 ms, so poll fast enough to catch it). The status still shows step 2/4.
   - The existing popup path (`C-b T`, then Enter) still advances. Keep it for a later step, so both paths are tested.
7. Manual check, done by the user: in their terminal, the countdown badge clearly stands out, and `Ctrl+b Enter` moves on.

## Test plan
- Criterion 1: run the four commands.
- Criterion 2: a new test in `lessons/lessons_test.go` iterating over `LoadAll(lessons.FS)`.
- Criterion 3: the existing `TestEveryStepIsProven`.
- Criterion 4: extend `internal/engine/engine_test.go` (`TestAdvanceFlow` or a new test) with assertions on the option value.
- Criterion 5: extend the launcher config-rendering test.
- Criterion 6: extend `e2e/e2e_test.go` using the existing polling helper. For the 750 ms message, poll about every 50 ms.
- Criterion 7: the lead asks the user at handoff.

## Out of scope
Looking up the session by ID instead of name, glamour's heading style and light-terminal support, keyboard layouts other than US, any new lesson content beyond the text changes above.

## Risks
- **Status line 2 too long for narrow terminals.** It gets cut at the right edge; the badge comes last, so the step count stays visible. Acceptable for now.
- **The 750 ms message is easy to miss in e2e.** Poll quickly. If it proves flaky, assert on it by raising `display-time` in the test's inner server only. Never change the tutorial's config for a test.
- **A wrong-looking style.** The manual check covers it; colors can't be judged by a test.
