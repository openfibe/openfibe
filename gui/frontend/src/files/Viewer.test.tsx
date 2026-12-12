import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { BackendContext } from "../api/backend";
import { fakeBackend } from "../test/fakeBackend";
import { formatSize, toRel, Viewer } from "./Viewer";

type Content = { Path: string; Size: number; Binary: boolean; Truncated: boolean; Text: string; Version: string };

function file(text: string, version = "1", over: Partial<Content> = {}): Content {
  return { Path: "a.txt", Size: text.length, Binary: false, Truncated: false, Text: text, Version: version, ...over };
}

function setup(read: (path: string) => Content | Error, at = { path: "a.txt", nonce: 1 } as { path: string; line?: number; nonce: number }) {
  const version = vi.fn(async (_root: string, path: string) => {
    const c = read(path);
    if (c instanceof Error) throw c;
    return c.Version;
  });
  const backend = fakeBackend();
  Object.assign(backend.files, {
    Read: vi.fn(async (_root: string, path: string) => {
      const c = read(path);
      if (c instanceof Error) throw c;
      return c;
    }),
    Version: version,
  });
  const onClose = vi.fn();
  const view = render(
    <BackendContext.Provider value={backend}>
      <Viewer repo="/p" at={at} onClose={onClose} />
    </BackendContext.Provider>,
  );
  return { backend, view, onClose, version };
}

const band = () => document.querySelector<HTMLElement>(".current-line")?.dataset.line;

afterEach(() => vi.useRealTimers());

test("a file opens with numbered lines", async () => {
  setup(() => file("one\ntwo\nthree\n"));
  await screen.findByText(/one two three/);
  expect(screen.getByLabelText("Line numbers").textContent).toBe("1\n2\n3");
  expect(screen.getByText("a.txt")).toBeTruthy();
});

test("go code is highlighted", async () => {
  setup(() => file("package a\n", "1", { Path: "a.go" }), { path: "a.go", nonce: 1 });
  await waitFor(() => expect(document.querySelector(".code .line")).toBeTruthy());
  expect(document.querySelector(".code")?.textContent).toContain("package a");
});

// Сценарий «Изменение агентом»: новое содержимое без действий пользователя, прокрутка на месте.
test("a file changed on disk is shown again and keeps its scroll", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  let current = file("old\n".repeat(50), "1");
  const { version } = setup(() => current);
  await screen.findByText(/old/);
  const box = screen.getByTestId("viewer-scroll");
  box.scrollTop = 120;
  current = file("new\n".repeat(50), "2");
  await act(async () => {
    await vi.advanceTimersByTimeAsync(1100);
  });
  await screen.findByText(/new/);
  expect(version).toHaveBeenCalled();
  expect(box.scrollTop).toBe(120);
  // Дальше версия та же — файл не перечитывается.
  const reads = version.mock.calls.length;
  await act(async () => {
    await vi.advanceTimersByTimeAsync(2100);
  });
  expect(version.mock.calls.length).toBeGreaterThan(reads);
  expect(screen.getByText(/new/)).toBeTruthy();
});

test("a refresh does not jump back to the marked line", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  let current = file("x\n".repeat(80), "1");
  const { backend } = setup(() => current, { path: "a.txt", line: 40, nonce: 1 });
  await waitFor(() => expect(band()).toBe("40"));
  const box = screen.getByTestId("viewer-scroll");
  box.scrollTop = 7;
  current = file("y\n".repeat(80), "2");
  await act(async () => {
    await vi.advanceTimersByTimeAsync(1100);
  });
  await screen.findByText(/y y/);
  expect(box.scrollTop).toBe(7);
  await act(async () => {
    await vi.advanceTimersByTimeAsync(2100);
  });
  expect(backend.files.Read).toHaveBeenCalledTimes(2);
});

test("a hidden window does not poll", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  const { version } = setup(() => file("z\n"));
  await screen.findByText(/z/);
  Object.defineProperty(document, "visibilityState", { value: "hidden", configurable: true });
  try {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(3100);
    });
    expect(version).not.toHaveBeenCalled();
  } finally {
    Object.defineProperty(document, "visibilityState", { value: "visible", configurable: true });
  }
});

