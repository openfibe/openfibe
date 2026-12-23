# OpenFibe: full reference

## Required code review

In Tasks, choose **Published branch** to verify the server branch against HEAD,
or **Local commit** to review without pushing or contacting a Git remote.
Save a changed target first. Then authorize sending the diff from the task base
to HEAD to both external reviewers and save the policy. Uncommitted edits stay
out of the diff. Switching targets clears consent and invalidates the reports,
even if you switch back. Paid calls still count against the same stage limit.
Use **Run review** to request missing reports. Resolve Critical and Important
findings in a new commit before requesting another review.

## Spec review settings

Set two distinct reviewer profiles in `~/.config/fibe/app.yaml` only.
Project profiles cannot override this setting. Omitting the block selects no pair.
The separate call limit defaults to four and must be at least two.
Choose two paid API profiles with distinct models and families. Command-line
profiles cannot provide the required isolation. Only the app settings can
raise the limit. Neither the swarm budget nor the code review budget pays
for these requests.

Writing or validating a plan makes no review calls. Choose **Spec review** in
Build before implementing a change. An explicit `openspec apply A`, loading
the apply skill, the `implement_spec` tool and **Carry to end** also start
the selection process. Free-form instructions depend on the orchestrator
calling the tool. Auto uses Build for a selected change. Fast local execution
is unavailable while the change is selected.

If B replaced an API after you planned A, check that the chat copy includes
the tip of the local integration branch containing B. OpenFibe checks local
refs only. Update the copy yourself if it has fallen behind. Choose direct
execution for the working files or swarm for the committed base. List the
families of every plan author, including your own edits as `human`. Inspect the
files and recipients, add any missing code and tests, and preview again.
An empty branch in a shared folder means there is no Git base.

**Send shown files to both external reviewers** authorizes one attempt.
Each started request consumes a call, including failures and unknown outcomes.
Two approvals of the same inputs are required. Fix Important or Critical
findings before retrying. Changing task checkboxes alone does not resolve
findings. Carry to end waits for a clean copy. Preview and confirm the plan
commit separately, then explicitly request another review. Stop work before
cancelling an implementation. After a restart check the pending request and
remaining budget before retrying.

## Finishing an OpenSpec change

Carry to end checks the whole change after the last item. Set the task base
to the chat's original commit. Include a required command and two independent
code reviewers. Allow the source documents, dated archive and affected
`openspec/specs` files in the task paths. Resolve outstanding local files,
including secrets. The task must pass the required stages for the reviewed
commit. A mandatory finding requires a new commit and two fresh reports.

In Settings, select the absolute OpenSpec executable and, for npm, the Node
executable. Inspect and confirm the installation once for all chats. You can
also do this when Carry to end pauses for archive permission. OpenFibe checks
the installation against the current project before each CLI invocation.
A changed installation requires confirmation again. The trusted CLI runs
in an isolated copy. Errors and new strict warnings block archival.
The archive has its own commit directly after the reviewed commit.
Use **Preview local merge** to inspect the expected and actual target.
Local `dev` takes priority over the saved parent branch. Open the target in
the source folder, resolve local changes and refresh the preview before
confirming a fast-forward. Publication and cleanup remain separate actions.

```yaml
spec_review:
  reviewers: [deepseek, astra]
  max_calls: 4
```


The short introduction is in the [README](../README.md). This page covers everything else:
installation details, commands, configuration, toolchains, the benchmark and the security model.

`fibe` is a swarm orchestrator for software development. A free local model writes several
candidate solutions in parallel, an objective check throws out the broken ones, and a paid
cloud model is used only to pick the best of what is left. The result is a branch
`fibe/<id>` in status `READY_FOR_REVIEW` plus a structured report. `fibe` never merges
into `dev` or `main` on its own.

It is a single static Go binary: no daemon, no external runtime.

> Status: used by the author on his own repositories. Target repositories can be Go,
> Node.js, Python or Rust, or any other language with an explicit toolchain, which the
> app's orchestrator can propose (see “Toolchains”); probe tests work only for Go. CLI messages, error texts and the prompts
> sent to models are in English.

## What it does differently

- **RED → GREEN protocol.** Before any candidate starts, `fibe` checks that the task's
  test fails on the base commit. A green test suite without a failing test does not count
  as a solution. If there is no such test, the `test_author` step writes and freezes one.
- **Frozen tests.** Existing test files of the project's toolchain (`*_test.go` and
  `testdata/**` for Go) are locked by SHA-256.
  A candidate that changes or deletes them is disqualified (`DQ_TEST_TAMPERED`).
  Candidates and the planner are told so: new tests go into new files.
- **No "smallest diff wins".** Green candidates are compared by a judge and, on harder
  tasks, by blind probe tests. Picking the smallest diff is deliberately not a rule: in
  the experiment behind this tool it chose wrong 11 times out of 11.
- **Checkers come from a different model family** than the model that wrote the code. With
  `--quality` the judge and the probes see only the local candidates, never the paid one.
- **Isolation in `git worktree`.** Each candidate works in a separate working copy
  without exchanging messages with the others. Each solves the full task. The first
  four local candidates focus on a targeted fix (`surgical`), caller expectations
  (`contract`), edge cases (`boundary`) and simple code (`simplicity`), in that order.
  Candidates five and six focus on recovery from failures (`reliability`) and trust
  boundaries (`security`). Seven and eight focus on module responsibilities
  (`architecture`) and resource use (`performance`). The order repeats for `-n` above
  eight. The model's `optimal_jobs` setting limits how many can run at once.
- **A hard cap on paid calls** per task, with at most one paid escalation.
- **Decision journal.** Every run is recorded in SQLite; `fibe report` shows how often the
  judge rejected a green gate and when escalation was needed.

## Requirements

- `git`, plus the project's own toolchain (`go`, `npm`, `python`, `cargo` or whatever
  the check command needs). Building `fibe` from source needs Go 1.27+.
- **A local model** behind HTTP: a server that answers `GET /v1/models` and
  `POST /v1/messages` (Anthropic Messages API).
- **The paid lane** is the `claude` CLI with a Claude subscription or the `codex` CLI with a
  ChatGPT subscription (see “ChatGPT subscription”). The judge, the probe author, the planner
  and escalation go through it; the test author falls back to it.
- The local lane has two executors:
  - `native` (default) — a built-in agent loop; candidates need no external CLI;
  - `cli` — candidates run through `claude -p --bare`, so the same CLI is needed. Set
    `executor: cli` in the profile to use it; a local profile with its own `program` uses it
    by default.

  On the reference set of 12 tasks both executors produced the same result
  (`experiment/results/bench-v1b/`, measured with the earlier Russian prompts).

- Optional: Docker (or Podman) and a Go image, for `--sandbox`.

Without a paid CLI only `fibe run --cheap` and `fibe bench --cheap` with the `native`
executor work. Check that setup with `fibe doctor --cheap`; plain `fibe doctor` reports the
missing CLI as a failure.

## Quick start

