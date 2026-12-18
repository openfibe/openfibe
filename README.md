# OpenFibe

**Vibe coding without the fear of "it said it's done, but it's broken".**

You tell OpenFibe what you want in plain words. A free AI model running on your own computer
writes several versions of the fix at once, the tests decide which versions really work, and
a smarter paid model only picks the best of those that passed. You get a separate git branch
with a working change. Your main code is not touched until you say so.

## Sound familiar?

- **"Done!" — and nothing works.** The AI says the task is finished, you run the app, and it
  crashes. Or the fix works and something else breaks.
- **The AI "fixes" the tests instead of the code.** It can't make the test pass, so it quietly
  changes the test.
- **The bill.** Every attempt with a top model costs money, and you try again and again.
- **One shot, one answer.** If the model went the wrong way, you only find out at the end, and
  you start over.
- **Your project gets messy.** The agent edits files right in your working copy, and it is hard
  to tell what changed and to roll it back.

## What OpenFibe does about it

| Problem | What OpenFibe does |
|---|---|
| "Done", but broken | A change counts only when the project's own check passes: build, linters, tests. |
| The AI edits the tests | Your existing tests are locked. A version that touches them is thrown out at once. |
| No test for the task | First a test is written that fails now. The task is solved when that test turns green. |
| Paying for every attempt | The code is written by a free local model. A paid model is called only a few times per task, under a hard cap, or not at all. |
| One answer that may be wrong | Up to three versions are written in parallel, each with its own approach. The best working one wins. |
| Mess in your project | Each version works in its own copy. The result is a branch `fibe/<name>` that you review and merge yourself. Nothing is merged or pushed for you. |

## How it looks

1. Open your project in the OpenFibe app and describe the task in the chat, as you would to a
   developer: *"the signup form accepts an empty email, fix it"*.
2. The assistant reads the project and offers to hand the task to the **swarm**. You confirm.
3. The swarm writes several versions, checks each one and picks the winner.
4. You get the branch with the change and a short report: what was done and how it was checked.
   Look at it, try it, merge it.

Small things (a typo, a setting, one line) the assistant just does in the chat.

## How it works

### The big picture

```mermaid
flowchart LR
    you(["🧑 You"]) -->|"describe the task"| chat["💬 Chat assistant<br/>reads your project"]
    chat -->|"small edit"| direct["✏️ Edits it right away"]
    chat -->|"real change:<br/>you confirm"| swarm["🐝 Swarm"]
    swarm --> branch["🌿 Branch fibe/…<br/>+ report"]
    branch -->|"you review and merge"| main[("📦 Your main code")]
```

Your main code changes only at the last arrow, and only you draw it.

### Inside the swarm

```mermaid
flowchart TD
    task["📝 Task"] --> red["🔴 A test that fails now<br/>(yours, or written for the task)"]
    red --> c1["🤖 Version 1<br/>minimal fix"]
    red --> c2["🤖 Version 2<br/>keeps the contract"]
    red --> c3["🤖 Version 3<br/>edge cases"]
    c1 --> gate{"✅ Check<br/>build · linters · all tests<br/>tests untouched?"}
    c2 --> gate
    c3 --> gate
    gate -->|"broken or<br/>tests edited"| out["🗑️ Thrown out"]
    gate -->|"green"| judge["⚖️ Judge<br/>compares the working versions"]
    judge --> win["🏆 Winner → branch"]
    gate -.->|"nothing is green"| esc["🆘 One try by<br/>the paid model"]
    esc -.-> gate
```

1. **A failing test first.** Before anyone writes code, the swarm makes sure there is a test that
   fails right now. "Done" will mean this test turned green.
2. **Several versions at once.** Each version is written by its own copy of the local model, in its
   own copy of the project, with its own approach. They do not get in each other's way.
3. **The check is the same for everyone.** The project's own build and tests run for every version.
   A version that edited your existing tests is thrown out, even if everything is green.
4. **The judge picks among the working ones.** It is a different model from the one that wrote the
   code, so it does not go easy on its own work. On harder tasks a paid model also writes extra
   hidden tests to tell the versions apart.
5. **If nothing works,** the paid model gets one try, no more.

### Who does what, and who pays

