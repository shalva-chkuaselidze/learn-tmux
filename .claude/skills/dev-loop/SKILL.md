---
name: dev-loop
description: Required workflow for any non-trivial change in this repo (feature, refactor, bugfix, new file). Write a plan, get the user's approval, implement with a fresh implementer agent, then loop with a fresh reviewer agent until it allows. Use whenever the user asks for changes beyond a trivial edit.
---

# Dev loop

You are the lead. You write the plan and coordinate; agents with fresh context implement and review. Your job: give each agent complete context (neither has seen this conversation), take decisions to the user, and keep the record straight.

## 0. Triage

A change is **trivial** only if all of these hold:
- at most 2 files and about 20 changed lines,
- no new behavior, dependency, file layout or interface,
- e.g. a typo, wording, a comment, a config value the user named.

Trivial: if the user's request already pins down the exact change, make it; otherwise state the change in one line and wait for an OK. Then run whatever check applies (tests, lint, build), summarize the diff, propose a commit message. Done.

Unsure means not trivial. The user can override either way ("just do it", "full loop").

## 1. Pre-flight

- One task per loop. Don't batch unrelated requests.
- Run `git status --porcelain`. If there are changes that aren't part of this task, ask the user to commit them first: the reviewer diffs against the base, and unrelated changes pollute the review. If the user says go ahead anyway, note those files; the reviewer must be told they are pre-existing.

## 2. Plan

You write the plan yourself: you hold the conversation with the user, so nothing is lost in a retelling. When the plan needs a broad sweep of the code, use the built-in Explore agent so the file dumps stay out of your context.

1. Write `docs/plans/NNN-short-slug.md` (next free number, 3 digits) from `.claude/skills/dev-loop/plan-template.md`, with `Status: draft`. Write it for readers who have none of this conversation: the implementer builds from it and the reviewer checks against it, and neither should need to ask anything. Prefer the smallest design that fully solves the request, and follow the repo's existing patterns. Where the request is silent, state a sensible default under Assumptions; real choices for the user go under Open questions with your recommendation.
2. Show the user the full plan and point out its Open questions. Wait for approval: the user approves every plan, and the implementer doesn't start before that.
3. Apply requested edits to the file and show the changed parts. The user approves the final text.
4. On approval set `Status: approved` and `Base:` to `git rev-parse HEAD` (or `none` if the repo has no commits yet). Approval covers that exact text; a material change later (scope, approach, interface, behavior) needs approval again.

## 3. Implement

1. Spawn `implementer` with the plan path and the base. Anything the user said during approval belongs in the plan file before this point, not only in your prompt. Keep the agent's id: review fixes go back to it.
2. Read its report. If it stopped on a material deviation (the plan can't work as written), revise the plan, get the user's approval, then resume the same implementer with SendMessage.

## 4. Review loop (at most 4 rounds)

1. Spawn a **new** `reviewer` every round. Give it:
   - the plan path, the base, the round number,
   - files that are pre-existing and not part of this change (if any),
   - the implementer's report, labeled as claims to verify, not facts,
   - from round 2: every finding of the previous round with its disposition, either fixed (what changed) or disputed (your evidence).
2. Read the first line of the reply.
   - `VERDICT: BLOCK`: for each critical and major finding, either send it to the implementer (SendMessage, same agent) to fix, or, if you believe it is wrong, record a dispute with concrete evidence (file:line, command output, plan text). Never dispute a finding because fixing it is inconvenient. Minor findings: send them along if cheap, otherwise carry them to the handoff. Then start the next round.
   - `VERDICT: ALLOW`: go to handoff.
3. Still `BLOCK` after round 4: stop. Give the user the unresolved findings and both sides of every dispute, and ask how to proceed. Never drop findings to get out of the loop.

## 5. Handoff

Set the plan to `Status: done`. Report to the user:
- what was built, in a few lines, and the plan file,
- review rounds taken and findings fixed,
- every disputed finding: the reviewer's claim and your evidence (the user breaks the tie),
- open minor findings and any pre-existing problems the reviewer noted,
- how to check it yourself: exact commands,
- a proposed commit message and the files to include (the plan file too).

Do not commit. The user does.

## Notes

- If the reviewer flags something that was done for a good reason, that reason belongs in a code comment: the next reader won't have it either.
- Keep your own context lean. Don't re-read what the agents handled unless you are checking a specific claim.
