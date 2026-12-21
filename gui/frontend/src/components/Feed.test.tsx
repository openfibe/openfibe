import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import { Feed } from "./Feed";
import { feedItems, type FeedItem } from "../feed/items";
import { applyEvent, fromState } from "../chat/session";
import { tstMessage, tstState } from "../test/state";
import type { native } from "../api/models";
import { fakeBackend } from "../test/fakeBackend";

const patch = "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,2 @@\n-a0\n+a1\n+added\n";

function withBackend(ui: React.ReactElement, backend = fakeBackend()) {
  return render(<BackendContext.Provider value={backend}>{ui}</BackendContext.Provider>);
}

// Правка файла: диф правки с числом добавленных и удалённых строк.
test("a file edit shows its diff with added and removed counts", () => {
  const items: FeedItem[] = [
    {
      kind: "tool", key: "k", id: "e1", name: "edit_file", input: { path: "a.go", old_string: "a0", new_string: "a1\nadded" },
      result: { text: "ok", isError: false },
      diff: { Action: 1, Message: 1, ToolID: "e1", Tool: "edit_file", Unavailable: "", Files: [{ Path: "a.go", Added: 2, Removed: 1, Binary: false, Large: false, Patch: patch }] },
    },
  ];
  withBackend(<Feed items={items} />);
  expect(screen.getByLabelText("2 added, 1 removed")).toBeTruthy();
  expect(screen.getByText("+added")).toBeTruthy();
  expect(screen.getByText("-a0")).toBeTruthy();
});

test("a command shows its exit code and output", () => {
  const items: FeedItem[] = [
    { kind: "tool", key: "k", id: "t1", name: "terminal", input: { command: "go test ./..." }, result: { text: "exit=1\n--- FAIL: TestX", isError: false } },
  ];
  withBackend(<Feed items={items} />);
  expect(screen.getByText("go test ./...")).toBeTruthy();
  expect(screen.getByText(/exit 1/)).toBeTruthy();
  expect(screen.getByText("--- FAIL: TestX")).toBeTruthy();
});

test("file links open the viewer and external links go through Go", async () => {
  const onOpenFile = vi.fn();
  const backend = fakeBackend();
  withBackend(<Feed items={[{ kind: "text", key: "k", text: "see a.go:3 or [docs](https://go.dev)" }]} onOpenFile={onOpenFile} />, backend);
  await userEvent.click(screen.getByText("a.go:3"));
  expect(onOpenFile).toHaveBeenCalledWith("a.go", 3);
  const link = screen.getByText("docs");
  expect(link.getAttribute("title")).toBe("https://go.dev");
  await userEvent.click(link);
  expect(backend.dialogs.OpenURL).toHaveBeenCalledWith("https://go.dev");
});

test("saving a streamed reply keeps the visible text in place", () => {
  const view = fromState(tstState("s", {
    Messages: [tstMessage(7, "user", "start"), tstMessage(8, "assistant", "First.")],
    Partial: [{ Kind: "text", Index: 3, Text: "Checking." } as native.StreamEvent],
  }));
  const backend = fakeBackend();
  const feed = (v: typeof view) => <BackendContext.Provider value={backend}><Feed items={feedItems(v)} /></BackendContext.Provider>;
  const { rerender } = render(feed(view));
  const text = screen.getByText("Checking.");
  expect(text.closest(".streaming")).toBeTruthy();

  const call = applyEvent(view, {
    SessionID: "s", Seq: 1, Kind: "message", Partial: view.partial,
    Message: tstMessage(9, "assistant", "", {
      Content: [{ type: "tool_use", id: "exec-late", name: "read_file", input: { path: "a.go" } }] as never,
    }),
  });
  rerender(feed(call.view));
  expect(screen.getByText("Checking.")).toBe(text);

  const saved = applyEvent(call.view, { SessionID: "s", Seq: 2, Kind: "message", Message: tstMessage(11, "assistant", "Checking.") });
  rerender(feed(saved.view));
  expect(screen.getByText("Checking.")).toBe(text);
  expect(text.closest(".streaming")).toBeNull();
});