test("the file is not read again while its version is the same", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  const { backend } = setup(() => file("same\n"));
  await screen.findByText(/same/);
  await act(async () => {
    await vi.advanceTimersByTimeAsync(3100);
  });
  expect(backend.files.Read).toHaveBeenCalledTimes(1);
});

test("a deleted file says so and keeps the last text", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  let current: Content | Error = file("kept\n");
  setup(() => current);
  await screen.findByText(/kept/);
  current = new Error("stat a.txt: no such file or directory");
  await act(async () => {
    await vi.advanceTimersByTimeAsync(1100);
  });
  expect((await screen.findByRole("alert")).textContent).toContain("no such file");
  expect(screen.getByText(/kept/)).toBeTruthy();
  // Файл вернулся — сообщение уходит.
  current = file("back\n", "3");
  await act(async () => {
    await vi.advanceTimersByTimeAsync(1100);
  });
  await screen.findByText(/back/);
  expect(screen.queryByRole("alert")).toBeNull();
});

// Сценарий «Большой и двоичный файл».
test("a binary file is named binary with its size", async () => {
  setup(() => file("", "1", { Binary: true, Size: 2048 }));
  expect(await screen.findByText("Binary file, 2.0 KiB")).toBeTruthy();
  expect(screen.queryByLabelText("Line numbers")).toBeNull();
});

test("a large file shows that it is cut", async () => {
  setup(() => file("head\n", "1", { Truncated: true, Size: 12 * 1024 * 1024 }));
  expect(await screen.findByText("Showing the first 5.0 MiB of 12.0 MiB")).toBeTruthy();
  expect(screen.getByText(/head/)).toBeTruthy();
});

test("go to line moves the marker and keeps it inside the file", async () => {
  const { view, backend } = setup(() => file("a\nb\nc\nd\n"), { path: "a.txt", line: 3, nonce: 1 });
  await screen.findByText(/a b c/);
  await waitFor(() => expect(band()).toBe("3"));
  const go = screen.getByLabelText("Go to line");
  fireEvent.change(go, { target: { value: "2" } });
  fireEvent.keyDown(go, { key: "Enter" });
  expect(band()).toBe("2");
  fireEvent.change(go, { target: { value: "99" } });
  fireEvent.keyDown(go, { key: "Enter" });
  expect(band()).toBe("4");
  // Ссылка на ту же строку ещё раз — снова к ней.
  view.rerender(
    <BackendContext.Provider value={backend}>
      <Viewer repo="/p" at={{ path: "a.txt", line: 3, nonce: 2 }} onClose={() => {}} />
    </BackendContext.Provider>,
  );
  await waitFor(() => expect(band()).toBe("3"));
  const box = screen.getByTestId("viewer-scroll");
  box.scrollTop = 999;
  view.rerender(
    <BackendContext.Provider value={backend}>
      <Viewer repo="/p" at={{ path: "a.txt", line: 3, nonce: 3 }} onClose={() => {}} />
    </BackendContext.Provider>,
  );
  await waitFor(() => expect(box.scrollTop).toBe(2 * 18));
});

test("find in the file steps through matches", async () => {
  setup(() => file("foo\nbar\nFoo bar\nbaz\nfoo\n"));
  await screen.findByText(/bar/);
  const find = screen.getByLabelText("Find in file");
  fireEvent.change(find, { target: { value: "foo" } });
  expect(screen.getByText("1 of 3")).toBeTruthy();
  expect(band()).toBe("1");
  fireEvent.keyDown(find, { key: "Enter" });
  expect(screen.getByText("2 of 3")).toBeTruthy();
  expect(band()).toBe("3");
  fireEvent.keyDown(find, { key: "Enter" });
  fireEvent.keyDown(find, { key: "Enter" });
  expect(screen.getByText("1 of 3")).toBeTruthy();
  fireEvent.keyDown(find, { key: "Enter", shiftKey: true });
  expect(screen.getByText("3 of 3")).toBeTruthy();
  expect(band()).toBe("5");
  fireEvent.change(find, { target: { value: "ba" } });
  expect(screen.getByText("1 of 3")).toBeTruthy();
  fireEvent.change(find, { target: { value: "nothing" } });
  expect(screen.getByText("No results")).toBeTruthy();
});

