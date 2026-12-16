import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import type { chat, history } from "../api/models";
import { fromState, type SessionView } from "../chat/session";
import { fakeBackend } from "../test/fakeBackend";
import { tstMessage, tstState, tstTurn } from "../test/state";
import { ChatView } from "./ChatView";
import { RevertBar, RevertDialog } from "./RevertDialog";

const entry = (blob: string) => ({ Mode: "100644", Blob: blob });
const plan = (Path: string, State: string) => ({ Path, Target: entry("t"), Current: entry("c"), State }) as never;
const PATCH = "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-new\n+old\n";

function preview(over: Partial<chat.RevertPreview> = {}): chat.RevertPreview {
  return { Message: 3, Files: [plan("a.go", "clean"), plan("b.go", "changed_after"), plan("c.go", "changed_between")], Patch: PATCH, HeadMoved: false, Unavailable: "", ...over };
}

function revert(State: string, over: Partial<history.Revert> = {}): history.Revert {
  return { ID: 1, SessionID: "s", Message: 3, Kind: "all", Before: "", After: "", Paths: [], State, CreatedAt: "", ...over } as history.Revert;
}

function result(State: string, over: Partial<chat.RevertResult> = {}): chat.RevertResult {
  return { Revert: revert(State), Written: [], Kept: [], Failed: [], ...over };
}

const terminal = (id: number, extra: Partial<history.Message> = {}): history.Message =>
  ({ ...tstMessage(id, "assistant", ""), Content: [{ type: "tool_use", id: "t" + id, name: "terminal", input: { command: "make" } }], ...extra }) as unknown as history.Message;

function view(over: Partial<chat.State> = {}): SessionView {
  return fromState(tstState("s", { Messages: [tstMessage(3, "user", "third")], ...over }));
}

function dialog(chatOver: Record<string, unknown>, v = view()) {
  const b = fakeBackend({ chat: { PreviewRevert: vi.fn().mockResolvedValue(preview()), ...chatOver } });
  const onClose = vi.fn();
  render(
    <BackendContext.Provider value={b}>
      <RevertDialog view={v} message={3} onClose={onClose} />
    </BackendContext.Provider>,
  );
  return { b, onClose };
}

// «Файлы и диалог» и «Чужие правки не теряются»: чужие — только явным выбором.
test("the list separates this chat's files from files changed by someone else", async () => {
  const { b } = dialog({ Revert: vi.fn().mockResolvedValue(result("done", { Written: ["a.go"], Kept: ["b.go", "c.go"] })) });
  const mine = await screen.findByRole("region", { name: "Files to revert" });
  expect(within(mine).getAllByRole("listitem").map((l) => l.textContent)).toEqual(["a.go"]);
  const foreign = screen.getByRole("region", { name: "Changed by someone else" });
  expect(foreign.textContent).toContain("b.go — changed by someone else after this chat");
  expect(foreign.textContent).toContain("c.go — changed by someone else between this chat's edits");
  expect((screen.getByRole("checkbox", { name: "Overwrite b.go" }) as HTMLInputElement).checked).toBe(false);
  expect(screen.getByText("-new")).toBeTruthy(); // диф до подтверждения
  await userEvent.click(screen.getByRole("button", { name: "Revert" }));
  expect(b.chat.Revert).toHaveBeenCalledWith("s", 3, "all", preview().Files, []);
  const outcome = await screen.findByRole("status", { name: "Revert result" });
  expect(outcome.textContent).toContain("Reverted: a.go");
  expect(outcome.textContent).toContain("Left as they are, changed by someone else: b.go, c.go");
});

test("a file changed by someone else is overwritten only when chosen", async () => {
  const { b } = dialog({ Revert: vi.fn().mockResolvedValue(result("done")) });
  await userEvent.click(await screen.findByRole("checkbox", { name: "Overwrite c.go" }));
  await userEvent.click(screen.getByRole("checkbox", { name: "Overwrite b.go" }));
  await userEvent.click(screen.getByRole("checkbox", { name: "Overwrite c.go" }));
  await userEvent.click(screen.getByRole("button", { name: "Revert" }));
  expect(b.chat.Revert).toHaveBeenCalledWith("s", 3, "all", preview().Files, ["b.go"]);
});

// «Только диалог» и «Только файлы».
test("only the chat leaves files alone; only files keeps the messages", async () => {
  const { b } = dialog({ Revert: vi.fn().mockResolvedValue(result("done")) });
  await userEvent.click(await screen.findByRole("checkbox", { name: "Overwrite b.go" }));
  await userEvent.click(screen.getByRole("radio", { name: "Only chat" }));
  expect(screen.getByText(/Files stay as they are/)).toBeTruthy();
  expect(screen.queryByRole("region", { name: "Files to revert" })).toBeNull();
  await userEvent.click(screen.getByRole("radio", { name: "Only files" }));
  expect(screen.getByText(/The messages stay/)).toBeTruthy();
  await userEvent.click(screen.getByRole("radio", { name: "Only chat" }));
  await userEvent.click(screen.getByRole("button", { name: "Revert" }));
  expect(b.chat.Revert).toHaveBeenCalledWith("s", 3, "dialog", [], []);
});

