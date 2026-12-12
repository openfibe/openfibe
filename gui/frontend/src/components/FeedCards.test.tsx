import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import { ChatView } from "./ChatView";
import { focusWaiting } from "../shortcuts";
import { fromState } from "../chat/session";
import { fakeBackend } from "../test/fakeBackend";
import { tstMessage, tstState } from "../test/state";
import type { history } from "../api/models";

const ask = { type: "tool_use", id: "q1", name: "ask_user", input: { questions: [{ question: "Proceed?", options: [{ label: "yes" }, { label: "no" }] }] } };

function msg(id: number, role: string, content: unknown): history.Message {
  return { ...tstMessage(id, role, ""), Content: content as never };
}

test("an open question in the feed answers through the core", async () => {
  const answer = vi.fn().mockResolvedValue(undefined);
  const backend = fakeBackend({ chat: { Answer: answer, ActionDiffs: vi.fn().mockResolvedValue([]) } });
  const card = {
    ID: 9, SessionID: "s", Turn: 1, Kind: "question", CreatedAt: "",
    Payload: { tool_use_id: "q1", questions: [{ question: "Proceed?", kind: "single", options: [{ label: "yes" }, { label: "no" }] }] },
  } as unknown as history.Pending;
  const view = fromState(tstState("s", { Messages: [msg(1, "assistant", [ask])], Pending: [card] }));
  render(
    <BackendContext.Provider value={backend}>
      <ChatView view={view} />
    </BackendContext.Provider>,
  );
  expect(focusWaiting()).toBe(true);
  expect(document.activeElement).toBe(screen.getByRole("radio", { name: /yes/ }));
  await userEvent.click(screen.getByRole("radio", { name: /yes/ }));
  await userEvent.click(screen.getByRole("button", { name: "Answer" }));
  expect(answer).toHaveBeenCalledWith("s", 9, [{ Selected: [0], Text: "" }]);
});

// Возвращение к диалогу после ответа: вопрос и ответ видны, нового ответа нет.
test("after the answer the feed shows the answered card", () => {
  const backend = fakeBackend({ chat: { ActionDiffs: vi.fn().mockResolvedValue([]) } });
  const view = fromState(
    tstState("s", {
      Messages: [
        msg(1, "assistant", [ask]),
        msg(2, "user", [{ type: "tool_result", tool_use_id: "q1", content: '{"answers":[{"question":"Proceed?","selected":["yes"]}]}' }]),
      ],
    }),
  );
  render(
    <BackendContext.Provider value={backend}>
      <ChatView view={view} />
    </BackendContext.Provider>,
  );
  expect(screen.getByLabelText("Answered question").textContent).toContain("Proceed? — yes");
  expect(screen.queryByRole("button", { name: "Answer" })).toBeNull();
});

test("a pending command shows the permission card at its call", async () => {
  const decide = vi.fn().mockResolvedValue(undefined);
  const backend = fakeBackend({ chat: { Decide: decide, ActionDiffs: vi.fn().mockResolvedValue([]) } });
  const card = { ID: 3, SessionID: "s", Turn: 1, Kind: "command", CreatedAt: "", Payload: { tool_use_id: "t1", command: "make gen", secrets: [] } } as unknown as history.Pending;
  const view = fromState(
    tstState("s", { Messages: [msg(1, "assistant", [{ type: "tool_use", id: "t1", name: "terminal", input: { command: "make gen" } }])], Pending: [card] }),
  );
  render(
    <BackendContext.Provider value={backend}>
      <ChatView view={view} />
    </BackendContext.Provider>,
  );
  // ⌘J ведёт к карточке: фокус на «Allow», и Enter разрешает.
  expect(focusWaiting()).toBe(true);
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "Allow" }));
  await userEvent.keyboard("{Enter}");
  expect(decide).toHaveBeenCalledWith("s", 3, { allow: true, always: false, comment: "" });
});
