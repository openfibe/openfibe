# OpenFibe

`fibe` is a swarm orchestrator for software development. A free local model writes several
candidate solutions in parallel, an objective check throws out the broken ones, and a paid
cloud model is used only to pick the best of what is left. The result is a branch
`fibe/<id>` in status `READY_FOR_REVIEW` plus a structured report. `fibe` never merges
into `dev` or `main` on its own.

It is a single static Go binary: no daemon, no external runtime.

> Status: used by the author on his own repositories. Target repositories must be Go for
> now (test freezing looks for `*_test.go`, probes run through `go test`). CLI messages
> and error texts are currently in Russian.

## What it does differently

- **RED → GREEN protocol.** Before any candidate starts, `fibe` checks that the task's
  test fails on the base commit. A green test suite without a failing test does not count
  as a solution. If there is no such test, the `test_author` step writes and freezes one.
- **Frozen tests.** Existing `*_test.go` files and `testdata/**` are locked by SHA-256.
  A candidate that changes or deletes them is disqualified (`DQ_TEST_TAMPERED`).
- **No "smallest diff wins".** Green candidates are compared by a judge and, on harder
  tasks, by blind probe tests. Picking the smallest diff is deliberately not a rule: in
  the experiment behind this tool it chose wrong 11 times out of 11.
- **Checkers come from a different model family** than the local model that wrote the code.
  One exception: with `--quality` the judge and the extra paid candidate share a family.
- **Isolation in `git worktree`.** Each candidate works in its own working copy and looks
  at the task through its own lens (`surgical`, `contract`, `boundary`).
- **A hard cap on paid calls** per task, with at most one paid escalation.
- **Decision journal.** Every run is recorded in SQLite; `fibe report` shows how often the
  judge rejected a green gate and when escalation was needed.

## Requirements

- Go 1.27+ and `git`.
- **A local model** behind HTTP: a server that answers `GET /v1/models` and
  `POST /v1/messages` (Anthropic Messages API).
- **The paid lane** is the `claude` CLI with a subscription. The judge, the probe author,
  the planner and escalation go through it; the test author falls back to it.
- The local lane has two executors:
  - `cli` (default) — candidates run through `claude -p --bare`, so the same CLI is needed;
  - `native` — a built-in agent loop; candidates need no external CLI.

  On the reference set of 12 tasks both executors produced the same result
  (`experiment/results/bench-v1b/`).

Without the `claude` CLI only `fibe run --cheap` with the `native` executor works.
`fibe doctor` still reports the missing CLI as a failure.

## Quick start

```sh
go build -o fibe ./cmd/fibe

# profiles: the shared config, or .fibe/profiles.yaml in the target repository
mkdir -p ~/.config/fibe
cp examples/profiles.native.yaml ~/.config/fibe/profiles.yaml   # or profiles.cli.yaml

# from the root of the target repository
echo ".fibe/" >> .gitignore   # run artifacts must not be committed, see "Security model"
fibe doctor                   # are the local model, the CLI and the gate in place?
```

`fibe doctor` runs the gate command in your main working copy.

A task is a description file plus a test that fails right now:

```sh
fibe run --id fix-parser \
  --spec task.md \
  --frozen-tests internal/parser/parser_test.go \
  --gate "go build ./... && go vet ./... && go test -count=1 ./..."
```

You get the branch `fibe/fix-parser` (one commit with the solution, a second one with the
probes that passed) and the directory `.fibe/runs/fix-parser/` with candidate patches,
gate logs and `report.json`. A human reviews and merges the branch.

## Commands

| Command | What it does |
|---|---|
| `fibe run` | Runs the swarm on a ready task, without a planner. |
| `fibe plan "<task>"` | The paid planner builds and validates a plan. |
| `fibe do "<task>"` | Plan and run; `--plan <file>` executes a saved plan. |
| `fibe select <id>` | Repeats the judge's choice from the artifacts of a run. |
| `fibe doctor` | Checks the local model, the CLI and the gate. |
| `fibe bench` | Runs a task set and compares it with a baseline (`fibe bench compare`). |
| `fibe report` | Journal statistics by task class and model. |
| `fibe skills` | Lists the `SKILL.md` files found, their triggers and `allow_shell` status. |

Flags: `fibe <command> -h`. Most commands accept `--json`.

**Cost slider** (for `fibe run`): `--cheap` — 2 candidates, no judge, no paid calls;
`--balanced` (default) — 3 candidates and a judge; `--quality` — adds a paid candidate
and always runs probes. `fibe plan` and `fibe do` call the paid planner on every slider
setting, including `--cheap`.

**Statuses and exit codes of `fibe run`:** `READY_FOR_REVIEW` and
`READY_FOR_REVIEW_UNJUDGED` — 0; `NEEDS_HUMAN` and errors — 1; `JUDGE_UNAVAILABLE` — 3
(the choice can be repeated with `fibe select`); `INTERRUPTED` — 130.