test("only files sends the shown list", async () => {
  const { b } = dialog({ Revert: vi.fn().mockResolvedValue(result("done")) });
  await userEvent.click(await screen.findByRole("radio", { name: "Only files" }));
  await userEvent.click(screen.getByRole("button", { name: "Revert" }));
  expect(b.chat.Revert).toHaveBeenCalledWith("s", 3, "files", preview().Files, []);
});

// «Коммит после выбранного сообщения» и «Игнорируемый файл».
test("a moved HEAD and commands after the message are warned about", async () => {
  dialog({ PreviewRevert: vi.fn().mockResolvedValue(preview({ HeadMoved: true })) }, view({ Messages: [tstMessage(3, "user", "third"), terminal(4)] }));
  expect(await screen.findByText("Commits made after this message stay, and HEAD does not move.")).toBeTruthy();
  expect(screen.getByText(/Ignored files, new files over 10 MiB, separate git repositories.*without git.*secrets and dependency folders/)).toBeTruthy();
});

test("without commands after the message there is no warning about ignored files", async () => {
  const edit = { ...tstMessage(5, "assistant", ""), Content: [{ type: "tool_use", id: "e5", name: "edit_file", input: {} }] } as unknown as history.Message;
  dialog({}, view({ Messages: [terminal(2), tstMessage(3, "user", "third"), terminal(4, { RevertedBy: 9 }), edit] }));
  await screen.findByRole("region", { name: "Files to revert" });
  expect(screen.queryByText(/Ignored files/)).toBeNull();
  expect(screen.queryByText(/HEAD does not move/)).toBeNull();
});

// «Старый диалог»: снимков нет — откат файлов недоступен с причиной.
test("without snapshots only the chat can be reverted", async () => {
  dialog({ PreviewRevert: vi.fn().mockResolvedValue(preview({ Files: null, Patch: "", Unavailable: "the snapshots were removed after 30 days" })) });
  expect(await screen.findByText("Files cannot be reverted: the snapshots were removed after 30 days")).toBeTruthy();
  expect((screen.getByRole("radio", { name: "Files and chat" }) as HTMLInputElement).disabled).toBe(true);
  expect((screen.getByRole("radio", { name: "Only files" }) as HTMLInputElement).disabled).toBe(true);
  expect((screen.getByRole("radio", { name: "Only chat" }) as HTMLInputElement).checked).toBe(true);
});

// «Сбой посреди отката»: видно, что возвращено и что нет; повтор и отмена.
test("a broken revert names the files and offers retry and undo", async () => {
  const broken = result("applying", { Written: ["a.go"], Failed: [{ Path: "b.go", Error: "permission denied" }] });
  const { b } = dialog({
    Revert: vi.fn().mockResolvedValue(broken),
    RetryRevert: vi.fn().mockResolvedValue(result("done", { Written: ["b.go"] })),
    Unrevert: vi.fn().mockResolvedValue(result("undone")),
  });
  await userEvent.click(await screen.findByRole("button", { name: "Revert" }));
  expect((await screen.findByRole("list", { name: "Not written" })).textContent).toContain("b.go: permission denied");
  expect(screen.getByText("The revert did not finish.")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Retry" }));
  expect(b.chat.RetryRevert).toHaveBeenCalledWith("s");
  expect(await screen.findByText("Reverted: b.go")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "Undo the revert" }));
  expect(b.chat.Unrevert).toHaveBeenCalledWith("s", []);
  expect(await screen.findByText("The revert is undone.")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Undo the revert" })).toBeNull();
});

test("a refused revert shows the reason and keeps the dialog", async () => {
  dialog({ Revert: vi.fn().mockRejectedValue(new Error("revert: the turn is running")) });
  await userEvent.click(await screen.findByRole("button", { name: "Revert" }));
  expect((await screen.findByRole("alert")).textContent).toContain("the turn is running");
  expect(screen.getByRole("button", { name: "Revert" })).toBeTruthy();
});

function bar(v: SessionView, chatOver: Record<string, unknown>, locked = "") {
  const b = fakeBackend({ chat: chatOver });
  render(
    <BackendContext.Provider value={b}>
      <RevertBar view={v} locked={locked} />
    </BackendContext.Provider>,
  );
  return b;
}

