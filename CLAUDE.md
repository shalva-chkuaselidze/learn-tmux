# learn-tmux

## Project

- Goal: an interactive, extensive terminal tutorial that teaches tmux in chapters, fundamentals first and advanced topics later. Lessons run in real tmux and check what the learner actually did. Lessons also build the learner's own `~/.tmux.conf` step by step. The user is the only learner for now; it may become public later.
- Stack: Go (module `github.com/Cptnprice/learn-tmux`) with Bubble Tea for the UI. Developed against tmux 3.4.

## Commands

- Build: `go build -o bin/learn-tmux ./cmd/learn-tmux`
- Run: `./bin/learn-tmux` from a terminal not inside tmux. Not `go run`: the popup binding stores the binary path, and `go run` deletes its temporary binary.
- Test: `go test ./...`; `go test -short ./...` skips the end-to-end tests.
- Lint/format: `gofmt -l .` must print nothing, and `go vet ./...`.

## Rules

These apply to the lead session and to every subagent.

### Git
- The user does all commits, pushes and merges. Never run git commands that change the index, history, branches or remotes: no `add`, `commit`, `push`, `pull`, `merge`, `rebase`, `cherry-pick`, `revert`, `reset`, `stash`, `checkout`/`switch`, `restore`, `clean`, `rm`, `mv`, `branch -d/-m`, `tag`. Read-only commands (`status`, `diff`, `log`, `show`, `blame`, `rev-parse`) are fine.
- Deny rules in `.claude/settings.json` block these commands. A blocked command means the rule is working; don't look for another way to run it.
- The main branch is `master`. Keep it.
- When work is ready, propose a commit message and the list of files to include; the user commits. Commit subjects start with a lowercase type prefix: `feat:`, `fix:`, `setup:`, `test:`, `docs:`, `refactor:`, `chore:`.

### Changes
- Every non-trivial change goes through the `dev-loop` skill: the lead writes a plan, the user approves it, an implementer agent builds it, a fresh reviewer agent checks it. No implementation starts before the user approves that plan.
- Trivial changes (defined in the skill) may be done directly by the lead.
- Stay inside the approved plan. Problems noticed outside it are reported, not fixed.
- No new dependencies, tools or services unless the approved plan names them.

### Verification and honesty
- Don't say something works unless you ran it and saw it work. Say what you ran and what happened. If you couldn't verify something, say that.
- When tests fail or a step is skipped, say so plainly, with the output.
- Decisions that belong to the user (scope, behavior, trade-offs without a clear winner) are asked, not assumed.

## Roles

- **Lead** (main session): talks to the user, writes the plans in `docs/plans/`, runs the `dev-loop` skill, starts the agents. Does not implement non-trivial changes itself: the user wants implementation done by an agent with fresh context.
- **implementer / reviewer**: defined in `.claude/agents/`. If you are one of them, your agent definition is your workflow; the Rules above still apply.
