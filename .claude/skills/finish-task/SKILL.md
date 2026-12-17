---
name: finish-task
description: Close a punktchen PLAN.md task by walking the Definition of Done from CLAUDE.md §6 — run the checks that match the changed files, verify the acceptance criteria, update docs/PROGRESS.md (and DATA_MODEL §7 / ADRs when needed), then commit the task on the phase branch. Use when the user says a task is done or asks to wrap up, finish, close or commit a task (e.g. "10.1 bitti", "finish task", "/finish-task 10.1"), and before reporting any task as done.
argument-hint: "[task id, e.g. 10.1]"
---

# finish-task

Closes one task of the active phase. The goal: nothing from CLAUDE.md §6 is skipped, and the user gets a short, honest report.

Talk to the user in Turkish. Everything written into the repo (docs, commit message) is English.

## 1. Pin down the task

- Task id: `$ARGUMENTS` if given, otherwise "Next task" in `docs/PROGRESS.md` → "Current status".
- Read that task's row in `docs/PLAN.md` (acceptance criteria) and check it belongs to the **active phase**. If not, stop and ask.
- Look at what changed since the last task commit: `git status --short` and `git diff --stat` against the last `[X.Y]` commit on this branch (`git log --oneline -10`). This decides which checks run.

## 2. Run the checks that match the change

Run from the repo root, exactly as in CLAUDE.md §5. Skip a group only when nothing in its paths changed, and say that you skipped it.

| Changed paths | Checks |
|---|---|
| `backend/**` | `go -C backend vet ./...`, `go -C backend test ./...` (Docker; on "rootless Docker is not supported" retry with `-p 2`), lint in Docker (`golangci/golangci-lint:v2.15.0` command from §5) |
| `api/openapi.yaml`, `backend/db/queries/**` | `go -C backend generate ./...` and `npm --prefix mobile run gen:api`, then `git status --porcelain` must show no unexpected generated diff left uncommitted (CI fails on drift). Never hand-edit files in `backend/gen/` or `mobile/src/api/schema.gen.ts` |
| `mobile/**` | `npm --prefix mobile run typecheck`, `npm --prefix mobile run lint`, `npm --prefix mobile test` (core coverage gate 90 %) |
| `docs/**` only | no code checks; check links and the files named in the docs exist |

Race tests: `go test -race` needs cgo and does not run on this machine; CI runs it. For concurrency changes, run the Docker command from §5 for the touched package.

If a check fails: fix it (it is part of the task), rerun, and mention the fix in the report. Do not commit with a failing check. If the fix is outside the task's scope, stop and ask.

## 3. Acceptance criteria

Go through each criterion in the PLAN.md row and map it to evidence: a test name, a command output, or a manual check.

- Criteria that need the phone (iPhone / Android emulator) cannot be checked by you. List them as **"needs a check on the phone"** with the exact steps for the user. Do not mark them as verified.
- If a criterion is not met, the task is not done: say so and stop before step 4.

## 4. Docs

- `docs/PROGRESS.md`:
  - Task status table: set the row to `done` (or `done, phone check pending` when step 3 left phone checks) with a one-line note of the key result or number.
  - "Current status" → "Next task".
  - New session log entry **on top**, using the template in the file:
    ```
    ### YYYY-MM-DD — task X.Y
    - Done:
    - Tests:
    - New deps (+ why):
    - Data facts found:
    - Next:
    ```
    Use today's date. "New deps: none" when there are none; every added dependency needs its reason (CLAUDE.md rule 4).
- A new fact about VBB / GTFS / WFS data → `docs/DATA_MODEL.md` §7 "Verified facts" (next number).
- A decision → reference the existing ADR, or draft a new one in `docs/adr/` and **ask the user to approve it** before committing. Never edit an accepted ADR without asking.
- Commands added or changed → update CLAUDE.md §5 (and the README if it lists them).

## 5. Commit

- Branch: stay on the current phase branch (one branch and PR per phase). Do not create a new branch, do not merge.
- Stage only the files of this task (no `backend/data/`, GTFS zips, dumps; fixtures under 5 MB).
- Message: `[X.Y] short lowercase summary`, plain, one line (body only when really needed). No `Co-Authored-By`, no "Generated with" lines.
- Push the branch after committing (the phase PR collects every task). If there is no PR yet for the phase, do not open one unasked; mention it in the report.

## 6. Report (Turkish, short)

Three parts, as CLAUDE.md §2 asks:
1. **Ne değişti:** 2–4 bullets.
2. **Nasıl test edildi:** checks that ran (with counts where available), checks skipped and why, phone checks still open.
3. **Sırada ne var:** the next task from PROGRESS.md.
