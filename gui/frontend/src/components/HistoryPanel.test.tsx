import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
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
