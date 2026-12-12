import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { BackendContext } from "../api/backend";
import type { chat } from "../api/models";
import { fakeBackend } from "../test/fakeBackend";
import { CHANGES_POLL, ChangesPanel } from "./ChangesPanel";

const fd = (Path: string, Added = 1, Removed = 0, Patch = `diff --git a/${Path} b/${Path}\n@@ -1 +1 @@\n+x\n`): chat.FileDiff => ({
  Path, Added, Removed, Binary: false, Large: false, Patch,
});

function setup(working: () => chat.Changes | Error, session: () => chat.Changes = () => ({ Files: [fd("a.go")], Omitted: 0, Unavailable: "" }), chatId: string | null = "s1", selected: string | null = null) {
  const backend = fakeBackend();
  const WorkingChanges = vi.fn(async () => {
    const c = working();
    if (c instanceof Error) throw c;
    return c;
  });
  const SessionChanges = vi.fn(async () => session());
  Object.assign(backend.chat, { WorkingChanges, SessionChanges });
  const onSelect = vi.fn();
  const ui = (sel: string | null) => (
    <BackendContext.Provider value={backend}>
      <ChangesPanel repo="/p" chat={chatId} selected={sel} onSelect={onSelect} />
    </BackendContext.Provider>
  );
  const view = render(ui(selected));
  return { WorkingChanges, SessionChanges, onSelect, rerender: (sel: string | null) => view.rerender(ui(sel)) };
}

const paths = () => [...document.querySelectorAll(".changes-list .change-path")].map((e) => e.textContent);

afterEach(() => vi.useRealTimers());

// Сценарий «Изменения диалога»: «этот диалог» — только файлы диалога, «рабочая копия» — все.
test("the working copy lists every change and this chat only the chat's files", async () => {
  const { WorkingChanges, SessionChanges } = setup(() => ({ Files: [fd("a.go", 2, 1), fd("b.go")], Omitted: 0, Unavailable: "" }));
  await waitFor(() => expect(paths()).toEqual(["a.go", "b.go"]));
  expect(WorkingChanges).toHaveBeenCalledWith("/p");
  expect(screen.getAllByLabelText("2 added, 1 removed").length).toBe(1);
  fireEvent.click(screen.getByRole("button", { name: "This chat" }));
  await waitFor(() => expect(paths()).toEqual(["a.go"]));
  expect(SessionChanges).toHaveBeenCalledWith("s1");
  expect(screen.getByRole("button", { name: "This chat" }).getAttribute("aria-pressed")).toBe("true");
});

test("without an open chat only the working copy is offered", async () => {
  const { SessionChanges } = setup(() => ({ Files: [fd("a.go")], Omitted: 0, Unavailable: "" }), undefined, null);
  await waitFor(() => expect(paths()).toEqual(["a.go"]));
  expect((screen.getByRole("button", { name: "This chat" }) as HTMLButtonElement).disabled).toBe(true);
  expect(SessionChanges).not.toHaveBeenCalled();
});

test("a click opens the diff of the file", async () => {
  const { onSelect } = setup(() => ({ Files: [fd("a.go")], Omitted: 0, Unavailable: "" }));
  await waitFor(() => expect(paths()).toEqual(["a.go"]));
  fireEvent.click(screen.getByText("a.go"));
  expect(onSelect).toHaveBeenCalledWith(fd("a.go"));
});

test("no changes, a reason, files not shown and an error are all said", async () => {
  let next: chat.Changes | Error = { Files: null, Omitted: 0, Unavailable: "" };
  setup(() => next);
  await screen.findByText("No changes");
  next = { Files: null, Omitted: 0, Unavailable: "the project is not a git repository" };
  fireEvent.click(screen.getByRole("button", { name: "Refresh changes" }));
  await screen.findByText("the project is not a git repository");
  next = { Files: [fd("a.go")], Omitted: 3, Unavailable: "" };
  fireEvent.click(screen.getByRole("button", { name: "Refresh changes" }));
  await screen.findByText("3 more files not shown");
  next = new Error("git failed");
  fireEvent.click(screen.getByRole("button", { name: "Refresh changes" }));
  expect((await screen.findByRole("alert")).textContent).toContain("git failed");
  // Ошибка не стирает прежний список, а следующий удачный ответ убирает её.
  expect(paths()).toEqual(["a.go"]);
  next = { Files: [fd("b.go")], Omitted: 0, Unavailable: "" };
  fireEvent.click(screen.getByRole("button", { name: "Refresh changes" }));
  await waitFor(() => expect(paths()).toEqual(["b.go"]));
  expect(screen.queryByRole("alert")).toBeNull();
});

