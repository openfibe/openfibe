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