```mermaid
flowchart LR
    subgraph free["🆓 Free: local model on your machine"]
        writers["Writes the versions"]
    end
    subgraph paid["💳 Paid: Claude or ChatGPT, capped per task"]
        judge2["Judges the green versions"]
        plan["Plans bigger tasks"]
        rescue["Rescue try if all fail"]
    end
    subgraph you2["🧑 You"]
        merge["Review and merge"]
    end
    writers --> judge2 --> merge
```

Most of the tokens go to writing code, and that part is free. The paid model only reads the
finished, already working versions. In the free mode there is no judge: a task that is ready to
run (`fibe run --cheap`) costs nothing at all.

## What you need

- **Your project in git**, with a way to check it: tests or at least a build. Go, Node.js,
  Python and Rust are detected automatically; for other languages the app suggests the check
  itself, and you confirm it.
- **A local AI model** on your computer or your own server: a model server that speaks the
  Anthropic Messages API. This is the free model that writes the code.
- **Optional: a Claude subscription** (the `claude` CLI), **a ChatGPT subscription** (the `codex`
  CLI, which also comes with the ChatGPT app for Mac) or an API key of a service such as
  GLM, Kimi, DeepSeek or OpenRouter. They pick the best version and lead the chat. Without
  them OpenFibe still works in the free mode.
- macOS 13+ or Linux. Windows is not supported.

## Get it

Download the app for your system from the
[latest release](https://github.com/openfibe/openfibe/releases/latest): `fibe-app_…_darwin_arm64`
for a Mac with Apple silicon, `darwin_amd64` for an Intel Mac, `linux_amd64` / `linux_arm64` for
Linux.

On macOS the app is not notarized yet, so in the unpacked folder remove the quarantine flag
once and move the app to Applications:

```sh
xattr -dr com.apple.quarantine OpenFibe.app
mv OpenFibe.app /Applications/
```

Then open the app, add your local model in **Settings → Models** and open your project folder.

Prefer the terminal? There is also the `fibe` command-line tool with the same engine:
`go install github.com/openfibe/openfibe/cmd/fibe@latest`, then `fibe doctor` in your project.

## Good to know

- **It runs AI-written code on your computer** (that is how the tests are run). Use it on your
  own projects. For extra safety turn on the sandbox in **Settings → Swarm runs**: the checks
  then run in a container without network (needs Docker).
- **The tests decide, not taste.** "Passed the tests" means the change does what the tests
  check. Still look at the branch before you merge it.
- On a public set of 12 real bug fixes the free local model alone solved all 12, about a minute
  per task, with no paid calls. Details and caveats are in the reference.

### Tool-cancellation diagnostics

Start the desktop app with `OPENFIBE_TOOL_DIAGNOSTICS=1` to trace Codex tool calls.
Other values leave tracing off. Follow the local JSONL journal with:

```sh
tail -f ~/.local/share/fibe/tool-diagnostics.jsonl
```

Group events by `turn` and `call`. The IDs are local. Times are UTC and `since` gives
elapsed nanoseconds for a call or phase. The journal omits arguments, commands,
paths, request bodies and raw errors.

- Match `call_start` and `call_end` to see the tool and its result.
- Match `phase_start` and `phase_end` to locate waits for the call queue (`call_lock`),
  working copy (`copy_lock`) and snapshot repository (`repo_lock`). Each `snapshot`
  includes reading ignore rules (`excludes`). The `action` phase sits between
  the before and after snapshots.
- A `cancel` with cause `request` and `turn_active: true` means the request ended
  while the turn was active. Execution uses its own context and can continue.
  Check for a separate `cancel` with phase `execution` and the snapshot outcome.
  A normal HTTP return produces no cancellation event.
- Compare `turn_stop`, `server_close` and `deadline` observations. Concurrent events
  can arrive out of order. An unknown cause or missing event cannot prove a timeout.

Files use mode `0600`. Rotation keeps the current file and up to three backups of
1 MiB each. A full queue drops events and records `missed: true` with a count
in `dropped`. Treat the affected timeline as incomplete. A journal failure raises
a chat warning and leaves tool permissions and snapshot rules unchanged.

## Learn more

- [Full reference](https://github.com/openfibe/openfibe/blob/main/docs/reference.md): installation
  on Linux, CLI commands, settings, languages, the benchmark and the security model.
- [For developers](https://github.com/openfibe/openfibe/blob/main/docs/reference.md#for-developers):
  how the project is built and checked.

## License

[Apache-2.0](LICENSE). Copyright 2026 The OpenFibe Authors, see [NOTICE](NOTICE). Third-party
components are listed in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
