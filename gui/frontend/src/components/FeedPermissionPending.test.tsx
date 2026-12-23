import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import { ChatView } from "./ChatView";
import { focusWaiting } from "../shortcuts";
import { fromState } from "../chat/session";
import { fakeBackend } from "../test/fakeBackend";
import { tstMessage, tstState } from "../test/state";
import type { history, native } from "../api/models";

function msg(id: number, role: string, content: unknown): history.Message {
  return { ...tstMessage(id, role, ""), Content: content as never };
}

const terminal = { type: "tool_use", id: "t1", name: "terminal", input: { command: "make gen" } };
const card = {
  ID: 3,
  SessionID: "s",
  Turn: 1,
  Kind: "command",
  CreatedAt: "",
  Payload: { tool_use_id: "t1", command: "make gen", secrets: [] },
} as unknown as history.Pending;

function show(view: ReturnType<typeof fromState>, decide: ReturnType<typeof vi.fn>) {
  const backend = fakeBackend({ chat: { Decide: decide, ActionDiffs: vi.fn().mockResolvedValue([]) } });
  return render(
    <BackendContext.Provider value={backend}>
      <ChatView view={view} />
    </BackendContext.Provider>,
  );
}

function permissionCards() {
  return screen.getAllByRole("group", { name: "Run this command?" });
}

test("a pending request before any saved message shows an interactive card at once", async () => {
  const decide = vi.fn().mockResolvedValue(undefined);
  show(fromState(tstState("s", { Pending: [card] })), decide);
  expect(permissionCards()).toHaveLength(1);
  expect(screen.getByText("make gen")).toBeTruthy();
  // ⌘J ведёт к несвязанной карточке, Enter разрешает.
  expect(focusWaiting()).toBe(true);
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "Allow" }));
  await userEvent.keyboard("{Enter}");
  expect(decide).toHaveBeenCalledWith("s", 3, { allow: true, always: false, comment: "" });
});

test("a pending request during a streaming tool call binds to that call once", async () => {
  const decide = vi.fn().mockResolvedValue(undefined);
  const partial = [{ Kind: "tool_start", Index: 0, ToolID: "t1", ToolName: "terminal", Text: "" } as native.StreamEvent];
  show(fromState(tstState("s", { Partial: partial, Pending: [card] })), decide);
  expect(permissionCards()).toHaveLength(1);
  expect(screen.getAllByRole("button", { name: "Allow" })).toHaveLength(1);
  expect(focusWaiting()).toBe(true);
  await userEvent.click(screen.getByRole("button", { name: "Deny" }));
  expect(decide).toHaveBeenCalledWith("s", 3, { allow: false, always: false, comment: "" });
});

test("when the saved message appears, the card stays single and bound to the saved call", async () => {
  const decide = vi.fn().mockResolvedValue(undefined);
  const { rerender } = show(
    fromState(tstState("s", { Partial: [{ Kind: "tool_start", Index: 0, ToolID: "t1", ToolName: "terminal", Text: "" } as native.StreamEvent], Pending: [card] })),
    decide,
  );
  expect(permissionCards()).toHaveLength(1);
  const backend = fakeBackend({ chat: { Decide: decide, ActionDiffs: vi.fn().mockResolvedValue([]) } });
  rerender(
    <BackendContext.Provider value={backend}>
      <ChatView view={fromState(tstState("s", { Messages: [msg(1, "assistant", [terminal])], Pending: [card] }))} />
    </BackendContext.Provider>,
  );
  expect(permissionCards()).toHaveLength(1);
  expect(screen.getAllByRole("button", { name: "Allow" })).toHaveLength(1);
  expect(focusWaiting()).toBe(true);
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "Allow" }));
  await userEvent.keyboard("{Enter}");
  expect(decide).toHaveBeenCalledWith("s", 3, { allow: true, always: false, comment: "" });
});

test("a streaming and a saved call with the same id do not duplicate the card", () => {
  const decide = vi.fn().mockResolvedValue(undefined);
  show(
    fromState(
      tstState("s", {
        Messages: [msg(1, "assistant", [terminal])],
        Partial: [{ Kind: "tool_start", Index: 0, ToolID: "t1", ToolName: "terminal", Text: "" } as native.StreamEvent],
        Pending: [card],
      }),
    ),
    decide,
  );
  expect(permissionCards()).toHaveLength(1);
  expect(screen.getAllByRole("button", { name: "Allow" })).toHaveLength(1);
});

test("deny carries the comment from the unlinked card", async () => {
  const decide = vi.fn().mockResolvedValue(undefined);
  show(fromState(tstState("s", { Pending: [card] })), decide);
  await userEvent.type(screen.getByRole("textbox", { name: "Why not (optional)" }), "use the Makefile target");
  await userEvent.click(screen.getByRole("button", { name: "Deny" }));
  expect(decide).toHaveBeenCalledWith("s", 3, { allow: false, always: false, comment: "use the Makefile target" });
});