Every [release](https://github.com/openfibe/openfibe/releases) has ready-made archives for macOS
and Linux and their SHA-256 sums in `checksums.txt`. The platform is one of `linux_amd64`,
`linux_arm64`, `darwin_amd64` (Intel Mac) and `darwin_arm64` (Apple silicon):

```sh
version=0.3.0 platform=linux_amd64
url=https://github.com/openfibe/openfibe/releases/download/v$version
curl -fLO "$url/fibe_${version}_$platform.tar.gz"
curl -fLO "$url/checksums.txt"
shasum -a 256 --ignore-missing -c checksums.txt
tar -xzf "fibe_${version}_$platform.tar.gz"
"fibe_${version}_$platform/fibe" version
```

If your Linux has no `shasum`, check the sum with `grep "$platform" checksums.txt | sha256sum -c`.

Move `fibe` from the unpacked directory to a directory on your `PATH`. The macOS binaries are not
notarized: if you downloaded the archive with a browser, macOS blocks the first start until you
run `xattr -d com.apple.quarantine fibe`. Windows is not supported.

With Go you can install it into `$(go env GOPATH)/bin` instead:

```sh
go install github.com/openfibe/openfibe/cmd/fibe@latest
```

Or build it from a clone: `go build -o fibe ./cmd/fibe`. The example profiles used below are in
[examples/](../examples/) of this repository and in every archive.

```sh
# profiles: the shared config, or .fibe/profiles.yaml in the target repository
mkdir -p ~/.config/fibe
cp examples/profiles.native.yaml ~/.config/fibe/profiles.yaml   # or profiles.cli.yaml

# from the root of the target repository
fibe doctor   # are the local model, the CLI and the gate in place?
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
gate logs and `report.json`. If the run wrote blind probes, `probes/` keeps the text of every
probe, also of those that failed, and the output of each failed cell (`<probe>.c<N>.log`);
a run without probes leaves the files of the previous one there. `go ./...` skips this
directory, but `gofmt -l .` does not. A human reviews and merges the branch. `fibe` makes
these commits without your git hooks and without a signature: if your repository needs
either, commit the result again yourself before you merge it.

You can start `fibe` from a git hook or a git alias. It finds the repository by the current
directory and ignores the repository address that git passes in the environment (`GIT_DIR`,
`GIT_INDEX_FILE` and similar), so neither the swarm nor your tests touch your index. A
repository that is set only through `GIT_DIR`, without a `.git`, is not supported.

## Desktop app

OpenFibe also comes as a desktop app. It is a window over the same core as `fibe`: you chat
with an orchestrator model (the local one, `claude` or a model behind a service API), and it
reads and edits the project and starts the swarm; it asks before it runs a command unless you
allowed it. The app also shows files, diffs and runs, rolls back the chat's edits and has a
settings screen. It reads the same profiles and writes the same run journal as `fibe`. The app
is a separate download: `fibe` works without it.

A project is any folder; it does not have to be a git repository. The `git` program itself must
be installed: the app keeps its rollback copies with it, and without `git` a chat can only read
files. The swarm works from a commit, so when you hand it a task in a folder without a
repository, the app explains why, shows the files of the first commit and creates both if you
agree. Files that may hold secrets, dependencies and files over 10 MiB are left out.

**Each chat works in its own copy.** A new chat in a Git project starts automatically
from the latest commit on the first local branch available in this order — `dev`, `main`,
then `master`. OpenFibe uses local commits only, even when you have a different branch
checked out. If none of these branches exists locally, the app shows an error.
Create one of them with a commit and start the chat again.

Each chat gets a separate worktree on its own branch, `fibe/session-<chat id>`.
The bar above the input shows the starting branch and commit along with the copy's
folder and branch. Files, Search, Changes and Runs use the active chat's copy.
A later commit on the base branch only affects new chats.

- **Your local edits.** A new chat leaves staged, unstaged and untracked files in the
  original folder. It keeps your checkout and index intact. An older chat without a
  copy or a fork with local changes in its parent can still ask which edits to copy.
  Selected files use their content on disk and stay unstaged. Secrets, ignored files,
  symbolic links and Git and OpenFibe metadata stay out of the copy.
- **Bringing the result back.** *Review changes for the project* shows what the chat changed
  since its copy was made or since the last transfer: commits on the chat's branch, unsaved
  edits and new files. *Apply* writes them to the project folder as unstaged edits, without a
  commit, a branch switch or a change to the index. If a file in the project folder changed in
  the meantime, or the branch or `HEAD` moved after the review, nothing is written and the app
  names the reason. If writing stops halfway, the files already written go back to what they
  were; if the app quits halfway, the chat stays blocked until you check the transfer, and a
  file changed by someone else is kept in both versions. The next review shows only new
  changes.
- **The swarm** started from a chat works from the copy's `HEAD`; its result is applied to the
  copy, and you bring it to the project with *Apply* like any other change. A run made before
  the copy existed cannot be applied to it.
- **Rollback and fork** work inside the copy. Files from before the copy existed cannot be
  rolled back (the chat part can), and rolling back after a transfer does not touch the project
  folder: the reverse change shows up in the next review. A fork gets its own copy, made from
  the parent chat's copy, and *Apply* in a fork writes to the parent chat's copy, which the
  dialog names; from there the parent brings it to the project. The parent's copy cannot be
  removed while a fork's copy exists, and a fork does not apply while the parent is busy.
- **Removing a copy.** Closing a tab, deleting a chat or cleaning up swarm runs never removes a
  copy. *Remove the copy* (in the chat, or in the Copies panel, which also lists copies of
  deleted chats) asks first, keeps the branch and the chat history, and refuses while the chat
  runs, waits for you, has an active swarm run or an unchecked transfer, or while the copy has
  changed, staged, new or ignored files of yours.
- **What is shared.** The copies share the repository's objects, branches, tags and settings,
  the machine's ports and running processes. Isolation covers files and the index only; command
  approval and the sandbox work as before. A copy also needs its own dependencies and caches if
  the project keeps them in the working tree.

If the copy's folder disappears or another repository takes its place, the chat keeps its
history but does not run, and it never falls back to the project folder. A copy whose folder
is gone can still be removed from the Copies panel: the app forgets it and keeps the branch. In a folder without a
repository, chats share the folder and change it one at a time, as before; if `git` is not
installed and the folder holds a repository, chats wait until `git` is installed.

Releases since `v0.3.0` have an app archive for each platform next to the `fibe` ones, with
the sums in the same `checksums.txt`:

```sh
version=0.3.0 platform=darwin_arm64
url=https://github.com/openfibe/openfibe/releases/download/v$version
curl -fLO "$url/fibe-app_${version}_$platform.tar.gz"
curl -fLO "$url/checksums.txt"
shasum -a 256 --ignore-missing -c checksums.txt
tar -xzf "fibe-app_${version}_$platform.tar.gz"
```

**macOS 13 or newer.** The archive has `OpenFibe.app`. The app is signed ad hoc and not
notarized, so macOS refuses to open it after a download with a browser. Remove the quarantine
flag, move the app to `Applications` (in place of an older copy, if there is one) and start it:

```sh
xattr -dr com.apple.quarantine "fibe-app_${version}_$platform/OpenFibe.app"
rm -rf /Applications/OpenFibe.app
mv "fibe-app_${version}_$platform/OpenFibe.app" /Applications/
open /Applications/OpenFibe.app
```

**Linux** (`linux_amd64` or `linux_arm64`) needs glibc 2.39 or newer, GTK 4 and
WebKitGTK 6.0. That means Ubuntu 24.04, Debian 13 or Fedora 40 and newer. On Debian and Ubuntu,
install the libraries with:

```sh
sudo apt install libgtk-4-1 libwebkitgtk-6.0-4
```

On Fedora, use `sudo dnf install gtk4 webkitgtk6.0`. Then check the binary and move it to a
directory on your `PATH`:

```sh
"fibe-app_${version}_$platform/fibe-app" --version
mkdir -p ~/.local/bin
mv "fibe-app_${version}_$platform/fibe-app" ~/.local/bin/
```

Start it with `fibe-app`. The app finds `git`, `claude` and your toolchains the same way your
login shell does, so it needs nothing beyond what `fibe` needs.

**The app's data.** The app keeps the following; `fibe` uses none of it.

| What | Where |
|---|---|
| Chat history | `~/.local/share/fibe/sessions.db` (`FIBE_SESSIONS` overrides it) |
| Snapshots for rollback | `~/.local/share/fibe/snapshots/` (`FIBE_SNAPSHOTS`) |
| Chat copies (git worktrees) | `worktrees/` next to the chat history: `~/.local/share/fibe/worktrees/` |
| App settings | `~/.config/fibe/app.yaml` |
| API keys | macOS: keychain items named `OpenFibe API key`; Linux: `~/.config/fibe/api-keys.yaml` |
| Web view cache | macOS: `~/Library/WebKit/dev.openfibe.app`, `~/Library/Caches/dev.openfibe.app`; Linux: `~/.local/share/fibe-app`, `~/.cache/fibe-app` |
| Notification settings (Linux) | `~/.config/OpenFibe` |

To delete the app and its data, quit it first. On macOS:

```sh
rm -rf /Applications/OpenFibe.app ~/.local/share/fibe/snapshots ~/.config/fibe/app.yaml
rm -f ~/.local/share/fibe/sessions.db ~/.local/share/fibe/sessions.db-journal
rm -rf ~/Library/WebKit/dev.openfibe.app ~/Library/Caches/dev.openfibe.app
while security delete-generic-password -s "OpenFibe API key" >/dev/null 2>&1; do :; done
```

On Linux:

```sh
rm -rf ~/.local/bin/fibe-app ~/.local/share/fibe/snapshots ~/.config/fibe/app.yaml ~/.config/fibe/api-keys.yaml
rm -f ~/.local/share/fibe/sessions.db ~/.local/share/fibe/sessions.db-journal
rm -rf ~/.local/share/fibe-app ~/.cache/fibe-app ~/.config/OpenFibe
```

`profiles.yaml` and the run journal `~/.local/share/fibe/journal.db` belong to `fibe` and stay.

Chat copies are git worktrees of your projects, so remove them before the app's data, and
only after you brought back what you need: in each project run `git worktree list`, then
`git worktree remove -f -f <path>` for every path under `~/.local/share/fibe/worktrees/` (the
copies are locked, and a locked worktree needs `-f` twice). The
chats' branches `fibe/session-*` stay; delete them with `git branch -D` when you no longer need
them.

## Commands

| Command | What it does |
|---|---|
| `fibe run` | Runs the swarm on a ready task, without a planner. |
| `fibe plan "<task>"` | The paid planner builds and validates a plan. |
| `fibe do "<task>"` | Plan and run; `--plan <file>` executes a saved plan. |
| `fibe select <id>` | Repeats the judge's choice from the artifacts of a run. |
| `fibe doctor` | Checks the local model, the CLI and the gate; `--cheap` — only what `--cheap` runs need. |
| `fibe bench` | Runs a task set and compares it with a baseline (`fibe bench compare`). |
| `fibe report` | Journal statistics by task class and model. |
| `fibe skills` | Lists the `SKILL.md` files found, their triggers and `allow_shell` status. |
| `fibe version` | Version, platform and Go version of the binary. |

Flags: `fibe <command> -h`. Most commands accept `--json`. `fibe run`, `fibe do`,
`fibe bench` and `fibe doctor` accept `--sandbox` (see “Security model”).

**Cost slider** (for `fibe run`): `--cheap` — 2 candidates, no judge, no paid calls;
`--balanced` (default) — 3 candidates and a judge; `--quality` — adds a paid candidate
and always runs probes. The paid candidate is an escalation made in advance: it is taken
only if it passes the gate and no local candidate is accepted, and no judge reviews it.
In `--cheap`, the first three preferences among distinct passing solutions are `contract`,
`boundary` and `surgical`. The other five follow in assignment order.
`report.json` then gives the reason in `paid_pick` (`no_green`, `judge_rejected` or
`not_judged`). `fibe plan` and `fibe do` call the paid planner on every slider setting,
including `--cheap`. The numbers above are the defaults; the `modes` section of the
shared config changes them (see “Configuration”). `-n` and `--probes` still win over it.

**Advisory reviewers** (off by default): up to three profiles in `modes.balanced.reviewers`
or `modes.quality.reviewers` read the winning patch after the branch `fibe/<id>` is built.
They work in parallel, read-only, each in its own copy of the base commit, and have no veto:
the status, the winner and the branch stay as they are. A reviewer of the author's family is
skipped. Paid reviewers spend what is left of `max_paid_calls` in the order of the list; when
nothing is left, the rest are skipped. A reviewer can be a profile of `kind: api` (GLM, Gemini
and others); its key is the one saved in the desktop app's settings. Set `context_window` in
such a profile, otherwise a long review may fail when the service's window is full. The
answers are in `reviews` of `report.json` (`state`: `done`, `failed`, `timed_out`, `skipped`
or `interrupted`) and in the summary. `fibe select` calls the reviewers too,
`fibe bench` never does.

**Statuses and exit codes of `fibe run`:** `READY_FOR_REVIEW` and
`READY_FOR_REVIEW_UNJUDGED` — 0; `NEEDS_HUMAN` and errors — 1; `JUDGE_UNAVAILABLE` — 3
(the choice can be repeated with `fibe select`); `INTERRUPTED` — 130. If you interrupt the
run while advisory reviewers work, the exit code is 130 too, but the branch is ready and the
status stays `READY_FOR_REVIEW`.

If a run is interrupted after a paid candidate or the escalation has already answered,
its patch is not lost: it is saved as `cN.patch` (or `escalate.patch`) in
`.fibe/runs/<id>/`, the unfinished gate is marked `gate_interrupted` in `report.json`,
and the summary prints the path. The patch has not passed the gate — check it by hand.

**Exit codes of `fibe bench`:** 0 — the set ran (with a baseline: no regression);
4 — regression against the baseline; 1 — the benchmark itself failed, including a stop
because the local model server became unavailable (`stand_unavailable` in `bench.json`;
the message lists the tasks left for `--only`, and the rerun needs a new `--out`);
2 — usage errors; 130 — interrupted. A failed task alone does not change the exit code.

## Configuration

Profiles are read in layers: `~/.config/fibe/profiles.yaml`, then
`<repository>/.fibe/profiles.yaml` on top of it. Examples are in [examples/](../examples/):

- [profiles.native.yaml](../examples/profiles.native.yaml) — local lane on the built-in executor;
- [profiles.cli.yaml](../examples/profiles.cli.yaml) — local lane through `claude -p --bare`.

`lane` says who pays: `free` or `paid`. Without it, a `local_stand` profile is `free` and any
other one is `paid`. A profile that runs your `claude` CLI cannot be `free`, and
`default_local` cannot name a `paid` profile: `fibe` refuses to load such a config.

### ChatGPT subscription

A `kind: codex_sub` profile uses your ChatGPT plan through OpenAI's `codex` program, the way a
`claude_sub` profile uses `claude`. It can hold every paid role of the swarm, review the
winning patch and lead a chat in the desktop app:

```yaml
profiles:
  gpt:
    kind: codex_sub
    model: gpt-6        # optional: without it codex picks the model
    timeout_min: 15
```

- **Program.** `fibe` looks for `codex` in `PATH`, then, on macOS, inside the ChatGPT app in
  `/Applications` and `~/Applications`. `program` names another one. Checked with
  `codex-cli 0.178.0-alpha.5`; an older program may refuse a parameter, and `fibe` shows its
  message.
- **Sign-in.** Run `codex login` and choose ChatGPT. Before every run `fibe` asks `codex` how it
  is signed in and refuses anything but ChatGPT, an API key included. `OPENAI_API_KEY` and
  `CODEX_API_KEY` are not passed to it, so the plan is never swapped for API billing. `fibe`
  does not read or change the sign-in itself.
- **Tools.** The model gets the tools of `fibe`, not those of `codex`: the same secret files,
  path limits, command list and sandbox as the built-in executor. `codex` itself runs read-only.
  Its hooks, plugins, skills and MCP servers, and the repository's `.codex/config.toml`, do not
  apply. One file still does: your personal `AGENTS.md` in the `codex` directory, `codex` has no
  switch for it.
- **Family** is `gpt` unless you set it. `base_url`, `format` and `web_search: true` are errors in
  such a profile. The model has no web search; `web_fetch` works.
- **Limits.** Runs spend the limits of your plan. OpenAI recommends an API key for automation; a
  subscription is meant for your own work on your own machine.
- `fibe doctor`, the `Check` button and the list of models in the app do not call a model.

A `fibe` released before `codex_sub` refuses a config with such a profile.

A `kind: api` profile is a model behind a service API. It leads a chat in the desktop app or
works as an advisory reviewer (`modes.<mode>.reviewers`); the swarm gives it no other role:
- `fibe` refuses a config where `default_local`, `default_paid` or a mode's `local` or
  `paid` names such a profile;
- it can be the orchestrator: `modes.<mode>.orchestrator` or the app's setting for new
  chats;
- it may be set only in the shared config.

The profile needs `base_url` and `model`. `format` is `anthropic` (Anthropic Messages, the
default) or `openai` (Chat Completions). `lane` is `paid` unless you set `free` for your own
server.

```yaml
profiles:
  glm:
    kind: api
    base_url: https://api.z.ai/api/anthropic
    model: glm-5
    family: glm
  ollama:
    kind: api
    format: openai
    base_url: http://127.0.0.1:11434/v1
    model: qwen3
    family: qwen
    lane: free
```

The API key is not part of the config. The app's settings screen stores it in the macOS
keychain, or on other systems in `~/.config/fibe/api-keys.yaml` with mode `0600`. The key
belongs to the service address (scheme, host and port) and is sent only there. The settings
screen offers ready services: Anthropic, Z.ai, DeepSeek, Moonshot, OpenAI, Google Gemini,
OpenRouter and OpenCode Go.

To add such a model in the app, open Settings → Models → `Add API model`, choose the service,
paste the key and press `Show models`, then pick a model from the list. The app fills in the
profile name, the family and the context window; they can be changed under `Advanced`. For the
next model of the same service the list opens at once.

A local model needs only the server address: `Add local model`, the address, `Show models`,
the model. The name, the family and the context window come from the server's answer. Raise
`Parallel jobs` under `Advanced` if the server can handle concurrent work.
The value applies to all models on this stand, including new ones after a model switch.
An explicit per-model value wins. With neither value, OpenFibe uses one slot and warns.
Existing profile limits now also apply when the model ID changes.

```yaml
profiles:
  basalt:
    kind: local_stand
    lane: free
    base_url: http://127.0.0.1:8004
    optimal_jobs: 3
    models:
      qwen/qwen3.8-flash-next:
        optimal_jobs: 1
```

The run card and Agents panel show occupied slots and waits. A candidate holds its
slot through its gate. A separate project command queue can delay the gate.
The `timing` section of `report.json` records milliseconds from run start and
per-attempt durations. Nested and concurrent durations overlap. For example, a
`command` lasting 240000 ms between requests explains a four-minute gap.
Missing measurements for external executors are unknown.

Set `OPENFIBE_SWARM_DIAGNOSTICS=1` before starting OpenFibe to create a private
`timing.jsonl` in each new run directory. Match start and end by run and id,
then use phase, role, index, attempt, parent and offset_ms to reconstruct the
timeline. The file excludes prompts, arguments, paths and output. Recording
stops at 16 MiB. A partial log leaves the run and its checks intact.

For Claude, `Add Claude model` asks only which model to
use. `Add ChatGPT model` takes the list from `codex`; if `codex` is missing or not signed in, the
form says what to do. The first local model and the first Claude or ChatGPT model become the
defaults.

### Choosing how to run a task

Desktop chats always use Build. On startup, the app switches saved Plan chats to
Build and keeps their permission settings. It ignores the legacy `new_chat_mode`
setting. Use the execution selector for the next Send. The price slider still
controls full swarm runs.

| Choice | Behavior | Paid calls |
| --- | --- | --- |
| Auto | A free local profile assesses eligible text requests. A small styling, label or documentation edit can run locally. Other requests use regular chat. | Regular chat may use paid models |
| Local | One free local profile, one attempt, up to 15 editing replies. An unavailable profile or unsupported task stops here. | 0 |
| Chat | Use the selected chat model directly. | Depends on the selected profile |
| Hand to swarm | Review the task and confirm a full run. | Cheap, Balanced or Power ceiling |

Local work requires an isolated clean chat copy, known checks and a bounded
set of tracked files. Attachments, active task policies and Carry to end use
the regular workflow, as do requests that trigger project skills.
The local worker edits a temporary copy. It runs the subproject setup and
checks, including any mandatory root gate. The card reports the routing
request separately from editing replies. The command
approval settings still apply. The Local card shows the profile, file list,
time, token usage and command results. Expand Review changes and choose
Apply to chat copy. The source project requires a separate transfer.
Passing existing checks does not establish RED → GREEN or independent review.
After failure, Propose full swarm opens a confirmation card. No paid
continuation starts on its own. If the base changes, Run local task again
starts a fresh local attempt. After a restart, an unfinished application
rolls back known patch changes. Conflicting edits require manual inspection. Local application requires
hard links and atomic file exchange (Linux or macOS on a compatible file
system). The previous files stay in the chat copy under
`.fibe/local-apply-*/` until the copy is removed. This preserves late
writes from editors that still have the previous files open.
On Linux, Local declines a sticky-directory edit if a restricted user
namespace makes ownership ambiguous. Auto records the reason and can
continue in regular chat.

This version upgrades the chat history schema to 19. Older clients cannot
open an upgraded history database.

The family is the base name of the model line (`glm`, `kimi`, `qwen`), without the variant. The
swarm compares these names to keep a model from checking the code of its own family.

An OpenCode Go subscription gives models of several families with one key. Create the key in
the OpenCode console (Account → Personal API keys) and choose `OpenCode Go` as the service.
`Show models` and `Check` test the key and the subscription without calling a model. The
profile looks like this:

```yaml
profiles:
  kimi-k3:
    kind: api
    base_url: https://opencode.ai/inference/go/anthropic
    model: kimi-k3
    family: kimi
    context_window: 1048576
```

- Model requests to `opencode.ai` carry a random session number and the name `openfibe/<version>`:
  the service requires both. No other service gets them.
- The code the model reads goes to OpenCode and to the provider of the chosen model. The service
  says that its `contributor` models are trained on requests: do not use them with private code.

A chat message can carry images: paste a screenshot or drop a file into the message box,
or mention an image with `@`. The chat orchestrator also sees an image it reads with
`read_file`. PNG, JPEG, GIF and WebP are accepted, at most 10 per message and 3.75 MB
each; the app downscales a larger picture to 1568 px on the long side and re-encodes
it. A request carries the last 20 images of the dialogue, and older ones become a short
mark. The images are kept in the chat history and are deleted with the dialogue. The
swarm takes text only.

Whether a model accepts images comes from the profile field `images: true|false`.
Without it, a `local_stand` profile asks the stand (`input_modalities` of `/v1/models`)
and any other profile is taken as accepting images. A model that does not accept them
refuses a message with images and sees `[image <name>: not shown — …]` in place of the
images already in the dialogue.

```yaml
profiles:
  ollama:
    kind: api
    format: openai
    base_url: http://127.0.0.1:11434/v1
    model: qwen3
    images: false
```

The chat orchestrator can search the web through its model's own service and read pages
by address. Search is on for Claude profiles (Claude's built-in WebSearch) and for
`kind: api` profiles with format `anthropic` at `api.anthropic.com` (the server tool
`web_search`, at most 5 searches per request; Anthropic bills searches on top of tokens).
Another Anthropic-format service turns it on with `web_search: true`; `web_search: false`
turns it off anywhere. A `local_stand` profile, the `openai` format and a `cli_template`
with a program other than `claude` have no search, and the config refuses
`web_search: true` there. The context details show the number of searches by model.

```yaml
profiles:
  glm:
    kind: api
    base_url: https://api.z.ai/api/anthropic
    model: glm-5
    web_search: true
```

Any chat model, the local stand included, reads a page with `web_fetch`: HTML comes back
as text in UTF-8, plain text and JSON as they are, an image as an image, and other types
(PDF too) as an error. A read takes at most 30 seconds, 5 redirects and 5 MB, and a text
longer than 30,000 characters comes in parts. Addresses of this machine and of the local
network (loopback, private, link-local and the like, IPv4 and IPv6) are refused on every
connection, redirects included, and no proxy is used. An address from your messages, from the
service's own search results or from a page already read with `web_fetch` is read at once.
Any other address — one the model put together, or found in a file, a command output, Claude's
WebSearch or another tool result —
waits for your decision: once, always for that site until the app closes, or reject with a
reason. This keeps the model from carrying repository data out in an address. It covers
`web_fetch` only: in Build mode, commands from the allowed list run without asking and can
reach the network themselves. The swarm and the search subagents do not get `web_fetch` or
web search.

When a paid model leads the chat, the app checks that its free helpers work: the project
search on your local model and the swarm. If one does not, a warning above the composer says
which, why and what to do, because the paid model then does that work itself:

- the local model server does not answer: start it and press **Check again**;
- `default_local` names a profile that does not exist or cannot search: fix it in the
  settings. Meanwhile the search uses your only local profile, if there is exactly one; the
  swarm does not switch by itself;
- the swarm cannot run in this project or its profile is missing: the warning names the
  reason.

The check runs when a chat opens, at the start and the end of a turn and after you change the
model or price. It only asks the server for its list of models. **Hide** silences the
current causes in this project until they change or the app restarts.

Each chat has a permission mode. It decides what a command card or
a page card would otherwise ask you about: a command outside the allowed lists, and an
address with no source in the chat.

- **Ask** (the default) shows the card and waits.
- **Allow all** runs such a command at once, in your shell environment with the network,
  and reads such an address at once. A red `allow all` mark stays next to the composer
  while it is on.
- **Deny** refuses them at once. The model gets the reason and carries on.
- **Sandbox** runs such a command without asking in a throwaway container from the
  `sandbox` section of the global config: no network, none of your environment, the working
  copy read-only, and secret files (the same list the file tools refuse) replaced with empty
  ones. A command that has to write fails there. The build cache lives in the container's
  memory and goes away with it; the host module cache is mounted read-only, so the model can
  read the dependency sources downloaded there. Addresses are handled as in Ask. The mode
  is offered only when the `sandbox` section is set.

No permission mode skips the swarm confirmation, the model's questions to you,
the working copy boundaries, the file tools' refusal of secrets and `.fibe`, or the ban on
addresses of this machine and the local network. Commands from the lists and earlier
"always" answers still run in Deny. A new mode applies from the next decision; an open
card stays open. New chats take the mode from Settings → Permissions
(`new_chat_permissions` in `app.yaml`); Sandbox there falls back to Ask without the
`sandbox` section.

The `modes` section sets what each cost mode uses: the candidates profile (`local`), the
paid profile (`paid`: planner, judge, probe author, paid candidate and escalation; with
`cheap` only the planner), the number of local candidates (`candidates`, 1–8), the
`fibe do` ceiling of paid calls together with the planner (`max_paid_calls`, 4–8, not for
`cheap`; `fibe run` gets one less), `probes` (`auto` or `always`, only for `balanced`) and
the app's orchestrator (`orchestrator`). `judge` (only for `balanced` and `quality`) and
`planner` give these two roles to other paid profiles, for example a ChatGPT judge next to a
Claude `paid`; without them the `paid` profile does both. The judge must be of another family
than the candidates, and neither can be a `kind: api` profile. Without the section the modes are as before:
2 / 3 / 3 candidates and `fibe do` ceilings of 1 / 5 / 8 paid calls. The section works only
in the shared config, and `fibe` refuses a mode whose candidates are paid or of the paid
profile's family, an unknown profile, a number out of range or a parameter the mode does
not have. The `reviewers` list (only for `balanced` and `quality`) names one to
three profiles that read the winning patch afterwards; paid reviewers spend the
mode's `max_paid_calls` budget and go last. A `fibe` older than `reviewers`, `judge` or
`planner` refuses a config that sets them; one that does not know `modes` at all reads it
with the previous mode values. `report.json` and `bench.json` record the
parameters in effect, and `fibe bench compare` warns when they differ.

Skills in the Agent Skills format (`SKILL.md`) are looked up in `~/.claude/skills`,
`<repository>/.agents/skills` and `<repository>/.claude/skills`. Candidate lenses and
checker roles are built into the binary; there are no role files yet.

The journal lives in `~/.local/share/fibe/journal.db`; the `FIBE_JOURNAL` variable
overrides the path.

### Toolchains

The toolchain tells `fibe` how to check a project: the check command (the gate), which
files are tests (they are frozen), how to install dependencies and which commands the
candidates may run. It is detected from the single manifest that git tracks in the root of
the project at the run's base commit:

| Toolchain | Manifest | Check | Test files | Setup |
|---|---|---|---|---|
| `go` | `go.mod` | `go build ./... && go vet ./... && go test -count=1 ./...` | `*_test.go`, `testdata/**` | — |
| `node` | `package.json` | `npm test` | `*.test.*`, `*.spec.*`, `__tests__/**` | `npm ci` (`npm install` without a tracked `package-lock.json`) |
| `python` | `pyproject.toml`, `setup.py`, `setup.cfg` or `pytest.ini`; `requirements.txt` when there is no other manifest | `python -m pytest -q` | `test_*.py`, `*_test.py`, `tests/**`, `conftest.py` | — |
| `rust` | `Cargo.toml` | `cargo test` | `tests/**`, `benches/**` | `cargo fetch` |

**Monorepos need no setup.** When the root has no manifest, `fibe` looks for
**subprojects**: directories with the manifest of exactly one toolchain, at any depth
(`node_modules`, `vendor`, `testdata` and hidden directories are skipped; `go.work` is not a
manifest, the modules under it are subprojects). A repository with Go services under
`go.work`, a front end in `frontend/` and a Python service with `requirements.txt` gives,
for example, `services/api (go)`, `frontend (node)` and `ml (python)`. Then:

- with one subproject, it is used;
- `fibe plan`, `fibe do` and the app's swarm let the planner choose the subproject of the
  task from this list (the plan gets a `project` field); the model never writes the check
  command;
- `fibe run` takes `--project <dir>` (it also works next to a manifest in the root), and
  without it stops with the list of subprojects.

A subproject's check and setup run in its directory (`cd './frontend' && npm test`), `--pkgs`
and the planner's packages are relative to it, its `deps` live in it, and the candidates'
toolchain commands run there. Tests of every subproject stay frozen. Probes run only for a
Go project in the root. `fibe doctor` and the app's settings list the subprojects.

With manifests of several toolchains in the root (a Go service with a `package.json` for
its front end, say), or with no manifest anywhere, `fibe run`, `fibe plan` and `fibe do`
stop with `no toolchain` and ask for the `toolchain` key (the app's swarm proposes one
itself, see below). Set it in `<repository>/.fibe/profiles.yaml`; the repository layer
replaces the whole key:

```yaml
toolchain:
  name: node                  # go | node | python | rust | custom
  check: "npm run lint && npm test"   # overrides the built-in check
  tests: ["**/*.test.ts", "e2e/**"]   # overrides the built-in test patterns
  setup: "npm ci --no-audit --no-fund"
  deps: [node_modules]
  commands: ["npm test", "npm run", "npx"]
  env: [npm_config_offline=true]
  test_hint: "Use vitest: import { test, expect } from 'vitest'."
```

Every field except `name` is optional for a built-in toolchain and replaces its default.
`custom` describes any other language and needs `check` and `tests`. `test_hint` is the line
the test author and the candidates read about the test framework.

**Project commands one at a time.** When the check of a project uses a shared resource
(Docker containers on fixed ports, a single database), parallel checks break each other.
Set `serial: true`, and the swarm runs one project command at a time: the gates of the
candidates and the toolchain commands they start themselves wait in one queue. The
candidates still write code at the same time, as `optimal_jobs` allows. A candidate of the
`cli` executor (the paid one of `--quality` too) holds the queue for its whole work, because
OpenFibe does not see its commands. The field works with `custom` and with the built-in
toolchains and costs time, so set it only where it is needed:

```yaml
toolchain:
  name: custom
  check: "make check"
  tests: ["src/test/**"]
  serial: true
```

**`commands` are beginnings.** The entry `make test` allows `make test T=AnyTest`, so name the
command that runs one test, without a test name, even if it runs every test without an
argument (`./mvnw -B test`). Leave a separate command of the full check out when it is long: a
terminal command of a candidate is stopped after 2 minutes, and the gate runs the check
anyway. When the check took longer than that on the base commit, the candidates of the
`native` executor are told so.

**When the orchestrator proposes the swarm.** A paid orchestrator is told that its own code
costs money: it proposes the swarm for every change of behavior that a test can check. It does
by itself edits of one or two existing lines, texts and settings, tasks only about tests, changes
that must edit existing tests (they are frozen for the swarm), work on top of uncommitted
changes, and what you or the repository instructions ask to do in the chat. You confirm every
run; after you decline, the orchestrator does the task itself.

**The app's swarm in a project of any language.** In a project without a toolchain (no
manifest of a built-in one, or several in the root, and no `toolchain` key) the orchestrator
of the app reads the repository (the CI configuration, the `Makefile`, the README and the
repository's instructions) and proposes the swarm together with a `custom` toolchain. You
confirm it, the orchestrator does not:

- The card shows every command in full, the test patterns with the number of files under
  each, and warns about files that look like tests but match no pattern (they would not be
  frozen) and about an open network when the swarm sandbox is off. Every field is editable;
  list fields take one value per line, because commas occur inside commands and patterns.
  Nothing runs before you press **Try and run**.
- The app first tries the toolchain on a clean copy of the base commit: setup, then the
  check, which must be green. A failed trial returns the card with the step, the exit code
  or the timeout and the end of the output, and no paid call is made. **Use anyway** is
  offered only when the check ran to its end with a code other than 0, 126 and 127: a test
  that already fails on the base is an ordinary task for the swarm, a missing command is not.
- A green trial saves the toolchain (and `gate_timeout_min`, when it was proposed) in
  `<repository>/.fibe/profiles.yaml` under the `toolchain` key and keeps the rest of the
  file. The run goes on from there; later runs in the project start without the card, and
  `fibe run` in a terminal uses the same toolchain.
- The app never edits a `.fibe/profiles.yaml` that git tracks: it is the team's file. The
  swarm stays unavailable in such a project, with the file and the key named, until you set
  `toolchain` by hand. A project that has a toolchain (built-in, subprojects or the key)
  keeps it; the orchestrator cannot propose another.

How the toolchain is used:

- **The gate** is `--gate`, then `--pkgs` (Go only), then `gate_cmd` from the config (it
  runs in the repository root), then the toolchain's check. A `gate_cmd` in the shared config therefore applies to every
  project: leave it out there if you work on more than one language. The same holds for a
  `toolchain` key in the shared config: put it in the repository's config instead.
- **Setup** runs once per run, before the RED check, in a temporary working copy. Its
  directories (`deps`) are copied into every candidate's working copy (a copy-on-write
  clone where the file system supports it) and never reach the branch. They must be listed
  in `.gitignore`; `fibe` checks that before it starts. A failed setup stops the run with
  the end of its output.
- **The candidates** of the `native` executor may run the toolchain's `commands` in the
  `terminal` tool instead of `go` and `gofmt`. These commands get `env` added: the built-in
  values switch the package manager to offline mode, so candidates install nothing.
- **Python with a `src/` layout:** the check runs `python -m pytest` in the working copy,
  which finds a package in the root but not in `src/`. Add `pythonpath = ["src"]` to the
  pytest settings (or set `check: "PYTHONPATH=src python -m pytest -q"`); an editable install
  (`pip install -e .`) points at another working copy and would test the wrong code.
- **Probes** run through `go test`, so outside Go `--probes` and `--quality` skip them and
  `report.json` says why in `probes_unavailable`.
- **A failing base.** If the check already fails on the base commit and neither
  `--frozen-tests` nor the test author made it fail, `report.json` keeps the end of that
  output in `base_check_output`; when no candidate turns it green, the app's swarm result
  says the failures came before the swarm and may be unrelated to the task.
- `report.json` records the toolchain and its source (`node (manifest package.json)`,
  `go (manifest services/api/go.mod)` or `custom (config)`) and the setup time. `fibe doctor` in a repository shows the same line
  and checks the toolchain's program instead of `go`.

`toolchain.setup` and `toolchain.commands` start programs, so with `--sandbox` a tracked
repository config may not set them, as with `program` and `base_url`.

## Benchmark

`bench/tasks-expr.jsonl` is a public set of 12 bug fixes from the history of
[expr-lang/expr](https://github.com/expr-lang/expr). Each task starts from the parent of the
fix, with the tests of the fix added, and the candidate has to make them pass.

Result of 2026-12-11 with `qwen/qwen4-35b-a3b`, the `native` executor and `--cheap --sandbox`
(2 candidates per task, no judge, no paid calls), the same in two runs in a row:

| Tasks solved | Green candidates | Median time per task | Paid calls |
|---|---|---|---|
| 12 of 12 | 24 of 24 | 47 s and 59 s | 0 |

Read it with care:

- **The set is at its ceiling.** It shows that the pipeline works end to end on a real
  project. It cannot show what the judge or the paid escalation add.
- **The model may have seen these fixes in training:** the repository is public and the fixes
  date from 2022–2025.
- **Green means that the build, `go vet` and the tests of the affected packages pass,** not
  that the patch is good.

How the tasks were chosen: a fix commit that touches 1–4 source files and at least 8 source
lines, changes tests and leaves `go.mod` alone; the gate is green on the fix and red on its
parent with the new tests. Of the 37 tasks that qualified, the set takes the 12 largest fixes
whose tests compile on the parent and fail. The rule was fixed before the first run.

To reproduce, set up a model server and the `sandbox` section of the shared config (see
“The `--sandbox` flag” below), then:

```sh
git clone https://github.com/expr-lang/expr
# the container has no network: put the test dependencies into the module cache first
# (these three commits cover all 12 tasks)
for c in b26d4b73 4629871e 564b637c; do
  git -C expr checkout -q $c && (cd expr && go mod download)
done
fibe bench --cheap --sandbox --executor native \
  --tasks bench/tasks-expr.jsonl --repo expr --out bench-expr
```

## Security model

`fibe` runs model-written code on your machine. The guardrails below protect against an
agent's **mistakes**, not against **hostile** code. For hostile code there is an optional
container sandbox, the `--sandbox` flag described below; without it nothing here isolates
the run from your machine.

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

Its `terminal` tool runs a command without a shell and only from an allowlist (`gofmt`, `ls`,
`cat`, `grep`, `rg`, `find`, `head`, `tail`, `wc`, `git diff|status|log|show` and
`go build|clean|doc|env|fix|fmt|generate|help|list|mod|run|test|version|vet|work`). `rm` is
there too, but `fibe` carries it out itself and only for files the model created with
`write_file` in the same dialogue, so that a candidate can clean up after itself.
Command chaining (`;`, `&&`, `|`, `>`) and dangerous `find` flags are rejected. Every argument
and every flag value is checked as if it were a path:

- paths outside the working copy, paths with a `..` component and the secret files listed
  above are rejected (`cat .env`, `cat /abs/path`, `git show HEAD:.env`); `go` and `gofmt`
  cannot write into `.git` or through symlinks;
- `grep` and `rg` skip secret files, and their flags that follow symlinks are rejected.

`go` is further limited so that a command cannot change your machine: `go get`, `go install`
and `go tool` are not on the list, flags that rewrite your Go settings or wipe your caches
(`go env -w`, `go clean -modcache`) are rejected, and modules are never downloaded
(`GOPROXY=off`) — a new dependency is yours to add. A `go.work` above the working copy is
ignored.

The check does not know the grammar of each command, so it also rejects a search pattern that
looks like an outside path (`grep /api/ …`). The model has a separate `grep` tool for those.

Working copies live inside your repository, under `.fibe/wt/`, so `fibe` keeps commands that
run in them from climbing up into your checkout. This applies to both executors and to the
gate: `git` does not search for a repository above the working copy, and an untracked
`go.work` of yours is not used. `fibe` takes a candidate's diff through git metadata it
recorded when it created the copy. If a candidate destroys that metadata or the copy itself,
it is disqualified with `DQ_WORKSPACE_LOST` and the run goes on with the others. If the copy
is there but `git` cannot take its diff (an empty repository in a subdirectory, an unreadable
file), `fibe` first rebuilds the index of the copy and, if that does not help, disqualifies
the candidate with `DQ_DIFF_FAILED`; `git`'s answer is in `c<N>.gate.log`. If `git` cannot
write to your repository at all, the run stops with an error instead. This guards
against accidents, not against code that leaves the copy on purpose.

**This is not a sandbox.** Through `terminal` the model can still:

- run its own code with `go test`, `go run` or `go generate`, and that code can read any of
  your files and use the network — only `--sandbox` closes this;
- read a secret that is already committed, through the history (`git log -p`).

**The `cli` executor** relies on the limits of `claude` itself. `fibe` passes it lists of
allowed tools (file edits, `go`, read-only shell commands) and denied ones (`git commit`,
`push`, `checkout`, `reset`, `stash`, `switch`, `clean`). It also denies reading and editing
the secret files listed above, anywhere on the disk. `claude` applies these rules to its file
tools and to shell commands that name such a file, so these still reveal secrets:

- shell globs (`cat .env*`) and `xargs`;
- recursive search (`grep -r`, `rg --hidden`);
- `git` output (`git diff`, `git show HEAD:.env`, `git log -p`);
- programs that open the file themselves (`go test`, `go run`).

`fibe` adds **no** path check of its own for the `cli` executor. It does not pre-approve
`git diff` either, because `git diff --output=<path>` writes a file anywhere: `claude` lets
the read-only forms through by itself and rejects `--output` (checked with version 2.1.322).

**Not protected at all**

- **Without `--sandbox`, the gate and `go test` execute candidate code with your user's
  rights and with network access.** A test written by the model can read any of your
  files and send them anywhere.
- **The target repository's own configuration is trusted.** Its `.fibe/profiles.yaml`
  overrides the shared config (except `allow_shell`): `gate_cmd` is an arbitrary shell
  command, `program` replaces the `claude` binary, `base_url` decides where code and task
  text are sent. `fibe doctor` runs `gate_cmd` in the main working copy (with `--sandbox` —
  in a container, in a temporary working copy of `HEAD`). The paid lane also loads the
  repository's `.claude/settings.json` (hooks and permissions included) and starts the
  servers listed in its `.mcp.json`. The `cli` executor applies the `env` section of those
  settings even in the local lane, but there it can change neither the model server address
  nor the proxy. `--sandbox` narrows this trust, see below.
- **Without `--sandbox`, `claude` settings can let a read-only role write files.** The judge,
  the planner and the local critic run `claude` with `--permission-mode default` and without
  automatic approval of sandboxed commands, so `defaultMode` and `sandbox.enabled` in the
  settings give them nothing. `permissions.allow` rules still do, from the repository
  (`.claude/settings.json`, `.claude/settings.local.json`) and, in the local lane, from your
  own `~/.claude/settings.json`; in the paid lane also the repository's subagents and hooks.
- The task text, skills and repository code all end up in prompts. Someone else's
  repository or skill may carry a planted instruction for the model.
- **Run artifacts may contain secrets.** `.fibe/runs/<id>/` stores candidate transcripts
  with raw `terminal` output: `cN.raw.json` is the history as the model last saw it, and
  when a long run made `fibe` condense that history, `cN.full.json` next to it keeps the
  uncondensed one. Both are readable by the owner only. Gate logs and the logs in `probes/`
  hold whatever the tests printed, with ordinary file permissions. To keep them out of your commits,
  `fibe` adds the line `.fibe/` to the repository's `.git/info/exclude` before it creates
  anything there — a local file that is never committed. Your `.gitignore` is not
  touched. The whole directory is excluded, `.fibe/profiles.yaml` included: use
  `git add -f` if you want to commit that file. Keep `program` and `base_url` out of a
  committed one, or `--sandbox` will refuse to run. `git clean -fdx` removes ignored files,
  run artifacts among them.
- **Code and task text go to the paid model** whenever the paid lane is used: the judge,
  the probe author, the test author (as a fallback, or always with `--quality`), the
  planner, escalation, the paid candidate of
  `--quality`, and `fibe select`. Only `fibe run --cheap` sends nothing there. **Advisory
  reviewers** send the task text, the winning patch and the files they read to the service of
  their own profile, which may be a third one (`base_url` of a `kind: api` profile). The local
  lane of the `cli` executor sends its requests to the `base_url` of its profile: `fibe`
  overrides the address, the models, the credentials and the cloud provider switches
  (`CLAUDE_CODE_USE_BEDROCK` and the like) from your shell and from `claude` settings files.
  Settings managed by the administrator of the machine are stronger than `fibe`. A proxy from
  your shell is still used, and `NO_PROXY` for the model server must be set in the shell too:
  in the local lane `claude` ignores the proxy variables in its settings files. A saved
  `/login` to a corporate Claude gateway is switched off for local requests with a variable
  that `claude` does not document (checked with 2.1.274, 2.1.312 and 2.1.322): if you use
  such a gateway, check where the requests go after you update `claude`.
- **`lane` is checked by name only.** A `cli_template` profile with `program: claude` must be
  `lane: paid`. `fibe` does not recognise `claude` behind a symlink, a wrapper script or a
  version file such as `~/.local/share/claude/versions/<version>`: with `lane: free` such a
  profile spends money that `fibe` does not count.
- **A user name or password in `base_url` is an error**, because the address ends up in
  reports and in the process list. For a model server behind basic auth, use a tunnel or a
  local proxy that adds the header.

**The `--sandbox` flag** (`fibe run`, `fibe do`, `fibe bench`, `fibe doctor`)

With `--sandbox`, candidate code runs in a throwaway container instead of on your machine.
Each command gets its own container: no network (`--network none`), all capabilities
dropped, your UID and GID, a process limit. Only the candidate's working copy is mounted
read-write; the host Go module cache is mounted read-only; the build cache is a separate
directory (`<user cache dir>/fibe/sandbox/gocache`). The environment of `fibe` is not passed
in, and proxy variables that the runtime would inject from its own settings are blanked.

Git metadata is protected. Every `.git` file or directory that exists in the mounted
directory before the command — the working copy's own and any nested one — is mounted
read-only. If the command leaves a new `.git` entry behind, or a directory that `fibe`
cannot walk, the whole working copy is treated as **tainted**: it is moved out of the way
and deleted, and `git` on your machine never runs in it again. Otherwise code in the
container could plant a repository whose settings `git` would execute. A tainted candidate
is disqualified with `DQ_SANDBOX_TAINTED` and the run goes on with the others; a tainted
preflight, test-author or `doctor` gate is an error. `fibe` does this only to working
copies it created itself, never to your checkout.

If a tainted copy cannot be deleted, what is left sits in
`.fibe/wt/<name>.tainted-<random>/.git/wt` — inside a directory named `.git`, where your
own `git add` and `git status` never look. The error message, and the candidate's
`c<N>.gate.log`, name the path. If the copy could not even be moved (a full disk, for
example), `fibe` empties it in place and, if the directory itself survives, leaves it with
mode `0000`, which `git` does not enter. Do not `cd` into such leftovers or run `git`
there; remove them with `chmod -R u+w <path>` followed by `rm -rf <path>`. Because `.fibe/`
is listed in `.git/info/exclude`, `git` does not look under it at all — unless the
repository's own `.gitignore` re-includes it with `!.fibe/`.

Configure it in the **shared** config only — a `sandbox` section in a repository config is
an error:

```yaml
sandbox:
  runtime: docker        # docker | podman, default docker
  image: golang:1.27     # must already be pulled; fibe never pulls
```

The desktop app fills this section in when you turn the sandbox on in Settings → Swarm runs: it
takes the installed runtime and a downloaded image for the project's language, or shows the
command that downloads one.

Run `fibe doctor --sandbox` first: it checks the image and runs the gate in the container.
The gate runs in a temporary working copy of `HEAD` (created under `.fibe/wt/` and removed
afterwards), so it needs a repository with at least one commit and does not see
uncommitted changes.

What runs in the container:

- every gate: the preflight check, candidates, the test author, probes, repair, escalation,
  and the gate of `fibe doctor --sandbox`;
- `terminal` commands of the built-in executor (`native`), except `git` and `rm`.

What still runs on your machine, even with `--sandbox`:

- `git` commands of the `terminal` tool — their arguments are checked by the rules above — and its `rm`, which `fibe` carries out itself;
- the file tools of the built-in executor — they are confined to the working copy by the
  rules above, not by the container;
- `codex` itself, read-only; the commands its model runs through the tools of `fibe` go to the
  container like those of the built-in executor;
- `claude` itself — the `cli` executor and the Claude part of the paid lane — with its own file tools. In
  sandbox mode `fibe` removes `go`, `gofmt`, `find`, `rg` and `sed` from its allowed tools, so
  a `cli` candidate cannot run the tests or format the code itself. Prefer the `native`
  executor with `--sandbox`;
- `fibe plan`: it has no `--sandbox` flag and loads the repository's `claude` settings. For
  someone else's repository use `fibe do --sandbox`;
- skill shell snippets allowed through `skills.allow_shell`;
- `fibe select`: it runs no gates, and the judge's read-only commands run on the machine.

With `--sandbox` the repository does not choose what runs on your machine:

- If `.fibe/profiles.yaml` is tracked by git and sets `program` or `base_url` in any profile,
  `fibe` refuses to start and names the fields. Move them to the shared config. An untracked
  file is your own and works as before. The other fields of a tracked config still apply: it
  can pick another model or profile, and its `gate_cmd` runs inside the container.
- `claude` starts with no settings sources in both lanes, so the repository's
  `.claude/settings.json`, hooks, `.mcp.json` and `CLAUDE.md` are not loaded. In the local
  lane your own `claude` settings are not loaded either, your personal `deny` rules among
  them; the rules `fibe` sets for secret files still apply.
- `fibe select` applies both rules to a run that was made with `--sandbox`.
- `fibe doctor --sandbox` asks the model server for its model list before this check, so a
  tracked `base_url` still receives that one request, without code or task text.
- `git` runs no hooks and no `core.fsmonitor` program, and refuses a committed directory that
  looks like a bare repository. This covers `fibe` itself, `claude` and the `terminal` tool.
  Still open: if your own git settings name a file of the working copy by a relative path as
  a `clean`/`smudge` filter or, for `claude`, as `diff.external`, a `textconv`, a merge driver
  or `gpg.program`, `git` runs it.

Limits to know about:

- There is no network in the container, so the gate cannot download modules. For Go,
  dependencies must already be in the host module cache (`go mod download` beforehand).
  The toolchain's setup is the one step that runs in a container with network access.
- The image must contain everything the gate needs (the toolchain, `git`, a shell): use an
  image with Node, Python or Rust for such projects. Tools missing
  from the image (`rg`, for example) fail with exit code 127.
- The build cache is shared between runs and candidates. Hostile code could poison it;
  delete the directory after running code you do not trust.
- No memory or CPU limits are set.
- If the gate itself creates a `.git` directory inside the working copy (a test that runs
  `git init` in the package directory, for example), the working copy counts as tainted
  and the candidate is disqualified. Tests that need a repository should create it in a
  temporary directory (`t.TempDir()`).
- A container is not a virtual machine: it shares the kernel with the host (on macOS, with
  the Docker VM).
- Tested with Docker. Podman support is implemented but has not been tested.

**Bottom line.** Run `fibe` on your own, trusted repositories. `--sandbox` takes the gate
and the built-in executor's commands off your machine and stops the repository's own
configuration from starting programs there, but `git` and `claude` still run on it. For
someone else's code or skills, still wrap the whole run in a container or a virtual machine
with no network and no access to your secrets.

## For developers

- Project check: `go build ./... && go vet ./... && go test -count=1 ./...` — needs no GPU
  and no network.
- All logic lives in `internal/core`; `cmd/fibe` is a thin shell. Rules are in
  [AGENTS.md](../AGENTS.md).
- Behaviour is described by the specifications in [openspec/specs/](../openspec/specs/).
- The desktop app is the separate Go module [gui/](../gui/) (Wails, cgo, a React frontend). Check
  it with `scripts/check-gui.sh` (needs Node.js); `scripts/build-app.sh <version> <directory>`
  builds the app archive for the platform it runs on.
- A release: the `release` workflow builds `fibe` for every platform and the app for Linux,
  checks the Linux archives and creates a draft; `scripts/release-mac.sh <version>` on a Mac
  with Apple silicon and Rosetta 2 builds the app for both macOS architectures, checks it and
  the macOS `fibe` archives from the draft, uploads the apps and publishes the draft.

## License

[Apache-2.0](../LICENSE). Copyright 2026 The OpenFibe Authors, see [NOTICE](../NOTICE).

The `fibe` binary also contains third-party code (the Go runtime, `modernc.org/sqlite`,
`gopkg.in/yaml.v3` and their dependencies). The components and their licenses are listed in
[THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md), the license texts are in
[third_party/licenses/](../third_party/licenses/). If you distribute a binary, ship both
with it. After changing dependencies, regenerate them with
`scripts/third-party-notices.sh`.

The desktop app has its own list, [gui/THIRD_PARTY_NOTICES.md](../gui/THIRD_PARTY_NOTICES.md), with
the license texts in [gui/third_party/licenses/](../gui/third_party/licenses/); every app archive
carries both.

### Codex Remote on the same computer

1. Start OpenFibe with Codex installed. The desktop app registers the local `openfibe_remote` command automatically on first use. Keep OpenFibe running. If Codex loaded its servers before registration, restart the Codex client once. The app preserves other registrations and leaves symlinks and conflicting entries untouched.
2. For a single approval in Codex, select **Settings → Codex Remote → Trust OpenFibe in Codex** once. This optional setting is off by default. It applies only to the `openfibe` tool on `openfibe_remote`. OpenFibe still enforces every chat permission. Choose **Revoke Codex trust** to restore Codex prompts. Restart the Codex client after either change. Clients without interactive approvals can refuse even a read until you grant trust.
3. Finish a Codex turn in OpenFibe and continue the same thread on the same host. Recognized Codex processes connect automatically, including after resume. OpenFibe checks the local helper and its parent, the thread metadata, the unique chat link and the worktree generation. Other Codex threads have no access. For an unrecognized installation, open **Settings → Codex Remote → Manual pairing** and ask the original thread to call `openfibe` with `{"action":"pair"}`. Enter the code within five minutes. Only enter a code you requested.
4. Use `{"action":"list"}` for the current tools. For example, send `{"action":"call","tool":"read_file","operation":"read-001","input":{"path":"README.md"}}`. Choose a unique ID before each operation. If the response is lost, use `{"action":"status","operation":"read-001"}` and inspect chat history. Never resubmit an uncertain write or swarm launch under another ID. An explicit rejection before execution reserves the old ID. Resolve the cause and use a new ID in that case. Use `swarm_status` for actual run progress.
5. Approve requests in the OpenFibe chat. Busy chats, active Carry to end, other sessions and invalidated worktrees are unavailable. Use **Disconnect and revoke all access** to cancel calls and remove the original command. OpenFibe remembers disconnection across restarts. To reconnect, select **Enable local MCP** and restart the Codex client. Manually edited entries are preserved. Already queued swarm runs have their own stop control.

Tested identity metadata with Codex CLI 0.178.0 on macOS, including resume. Mobile Remote support is experimental and requires matching thread metadata on the same host. The local account and its private application directory are trusted. Enabling this integration does not restrict Codex's other tools.
