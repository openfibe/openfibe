import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { BackendContext } from "../api/backend";
import { fakeBackend } from "../test/fakeBackend";
import { QuickOpen, SearchPanel } from "./Search";

function withBackend(backend: ReturnType<typeof fakeBackend>, ui: React.ReactNode) {
  return render(<BackendContext.Provider value={backend}>{ui}</BackendContext.Provider>);
}

test("content search lists matches by file and opens one at its line", async () => {
  const grep = vi.fn(async () => ({
    Matches: [
      { Path: "a.go", Line: 2, Text: "// Limiter here" },
      { Path: "a.go", Line: 9, Text: "limiter()" },
      { Path: "b.go", Line: 1, Text: "limiter" },
    ],
    Truncated: true,
  }));
  const backend = fakeBackend({ files: { Grep: grep } });
  const onOpen = vi.fn();
  withBackend(backend, <SearchPanel repo="/p" onOpen={onOpen} />);
  const input = screen.getByLabelText("Search in files");
  fireEvent.change(input, { target: { value: "limiter" } });
  fireEvent.keyDown(input, { key: "Enter" });
  fireEvent.click(await screen.findByRole("button", { name: /9 limiter\(\)/ }));
  expect(onOpen).toHaveBeenCalledWith("a.go", 9);
  expect(grep).toHaveBeenCalledWith("/p", "limiter", false);
  expect(screen.getAllByRole("heading", { level: 3 }).map((h) => h.textContent)).toEqual(["a.go", "b.go"]);
  expect(screen.getByText("Showing the first 3 matches")).toBeTruthy();

  fireEvent.click(screen.getByRole("checkbox", { name: "Match case" }));
  fireEvent.keyDown(input, { key: "Enter" });
  expect(grep).toHaveBeenLastCalledWith("/p", "limiter", true);
});

test("content search says when nothing is found or the search fails", async () => {
  const grep = vi.fn(async () => ({ Matches: null, Truncated: false }));
  const backend = fakeBackend({ files: { Grep: grep } });
  withBackend(backend, <SearchPanel repo="/p" onOpen={() => {}} />);
  const input = screen.getByLabelText("Search in files");
  fireEvent.change(input, { target: { value: "zzz" } });
  fireEvent.keyDown(input, { key: "Enter" });
  expect(await screen.findByText("No matches")).toBeTruthy();
  grep.mockRejectedValueOnce(new Error("search: fatal"));
  fireEvent.keyDown(input, { key: "Enter" });
  expect((await screen.findByRole("alert")).textContent).toContain("search: fatal");
  fireEvent.keyDown(input, { key: "Enter" });
  await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
  // Пустой запрос не ищется.
  grep.mockClear();
  fireEvent.change(input, { target: { value: "   " } });
  fireEvent.keyDown(input, { key: "Enter" });
  expect(grep).not.toHaveBeenCalled();
});

test("quick open finds a file by name with the keyboard", async () => {
  const backend = fakeBackend({ chat: { Files: vi.fn(async () => ["cmd/main.go", "internal/limiter.go", "limits.md", "README.md"]) } });
  const onOpen = vi.fn();
  const onClose = vi.fn();
  withBackend(backend, <QuickOpen repo="/p" onOpen={onOpen} onClose={onClose} />);
  const input = screen.getByLabelText("Open file by name");
  expect(document.activeElement).toBe(input);
  fireEvent.change(input, { target: { value: "lim" } });
  const options = await screen.findAllByRole("option");
  expect(options.map((o) => o.textContent)).toEqual(["limits.md", "internal/limiter.go"]);
  expect(options[0].getAttribute("aria-selected")).toBe("true");
  fireEvent.keyDown(input, { key: "ArrowDown" });
  expect(screen.getAllByRole("option")[1].getAttribute("aria-selected")).toBe("true");
  fireEvent.keyDown(input, { key: "ArrowDown" });
  expect(screen.getAllByRole("option")[1].getAttribute("aria-selected")).toBe("true");
  fireEvent.keyDown(input, { key: "ArrowUp" });
  fireEvent.keyDown(input, { key: "ArrowUp" });
  expect(screen.getAllByRole("option")[0].getAttribute("aria-selected")).toBe("true");
  fireEvent.keyDown(input, { key: "ArrowDown" });
  // Новый запрос — выбор снова с первого.
  fireEvent.change(input, { target: { value: "limi" } });
  expect(screen.getAllByRole("option")[0].getAttribute("aria-selected")).toBe("true");
  fireEvent.keyDown(input, { key: "ArrowDown" });
  fireEvent.keyDown(input, { key: "Enter" });
  expect(onOpen).toHaveBeenCalledWith("internal/limiter.go");
  expect(onClose).toHaveBeenCalled();
});

test("quick open closes on Escape and opens on click", async () => {
  const backend = fakeBackend({ chat: { Files: vi.fn(async () => ["a.go", "b.go"]) } });
  const onOpen = vi.fn();
  const onClose = vi.fn();
  withBackend(backend, <QuickOpen repo="/p" onOpen={onOpen} onClose={onClose} />);
  const input = screen.getByLabelText("Open file by name");
  fireEvent.change(input, { target: { value: "b" } });
  fireEvent.click(await screen.findByRole("option", { name: "b.go" }));
  expect(onOpen).toHaveBeenCalledWith("b.go");
  fireEvent.keyDown(input, { key: "Escape" });
  expect(onClose).toHaveBeenCalledTimes(2);
});