// Диалог закрыт, пока выбран «этот диалог»: список — снова рабочая копия.
test("the working copy comes back when the chat goes away", async () => {
  const backend = fakeBackend();
  Object.assign(backend.chat, {
    WorkingChanges: vi.fn(async () => ({ Files: [fd("w.go")], Omitted: 0, Unavailable: "" })),
    SessionChanges: vi.fn(async () => ({ Files: [fd("s.go")], Omitted: 0, Unavailable: "" })),
  });
  const ui = (id: string | null) => (
    <BackendContext.Provider value={backend}>
      <ChangesPanel repo="/p" chat={id} selected={null} onSelect={() => {}} />
    </BackendContext.Provider>
  );
  const view = render(ui("s1"));
  fireEvent.click(screen.getByRole("button", { name: "This chat" }));
  await waitFor(() => expect(paths()).toEqual(["s.go"]));
  view.rerender(ui(null));
  await waitFor(() => expect(paths()).toEqual(["w.go"]));
  expect(screen.getByRole("button", { name: "Working copy" }).getAttribute("aria-pressed")).toBe("true");
});

// Большой диф: заголовок тот же, а счёт строк вырос — открытый диф обновляется.
test("an open large diff follows its line counts", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  const big = (Added: number): chat.FileDiff => ({ Path: "big.txt", Added, Removed: 0, Binary: false, Large: true, Patch: "diff --git a/big.txt b/big.txt\n" });
  let added = 10;
  const { onSelect } = setup(() => ({ Files: [big(added)], Omitted: 0, Unavailable: "" }), undefined, "s1", "big.txt");
  await waitFor(() => expect(paths()).toEqual(["big.txt"]));
  added = 20;
  await act(async () => {
    await vi.advanceTimersByTimeAsync(CHANGES_POLL + 100);
  });
  expect(onSelect).toHaveBeenLastCalledWith(big(20));
});

test("the list refreshes while the window is visible and the open diff follows it", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  let files = [fd("a.go"), fd("b.go")];
  const { WorkingChanges, onSelect } = setup(() => ({ Files: files, Omitted: 0, Unavailable: "" }), undefined, "s1", "a.go");
  await waitFor(() => expect(paths()).toEqual(["a.go", "b.go"]));
  // Тот же диф — выбранный файл не трогается.
  await act(async () => {
    await vi.advanceTimersByTimeAsync(CHANGES_POLL + 100);
  });
  expect(onSelect).not.toHaveBeenCalled();
  files = [fd("a.go", 1, 0, "diff --git a/a.go b/a.go\n@@ -1 +1 @@\n+z\n"), fd("b.go")]; // тот же счёт, другой текст
  await act(async () => {
    await vi.advanceTimersByTimeAsync(CHANGES_POLL + 100);
  });
  expect(onSelect).toHaveBeenLastCalledWith(files[0]);
  // Файл больше не изменён — диф закрывается.
  files = [fd("b.go")];
  await act(async () => {
    await vi.advanceTimersByTimeAsync(CHANGES_POLL + 100);
  });
  expect(onSelect).toHaveBeenLastCalledWith(null);

  Object.defineProperty(document, "visibilityState", { value: "hidden", configurable: true });
  try {
    const calls = WorkingChanges.mock.calls.length;
    await act(async () => {
      await vi.advanceTimersByTimeAsync(3 * CHANGES_POLL);
    });
    expect(WorkingChanges.mock.calls.length).toBe(calls);
  } finally {
    Object.defineProperty(document, "visibilityState", { value: "visible", configurable: true });
  }
});

// Ответ на прежний режим, пришедший позже, не подменяет список нового.
test("a late answer for the previous view is dropped", async () => {
  let resolve: (c: chat.Changes) => void = () => {};
  const backend = fakeBackend();
  let first = true;
  Object.assign(backend.chat, {
    WorkingChanges: vi.fn(() => {
      if (!first) return Promise.resolve({ Files: [fd("w.go")], Omitted: 0, Unavailable: "" });
      first = false;
      return new Promise<chat.Changes>((r) => (resolve = r));
    }),
    SessionChanges: vi.fn(async () => ({ Files: [fd("s.go")], Omitted: 0, Unavailable: "" })),
  });
  render(
    <BackendContext.Provider value={backend}>
      <ChangesPanel repo="/p" chat="s1" selected={null} onSelect={() => {}} />
    </BackendContext.Provider>,
  );
  fireEvent.click(screen.getByRole("button", { name: "This chat" }));
  await waitFor(() => expect(paths()).toEqual(["s.go"]));
  await act(async () => resolve({ Files: [fd("late.go")], Omitted: 0, Unavailable: "" }));
  expect(paths()).toEqual(["s.go"]);
});

test("a late error for the previous view is dropped", async () => {
  let reject: (e: Error) => void = () => {};
  const backend = fakeBackend();
  Object.assign(backend.chat, {
    WorkingChanges: vi.fn(() => new Promise<chat.Changes>((_, r) => (reject = r))),
    SessionChanges: vi.fn(async () => ({ Files: [fd("s.go")], Omitted: 0, Unavailable: "" })),
  });
  render(
    <BackendContext.Provider value={backend}>
      <ChangesPanel repo="/p" chat="s1" selected={null} onSelect={() => {}} />
    </BackendContext.Provider>,
  );
  fireEvent.click(screen.getByRole("button", { name: "This chat" }));
  await waitFor(() => expect(paths()).toEqual(["s.go"]));
  await act(async () => reject(new Error("old failure")));
  expect(screen.queryByRole("alert")).toBeNull();
});