// «Передумал» и «Правка между откатом и отменой».
test("the last revert can be undone, and a file changed since stays and is named", async () => {
  const b = bar(view({ Revert: revert("done") }), { Unrevert: vi.fn().mockResolvedValue(result("undone", { Written: ["a.go"], Kept: ["b.go"] })) });
  await userEvent.click(screen.getByRole("button", { name: "Undo the revert" }));
  expect(b.chat.Unrevert).toHaveBeenCalledWith("s", []);
  const outcome = await screen.findByRole("status", { name: "Revert result" });
  expect(outcome.textContent).toContain("Restored: a.go");
  expect(outcome.textContent).toContain("Left as they are, changed by someone else: b.go");
  await userEvent.click(screen.getByRole("button", { name: "Dismiss" }));
});

test("a sealed or undone revert offers nothing; a broken one offers retry", async () => {
  const { unmount } = render(<RevertBar view={view({ Revert: revert("sealed") })} locked="" />);
  expect(screen.queryByRole("status")).toBeNull();
  unmount();
  const b = bar(view({ Revert: revert("applying") }), { RetryRevert: vi.fn().mockResolvedValue(result("done")) });
  await userEvent.click(screen.getByRole("button", { name: "Retry" }));
  expect(b.chat.RetryRevert).toHaveBeenCalledWith("s");
});

test("during a turn the revert cannot be undone", () => {
  bar(view({ Revert: revert("done") }), {}, "Stop the turn to revert");
  expect((screen.getByRole("button", { name: "Undo the revert" }) as HTMLButtonElement).disabled).toBe(true);
});

function chatView(v: SessionView, chatOver: Record<string, unknown> = {}) {
  const b = fakeBackend({ chat: { ActionDiffs: vi.fn().mockResolvedValue([]), Models: vi.fn().mockResolvedValue([]), PreviewRevert: vi.fn().mockResolvedValue(preview()), ...chatOver } });
  const onFork = vi.fn();
  render(
    <BackendContext.Provider value={b}>
      <ChatView view={v} onFork={onFork} />
    </BackendContext.Provider>,
  );
  return { b, onFork };
}

test("an own message opens the revert window; the model's replies have no such buttons", async () => {
  chatView(view({ Messages: [tstMessage(3, "user", "third"), tstMessage(4, "assistant", "done")] }));
  expect(screen.getAllByRole("button", { name: "Revert…" })).toHaveLength(1);
  await userEvent.click(screen.getByRole("button", { name: "Revert…" }));
  expect(await screen.findByRole("dialog", { name: "Revert" })).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(screen.queryByRole("dialog", { name: "Revert" })).toBeNull();
});

// «Откат во время хода недоступен до остановки».
test("during a turn the revert button is off with the reason", () => {
  chatView(view({ Turns: [tstTurn(1, "running")] }));
  const button = screen.getByRole("button", { name: "Revert…" }) as HTMLButtonElement;
  expect(button.disabled).toBe(true);
  expect(button.title).toBe("Stop the turn to revert");
});

// «Ответвление»: новый диалог открывается во вкладке.
test("fork opens the new chat", async () => {
  const { b, onFork } = chatView(view(), { Fork: vi.fn().mockResolvedValue({ ID: "s2" }) });
  await userEvent.click(screen.getByRole("button", { name: "Fork" }));
  expect(b.chat.Fork).toHaveBeenCalledWith("s", 3);
  expect(onFork).toHaveBeenCalledWith("s2");
});

test("a failed fork shows the reason", async () => {
  chatView(view(), { Fork: vi.fn().mockRejectedValue(new Error("fork chat: no such message")) });
  await userEvent.click(screen.getByRole("button", { name: "Fork" }));
  expect((await screen.findByRole("alert")).textContent).toContain("no such message");
});

// Сценарий 7.3: плашка отката одна, сколько бы раз ни менялись соседи в окне диалога,
// и уходит, когда откат больше нельзя отменить.
test("the revert bar stays single while the chat updates and goes away after the next message", async () => {
  const b = fakeBackend({ chat: { ActionDiffs: vi.fn().mockResolvedValue([]), Models: vi.fn().mockResolvedValue([]), PreviewRevert: vi.fn().mockResolvedValue(preview()) } });
  const at = (v: SessionView) => (
    <BackendContext.Provider value={b}>
      <ChatView view={v} />
    </BackendContext.Provider>
  );
  const done = view({ Messages: [tstMessage(3, "user", "third")], Revert: revert("done") });
  const { rerender } = render(at(done));
  for (let i = 0; i < 3; i++) {
    await userEvent.click(screen.getByRole("button", { name: "Revert…" }));
    await screen.findByRole("dialog", { name: "Revert" });
    await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
    rerender(at(view({ Messages: [tstMessage(3, "user", "third"), tstMessage(4 + i, "assistant", "notice")], Revert: revert("done") })));
  }
  expect(screen.getAllByRole("status", { name: "Last revert" })).toHaveLength(1);
  rerender(at(view({ Messages: [tstMessage(3, "user", "third"), tstMessage(9, "user", "next")], Revert: null as never })));
  expect(screen.queryAllByRole("status", { name: "Last revert" })).toHaveLength(0);
});
