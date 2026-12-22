import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import type { chat } from "../api/models";
import { treeChanged } from "./Worktree";
import { HistoryPanel } from "./HistoryPanel";
import { fakeBackend } from "../test/fakeBackend";
import { tstSession } from "../test/state";

function setup(list: ReturnType<typeof vi.fn>, chat: Record<string, unknown> = {}) {
  const onOpen = vi.fn();
  const onDeleted = vi.fn();
  const backend = fakeBackend({ chat: { List: list, ...chat } });
  render(
    <BackendContext.Provider value={backend}>
      <HistoryPanel repo="/src/proj" onOpen={onOpen} onDeleted={onDeleted} />
    </BackendContext.Provider>,
  );
  return { backend, onOpen, onDeleted };
}

test("closed sessions refresh carry progress on background decisions", async () => {
  const Carry = { State: "active", Closed: 1, Total: 2, NeedsDecision: false };
  const { backend } = setup(vi.fn(async () => [{ ...tstSession("x", "task"), Carry: { ...Carry } }]));
  expect(await screen.findByText("Auto 1/2")).toBeTruthy();
  Carry.NeedsDecision = true;
  act(() => backend.emit({ SessionID: "x", Kind: "pending", Seq: 1 }));
  expect(await screen.findByText("Needs attention 1/2")).toBeTruthy();
  Carry.State = "done";
  Carry.Closed = 2;
  act(() => backend.emit({ SessionID: "x", Kind: "follow", Seq: 2 }));
  expect(await screen.findByText("Done 2/2")).toBeTruthy();
});

// Поиск по тексту: слово только внутри сообщения — поиск ядра (List) его находит.
test("search passes the word to the core and shows the chats it found", async () => {
  const list = vi.fn(async (_repo: string, q: string) =>
    q === "limiter" ? [tstSession("x", "fix things")] : [tstSession("x", "fix things"), tstSession("y", "parser")],
  );
  setup(list);
  expect(await screen.findByRole("button", { name: "parser" })).toBeTruthy();
  await userEvent.type(screen.getByRole("searchbox", { name: "Search chats" }), "limiter");
  await waitFor(() => expect(screen.queryByRole("button", { name: "parser" })).toBeNull());
  expect(list).toHaveBeenLastCalledWith("/src/proj", "limiter");
  expect(screen.getByRole("button", { name: "fix things" })).toBeTruthy();
});

test("a chat opens in a tab, is renamed and deleted after confirmation", async () => {
  let title = "old name";
  const list = vi.fn(async () => [tstSession("x", title)]);
  const setTitle = vi.fn(async (_id: string, t: string) => {
    title = t;
  });
  const del = vi.fn();
  const { onOpen, onDeleted } = setup(list, { SetTitle: setTitle, Delete: del });
  await userEvent.click(await screen.findByRole("button", { name: "old name" }));
  expect(onOpen).toHaveBeenCalledWith("x");

  await userEvent.click(screen.getByRole("button", { name: "Rename old name" }));
  const input = screen.getByRole("textbox", { name: "Chat title" });
  await userEvent.clear(input);
  await userEvent.type(input, "limiter fix{Enter}");
  expect(setTitle).toHaveBeenCalledWith("x", "limiter fix");
  expect(await screen.findByRole("button", { name: "limiter fix" })).toBeTruthy();

  await userEvent.click(screen.getByRole("button", { name: "Delete limiter fix" }));
  expect(del).not.toHaveBeenCalled();
  await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(del).not.toHaveBeenCalled();
  await userEvent.click(screen.getByRole("button", { name: "Delete limiter fix" }));
  const dialog = screen.getByRole("alertdialog", { name: "Delete chat" });
  await userEvent.click(dialog.querySelector("button")!);
  expect(del).toHaveBeenCalledWith("x");
  expect(onDeleted).toHaveBeenCalledWith("x");
});

test("removed copies are muted, described and still open by ID in search", async () => {
  const title = "Reproduce a very long chat title that should be shown in full on hover";
  const saved = { ...tstSession("a", title), CopyRemoved: true };
  const list = vi.fn(async (_repo: string, query: string) => query ? [saved] : [saved, tstSession("b", title)]);
  const { onOpen, backend } = setup(list);
  const [removed, active] = await screen.findAllByRole("button", { name: title });
  expect(removed.classList.contains("copy-removed")).toBe(true);
  expect(removed.title).toBe(title + " — Worktree removed");
  expect(active.title).toBe(title);
  expect(active.classList.contains("copy-removed")).toBe(false);
  await userEvent.type(screen.getByRole("searchbox"), "repro");
  await waitFor(() => expect(screen.getAllByRole("button", { name: title })).toHaveLength(1));
  await userEvent.click(screen.getByRole("button", { name: title, description: "Worktree removed" }));
  expect(onOpen).toHaveBeenCalledWith("a");
  expect(backend.chat.Worktree).not.toHaveBeenCalled();
});

test("removal refreshes history and a slow earlier response cannot undo it", async () => {
  const session = tstSession("a", "Project notes");
  let complete!: (rows: typeof session[]) => void;
  const list = vi.fn().mockReturnValueOnce(new Promise((resolve) => { complete = resolve; }))
    .mockResolvedValue([{ ...session, CopyRemoved: true }]);
  setup(list);
  await waitFor(() => expect(list).toHaveBeenCalledTimes(1));
  act(() => treeChanged({ ID: "a", State: "removed" } as chat.TreeView));
  const button = await screen.findByRole("button", { name: "Project notes", description: "Worktree removed" });
  await act(async () => complete([session]));
  expect(screen.getByRole("button", { name: "Project notes", description: "Worktree removed" })).toBe(button);
});
