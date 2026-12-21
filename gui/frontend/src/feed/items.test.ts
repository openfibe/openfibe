import { commandOutput, editDiff, feedItems } from "./items";
import { fromState } from "../chat/session";
import { tstMessage, tstState } from "../test/state";
import type { chat, history, native } from "../api/models";

function blocksMsg(id: number, role: string, content: unknown, extra: Partial<history.Message> = {}): history.Message {
  return { ...tstMessage(id, role, ""), Content: content as never, ...extra };
}

test("tool calls get their results and diffs; reverted messages are hidden", () => {
  const diff: chat.ActionDiff = {
    Action: 1, Message: 2, ToolID: "e1", Tool: "edit_file",
    Files: [{ Path: "a.go", Added: 2, Removed: 1, Binary: false, Large: false, Patch: "" }], Unavailable: "",
  };
  const v = fromState(
    tstState("s", {
      Messages: [
        tstMessage(1, "user", "fix it"),
        blocksMsg(2, "assistant", [
          { type: "thinking", thinking: "hmm" },
          { type: "text", text: "Editing." },
          { type: "tool_use", id: "e1", name: "edit_file", input: { path: "a.go", old_string: "a", new_string: "b" } },
          { type: "tool_use", id: "t1", name: "terminal", input: { command: "go test ./..." } },
        ]),
        blocksMsg(3, "user", [
          { type: "tool_result", tool_use_id: "e1", content: "edited a.go" },
          { type: "tool_result", tool_use_id: "t1", content: [{ type: "text", text: "exit=1\nFAIL" }], is_error: false },
        ]),
        tstMessage(4, "user", "old request", { RevertedBy: 9 }),
      ],
      Partial: [{ Kind: "text", Index: 0, Text: "Done so", ToolID: "", ToolName: "" } as native.StreamEvent],
    }),
  );
  const items = feedItems(v, new Map([["e1", diff]]));
  expect(items.map((i) => i.kind)).toEqual(["user", "thinking", "text", "tool", "tool", "text"]);
  const edit = items[3] as Extract<(typeof items)[number], { kind: "tool" }>;
  expect(edit.diff).toBe(diff);
  expect(edit.result).toEqual({ text: "edited a.go", isError: false });
  const term = items[4] as Extract<(typeof items)[number], { kind: "tool" }>;
  expect(commandOutput(term.result!)).toEqual({ code: 1, output: "FAIL" });
  expect(items[5]).toMatchObject({ kind: "text", text: "Done so", streaming: true });
  expect(items.some((i) => i.kind === "user" && i.text === "old request")).toBe(false);
});

test("a command result without the exit line keeps its text", () => {
  expect(commandOutput({ text: "timed out after 10m", isError: true })).toEqual({ code: null, output: "timed out after 10m" });
});

test("an edit without snapshots still shows its diff from the input", () => {
  expect(editDiff({ path: "a.go", old_string: "x\ny", new_string: "z" })).toMatchObject({ Path: "a.go", Added: 1, Removed: 2 });
  expect(editDiff({ path: "a.go" })).toBeNull();
  expect(editDiff({ path: "a.go", old_string: "x\ny", new_string: "" })).toMatchObject({ Added: 0, Removed: 2 });
});

// add-gui 5.6: карточка прогона стоит в ленте по времени создания прогона.
test("swarm runs sit in the feed by their creation time; the swarm card waits on the run card", () => {
  const run = (id: number, at: string) => ({ ID: id, State: "proposed", CreatedAt: at }) as unknown as history.Run;
  const v = fromState(
    tstState("s", {
      Messages: [
        tstMessage(1, "user", "fix it", { CreatedAt: "2026-12-12T10:00:00Z" }),
        blocksMsg(2, "assistant", [{ type: "tool_use", id: "s1", name: "start_swarm", input: { task: "fix" } }], { CreatedAt: "2026-12-12T10:00:01Z" }),
        tstMessage(3, "assistant", "the run is queued", { CreatedAt: "2026-12-12T10:00:05.5Z" }),
        tstMessage(4, "user", "later", { CreatedAt: "2026-12-12T10:01:00Z" }),
      ],
      Pending: [
        { ID: 7, Kind: "swarm", Payload: { tool_use_id: "s1", run: 1 } } as unknown as history.Pending,
        { ID: 8, Kind: "swarm", Payload: { run: 3 } } as unknown as history.Pending,
      ],
      Swarm: {
        Slider: "balanced", Ceilings: null, Unavailable: "", Proposals: null, Progress: null,
        Runs: [run(3, "0001-01-01T00:00:00Z"), run(2, "2026-12-12T10:00:30.25Z"), run(1, "2026-12-12T10:00:01.000001Z")],
      },
    }),
  );
  const items = feedItems(v);
  expect(items.map((i) => i.key)).toEqual(["1-0", "2-0", "run-1", "reply-s-1-0", "run-2", "4-0", "run-3"]);
  const r = items.find((i) => i.key === "run-2");
  expect(r?.kind === "run" && r.run.ID).toBe(2);
});

test("routing decisions stay beside their own message after reload", () => {
  for (const ids of [[1,2,3],[3,2,1]]) {
    const state = tstState("s", {
      Messages: [1,2,3].map(i => tstMessage(i,"user","question")),
      Local: ids.map(i => ({ Turn: -i, State: "chat", MessageID: i } as history.LocalAttempt)),
    });
    const items = feedItems(fromState(state));
    expect(items.map(it => it.kind === "local" ? it.attempt.Turn : it.kind))
      .toEqual(["user",-1,"user",-2,"user",-3]);
  }
});

test("refused choices precede later messages in either storage order", () => {
  for (const ids of [[1,2],[2,1]]) {
    const state = tstState("s", {
      Messages: [tstMessage(1,"user","question", { CreatedAt:"2026-12-21T10:03:00Z" })],
      Local: ids.map(i => ({ Turn:-i, SelectionID:-i, State:"refused", CreatedAt:"2026-12-21T10:01:00Z" } as history.LocalAttempt)),
    });
    expect(feedItems(fromState(state)).map(it => it.kind === "local" ? it.attempt.Turn : it.kind))
      .toEqual([-1,-2,"user"]);
  }
});