// Чтение истории во время ответа: лента не прокручивается сама и предлагает
// перейти к концу.
test("reading history while the answer streams keeps the position", () => {
  const text = (t: string): FeedItem[] => [{ kind: "text", key: "p", text: t, streaming: true }];
  const { rerender } = withBackend(<Feed items={text("a")} />);
  const log = screen.getByRole("log");
  let height = 1000;
  Object.defineProperty(log, "scrollHeight", { configurable: true, get: () => height });
  Object.defineProperty(log, "clientHeight", { configurable: true, get: () => 200 });

  // Внизу: новый текст прокручивает к концу.
  rerender(<BackendContext.Provider value={fakeBackend()}><Feed items={text("ab")} /></BackendContext.Provider>);
  expect(log.scrollTop).toBe(1000);

  // Пользователь ушёл вверх.
  act(() => {
    log.scrollTop = 100;
    log.dispatchEvent(new Event("scroll"));
  });
  height = 1400;
  rerender(<BackendContext.Provider value={fakeBackend()}><Feed items={text("abc")} /></BackendContext.Provider>);
  expect(log.scrollTop).toBe(100);
  const jump = screen.getByRole("button", { name: "Jump to latest" });
  act(() => jump.click());
  expect(log.scrollTop).toBe(1400);
  expect(screen.queryByRole("button", { name: "Jump to latest" })).toBeNull();

  // Ушёл вверх, потом сам вернулся вниз: предложение пропадает.
  act(() => {
    log.scrollTop = 100;
    log.dispatchEvent(new Event("scroll"));
  });
  rerender(<BackendContext.Provider value={fakeBackend()}><Feed items={text("abcd")} /></BackendContext.Provider>);
  expect(screen.getByRole("button", { name: "Jump to latest" })).toBeTruthy();
  act(() => {
    log.scrollTop = 1200;
    log.dispatchEvent(new Event("scroll"));
  });
  expect(screen.queryByRole("button", { name: "Jump to latest" })).toBeNull();
});

test("clicking a link never navigates the window", () => {
  withBackend(<Feed items={[{ kind: "text", key: "k", text: "[docs](https://go.dev) a.go:1" }]} />);
  for (const name of ["docs", "a.go:1"]) {
    const ev = new MouseEvent("click", { bubbles: true, cancelable: true });
    act(() => {
      screen.getByText(name).dispatchEvent(ev);
    });
    expect(ev.defaultPrevented).toBe(true);
  }
});

// Ошибка отрисовки одного элемента не снимает ленту (ревью этапа 4).
test("an item that fails to render is replaced by a note, the rest stays", async () => {
  const markdown = await import("../feed/markdown");
  const spy = vi.spyOn(markdown, "renderMarkdown").mockImplementation((text: string) => {
    if (text === "boom") throw new Error("render failed");
    return `<p>${text}</p>`;
  });
  const err = vi.spyOn(console, "error").mockImplementation(() => {});
  render(
    <Feed
      items={[
        { kind: "user", key: "u1", message: 1, text: "boom" },
        { kind: "text", key: "t1", text: "still here", streaming: false } as never,
      ]}
    />,
  );
  expect(screen.getByText(/This item cannot be shown: render failed/)).toBeTruthy();
  expect(screen.getByText("still here")).toBeTruthy();
  spy.mockRestore();
  err.mockRestore();
});

// Ошибка без текста и ошибка в разборе самого элемента тоже ловятся (повторное ревью).
test("an error without a message and a broken item are caught too", async () => {
  const markdown = await import("../feed/markdown");
  const spy = vi.spyOn(markdown, "renderMarkdown").mockImplementation((text: string) => {
    if (text === "boom") throw new Error("");
    return `<p>${text}</p>`;
  });
  const err = vi.spyOn(console, "error").mockImplementation(() => {});
  render(
    <Feed
      items={[
        { kind: "user", key: "u1", message: 1, text: "boom" },
        { kind: "card", key: "c1" } as never,
        { kind: "text", key: "t1", text: "still here", streaming: false } as never,
      ]}
    />,
  );
  expect(screen.getAllByText(/This item cannot be shown/)).toHaveLength(2);
  expect(screen.getByText("still here")).toBeTruthy();
  spy.mockRestore();
  err.mockRestore();
});

// Одиночный перевод строки у пользователя — перенос, в ответе модели — по правилам Markdown.
test("a user message keeps its lines, an answer follows Markdown", () => {
  const { container } = render(
    <Feed
      items={[
        { kind: "user", key: "u1", message: 1, text: "one\ntwo" },
        { kind: "text", key: "t1", text: "three\nfour", streaming: false },
      ]}
    />,
  );
  expect(container.querySelectorAll(".msg.user br")).toHaveLength(1);
  const answer = container.querySelector(".msg.assistant");
  expect(answer?.textContent).toContain("three");
  expect(answer?.querySelectorAll("br")).toHaveLength(0);
});