## Configuration

Profiles are read in layers: `~/.config/fibe/profiles.yaml`, then
`<repository>/.fibe/profiles.yaml` on top of it. Examples are in [examples/](examples/):

- [profiles.native.yaml](examples/profiles.native.yaml) — local lane on the built-in executor;
- [profiles.cli.yaml](examples/profiles.cli.yaml) — local lane through `claude -p --bare`.

Skills in the Agent Skills format (`SKILL.md`) are looked up in `~/.claude/skills`,
`<repository>/.agents/skills` and `<repository>/.claude/skills`. Candidate lenses and
checker roles are built into the binary; there are no role files yet.

The journal lives in `~/.local/share/fibe/journal.db`; the `FIBE_JOURNAL` variable
overrides the path.

## Security model

`fibe` runs model-written code on your machine. The guardrails below protect against an
agent's **mistakes**, not against **hostile** code. There is no OS sandbox yet.

**Always in place**

- A candidate works in a separate `git worktree`.
- Frozen tests are verified by SHA-256.
- Shell snippets in skills (`` !`command` ``) are replaced with a stub by default. They
  can be allowed only in the shared config (`skills.allow_shell`) and only for skills
  from `~/.claude/skills`; a skill from the repository never gets that permission.
- External processes run in their own process group and are killed as a group on
  cancellation or timeout.
- No automatic merge and no `git push`.

**The built-in executor (`native`)** adds, for its **file tools** (`read_file`,
`write_file`, `edit_file`, `grep`, `glob`):

- paths cannot leave the working copy; no writes into `.git` or through symlinks;
- secret files cannot be read or edited: `.env`, `.env.*`, `*.pem`, `*.key`, `id_rsa*`,
  `id_ed25519*`, `id_ecdsa*`. `write_file` can still overwrite such a file as a whole.

Its `terminal` tool runs a command without a shell and only from an allowlist (`go`,
`gofmt`, `ls`, `cat`, `grep`, `rg`, `find`, `head`, `tail`, `wc`,
`git diff|status|log|show`). Command chaining (`;`, `&&`, `|`, `>`) and dangerous `find`
flags are rejected. **Arguments are not checked.** So through `terminal` the model can
still:

- read a secret file or any file outside the working copy (`cat .env`, `cat /abs/path`);
- write outside the tools' rules (`go build -o .git/hooks/pre-commit`);
- reach the network and run third-party code (`go get`, `go run pkg@version`).

**The `cli` executor** relies on the limits of `claude` itself. `fibe` passes it lists of
allowed tools (file edits, `go`, read-only shell commands) and denied ones (`git commit`,
`push`, `checkout`, `reset`, `stash`, `switch`, `clean`). `fibe` adds **no** secret-file
filter and **no** path check for it, and `find -exec` / `find -delete` are not blocked.

**Not protected at all**

- **The gate and `go test` execute candidate code with your user's rights and with
  network access.** A test written by the model can read any of your files and send them
  anywhere.
- **The target repository's own configuration is trusted.** Its `.fibe/profiles.yaml`
  overrides the shared config (except `allow_shell`): `gate_cmd` is an arbitrary shell
  command, `program` replaces the `claude` binary, `base_url` decides where code and task
  text are sent. `fibe doctor` runs `gate_cmd` in the main working copy. The paid lane
  also loads the repository's `.claude/settings.json` (hooks and permissions included).
- The task text, skills and repository code all end up in prompts. Someone else's
  repository or skill may carry a planted instruction for the model.
- **Run artifacts may contain secrets.** `.fibe/runs/<id>/` stores candidate transcripts
  with raw `terminal` output. `fibe` does not add `.fibe/` to `.gitignore` for you.
- **Code and task text go to the paid model** whenever the paid lane is used: the judge,
  the probe author, the test author (as a fallback, or always with `--quality`), the
  planner, escalation, the paid candidate of
  `--quality`, and `fibe select`. Only `fibe run --cheap` sends nothing there.

**Bottom line.** Run `fibe` on your own, trusted repositories. For someone else's code or
skills, wrap the whole run in a container or a virtual machine with no network and no
access to your secrets. A built-in `--sandbox` profile is planned but not implemented.

## For developers

- Project check: `go build ./... && go vet ./... && go test -count=1 ./...` — needs no GPU
  and no network.
- All logic lives in `internal/core`; `cmd/fibe` is a thin shell. Rules are in
  [AGENTS.md](AGENTS.md).
- Behaviour is described by the specifications in [openspec/specs/](openspec/specs/).

## License

[Apache-2.0](LICENSE). Copyright 2026 The OpenFibe Authors, see [NOTICE](NOTICE).
