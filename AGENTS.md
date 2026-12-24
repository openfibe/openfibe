# OpenFibe repository rules (`AGENTS.md`)

This file is binding for every agent: the planner, the local swarm (`Qwen 4 35B-A3B`), `test_author`, `probe_author`, `judge` and the reviewers.

## 1. Architecture and package boundaries
- Language: **Go** (module `github.com/openfibe/openfibe`, a single static binary without cgo; SQLite through `modernc.org/sqlite`).
- **Library-first:** all business logic lives in `internal/core/...` and **never** depends on `cmd/fibe`, CLI flags, stdout/stderr or ANSI rendering. `cmd/fibe` is a thin shell.
- **Manual DI without code generation (`google/wire` is not used):** narrow interfaces are declared on the consumer side, dependencies are passed explicitly through `New(...)` constructors, the graph is assembled in the composition root (`internal/core/run`); no package-level singletons and no `init()`.
- Every public method of `internal/core` returns **typed structures** (the plan DAG, candidate results, diff hunks, the probe matrix, the judge's JSON verdict, journal rows) — never pre-rendered text.
- The executor boundary: `Executor.Run(ctx, ExecRequest) (ExecResult, error)`.
- **The desktop app `gui/`** is a separate Go module (`github.com/openfibe/openfibe/gui`: Wails 3 with cgo, a React + TypeScript frontend). It holds no product rules — only the bindings of `internal/core` to the window and the rendering. The root module stays cgo-free and never depends on Wails.

## 2. Product invariants that must not be broken
1. **The `RED → GREEN` protocol:** for `bugfix`/`feature` the gate must be **RED** on the base commit with the frozen tests before candidates start. The only exception is an explicit `gate_mode: regression` (refactoring). Direct edits made by the chat orchestrator of the desktop app do not go through this protocol and are never shown as verified; the protocol, the frozen tests and the cross-family judge apply inside the swarm. For direct edits, `required stages passed` only describes the selected task policy and never means `verified`.
2. **Frozen tests (`Hash Lock`):** existing `*_test.go`, `testdata/**` and `--frozen-tests` are pinned by SHA-256. A candidate that changes or deletes them is disqualified at once with `DQ_TEST_TAMPERED`. Only the `test_author` step may replace its own accepted Go tests once before repair, after a confirmed common test error, a fresh RED gate and a new hash lock. Recheck existing eligible patches before selection.
3. **Never pick the winner by `min(diff_lines)`** (11 wrong picks out of 11 in the experiment).
4. **The `Cross-Family` rule:** no checking role (`critic`, `judge`, `probe_author`, `reviewer`) may belong to the same `family` as the author of the code it checks.
5. **A single local critic has no hard `veto`**, and neither do the advisory reviewers (`modes.<mode>.reviewers`): they read the winning patch after the branch is built and never change the status, the winner or the branch. Mandatory task reviewers assess task readiness separately and have no effect on the swarm.
6. **At most 1 paid escalation per swarm run**. Paid test author attempts count toward `max_paid_calls` and do not count as escalations. Mandatory task reviews have their own `max_calls` limit. Paid recovery in chat requires user consent and counts toward the Carry to end limit. Committing to the chat branch is separate from merging. Automatic merging into `dev`/`main` is forbidden.

## 3. Working with specs and decisions
- **Specs are the source of truth.** Before a task is implemented, a change must exist in `openspec/changes/<name>/` (or an up-to-date spec in `openspec/specs/`).
- When implementation or a run reveals a new fact or a limit of the model server, or a contract has to change:
  1. update the spec in `openspec/changes/...` or `openspec/specs/...`,
  2. if a top-level invariant changes, update section 2 of this file,
  3. record the decision and its reason in the change's `proposal.md`.
- Never leave an accepted contract change "only in the chat".
- `D-NNN` in code comments and archived changes refers to the maintainers' decision log, which is not part of this repository.

## 4. Code, tests and Go style
- Only changes that include code must pass `scripts/check-go.sh` locally (default `fast`, Go test result cache allowed). Skip it for changes limited to OpenSpec artifacts, documentation or agent instructions. For PRs into `test`, GitHub Actions runs `scripts/check-go.sh all` on the merge result without reusing test results. Require the `go-full` status check in branch protection for `test`. The script runs `go build`, `go vet` and every test of the root module, with the slowest packages split across processes. Do not run a bare `go test ./...` instead: it is more than twice as slow and comes close to the 10-minute package timeout. In a terminal with a time limit run the parts one by one: `scripts/check-go.sh base`, then `scripts/check-go.sh 1` … `scripts/check-go.sh 8`. A change under `gui/` must also pass `scripts/check-gui.sh` (the root gate does not see that module).
- Deterministic logic (`validator`, `gate`, `gitx`, `selector`, `scheduler`, `store`) is covered by fast unit and integration tests on `t.TempDir()` and `Executor` stubs — **no GPU and no external network**.
- External processes start in their own process group (`Setpgid: true`) and are stopped by a signal to the whole group (`TERM`, then `KILL`) when the `context.Context` is cancelled — no stray child processes.
- Errors are wrapped with `fmt.Errorf("...: %w", err)` and never swallowed.
- **Language.** Messages and error texts shown to the user are written in English: lower-case first letter, no trailing period, the action first (`create worktree directory: %w`). Code comments and specs (`openspec/`) are written in Russian, short and to the point. Texts sent to a model (prompts, tool descriptions and the tools' own error texts) are written in English too; the user's task text, the repository's `AGENTS.md` and skill bodies are passed on as they are. The guard test `cmd/fibe/message_language_test.go` rejects any Cyrillic string literal in non-test code.