test("the find and go-to-line keys focus their fields", async () => {
  setup(() => file("x\n"));
  await screen.findByText(/x/);
  const root = screen.getByTestId("viewer-scroll");
  const mac = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);
  const mod = mac ? { metaKey: true } : { ctrlKey: true };
  fireEvent.keyDown(root, { key: "f", metaKey: true, ctrlKey: true });
  expect(document.activeElement).not.toBe(screen.getByLabelText("Find in file"));
  fireEvent.keyDown(root, { key: "f", ...mod });
  expect(document.activeElement).toBe(screen.getByLabelText("Find in file"));
  fireEvent.keyDown(root, { key: "l", ...mod });
  expect(document.activeElement).toBe(screen.getByLabelText("Go to line"));
});

test("the file opens in the external editor", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  const { backend } = setup(() => file("x\n"));
  await screen.findByText(/x/);
  fireEvent.click(screen.getByRole("button", { name: "Open in editor" }));
  expect(backend.files.OpenInEditor).toHaveBeenCalledWith("/p", "a.txt");
  (backend.files.OpenInEditor as ReturnType<typeof vi.fn>).mockRejectedValueOnce(new Error('open in editor: editor "nosuch" not found'));
  fireEvent.click(screen.getByRole("button", { name: "Open in editor" }));
  expect((await screen.findByRole("alert")).textContent).toContain('editor "nosuch" not found');
  // Опрос файла ошибку редактора не стирает.
  await act(async () => {
    await vi.advanceTimersByTimeAsync(2100);
  });
  expect(screen.getByRole("alert").textContent).toContain("nosuch");
  fireEvent.click(screen.getByRole("button", { name: "Open in editor" }));
  await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
});

test("a path outside the project is not shown", async () => {
  setup(() => new Error("read out: path is outside the project"), { path: "out", nonce: 1 });
  expect((await screen.findByRole("alert")).textContent).toContain("outside the project");
  expect(screen.queryByLabelText("Line numbers")).toBeNull();
});

test("paths and sizes are shown the short way", () => {
  expect(toRel("/p", "/p/a/b.go")).toBe("a/b.go");
  expect(toRel("/p", "./a.go")).toBe("a.go");
  expect(toRel("/p", "a.go")).toBe("a.go");
  expect(toRel("/p", "/other/a.go")).toBe("/other/a.go");
  expect(formatSize(16)).toBe("16 B");
  expect(formatSize(1536)).toBe("1.5 KiB");
  expect(formatSize(5 * 1024 * 1024)).toBe("5.0 MiB");
});

// Markdown показывается отрисованным, с переключателем на исходный текст.
test("markdown is rendered with a switch to its source", async () => {
  const onOpenFile = vi.fn();
  const backend = fakeBackend();
  Object.assign(backend.files, {
    Read: vi.fn(async () => file("# Title\n\n[next](next.md)\n", "1", { Path: "docs/a.md" })),
    Version: vi.fn(async () => "1"),
  });
  render(
    <BackendContext.Provider value={backend}>
      <Viewer repo="/p" at={{ path: "docs/a.md", nonce: 1 }} onClose={() => {}} onOpenFile={onOpenFile} />
    </BackendContext.Provider>,
  );
  expect(await screen.findByRole("heading", { name: "Title" })).toBeTruthy();
  expect(screen.queryByLabelText("Line numbers")).toBeNull();
  fireEvent.click(screen.getByText("next"));
  expect(onOpenFile).toHaveBeenCalledWith("docs/next.md", undefined);
  fireEvent.click(screen.getByRole("button", { name: "Source" }));
  expect(screen.getByLabelText("Line numbers").textContent).toBe("1\n2\n3");
  expect(screen.queryByRole("heading", { name: "Title" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Rendered" }));
  expect(screen.getByRole("heading", { name: "Title" })).toBeTruthy();
});

test("a link to a line of a document opens its source at that line", async () => {
  const backend = fakeBackend();
  Object.assign(backend.files, {
    Read: vi.fn(async () => file("# T\n\nx\n", "1", { Path: "a.md" })),
    Version: vi.fn(async () => "1"),
  });
  render(
    <BackendContext.Provider value={backend}>
      <Viewer repo="/p" at={{ path: "a.md", line: 3, nonce: 1 }} onClose={() => {}} />
    </BackendContext.Provider>,
  );
  await waitFor(() => expect(band()).toBe("3"));
  expect(screen.getByRole("button", { name: "Source" }).getAttribute("aria-pressed")).toBe("true");
});
