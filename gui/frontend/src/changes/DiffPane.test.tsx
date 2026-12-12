import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { BackendContext } from "../api/backend";
import type { chat } from "../api/models";
import { fakeBackend } from "../test/fakeBackend";
import { DIFF_LAYOUT, DiffPane } from "./DiffPane";

const PATCH = "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1,2 +1,2 @@\n-old\n+new\n same\n";
const file = (over: Partial<chat.FileDiff> = {}): chat.FileDiff => ({ Path: "a.go", Added: 1, Removed: 1, Binary: false, Large: false, Patch: PATCH, ...over });

function setup(f: chat.FileDiff, saved: unknown = null) {
  const backend = fakeBackend({ app: { UIState: vi.fn(async () => saved), SetUIState: vi.fn(async () => {}) } });
  const onOpenFile = vi.fn();
  const onClose = vi.fn();
  render(
    <BackendContext.Provider value={backend}>
      <DiffPane file={f} onOpenFile={onOpenFile} onClose={onClose} />
    </BackendContext.Provider>,
  );
  return { backend, onOpenFile, onClose };
}

const cells = (side: "left" | "right") => [...document.querySelectorAll(`.split .${side} .text`)].map((e) => e.textContent);

test("both views show the same diff and the choice is remembered", async () => {
  const { backend } = setup(file());
  expect(backend.app.UIState).toHaveBeenCalledWith(DIFF_LAYOUT);
  // По умолчанию — в одну колонку.
  expect(screen.getByText("-old")).toBeTruthy();
  expect(document.querySelector(".split")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Side by side" }));
  expect(cells("left")).toEqual(["old", "same"]);
  expect(cells("right")).toEqual(["new", "same"]);
  expect(backend.app.SetUIState).toHaveBeenCalledWith(DIFF_LAYOUT, "split");
  fireEvent.click(screen.getByRole("button", { name: "Unified" }));
  expect(document.querySelector(".split")).toBeNull();
  expect(backend.app.SetUIState).toHaveBeenLastCalledWith(DIFF_LAYOUT, "unified");
});

test("the saved view is used", async () => {
  setup(file(), "split");
  await waitFor(() => expect(cells("right")).toEqual(["new", "same"]));
  expect(screen.getByRole("button", { name: "Side by side" }).getAttribute("aria-pressed")).toBe("true");
});

test("the file opens in the viewer unless it was deleted", () => {
  const { onOpenFile, onClose } = setup(file());
  fireEvent.click(screen.getByRole("button", { name: "Open file" }));
  expect(onOpenFile).toHaveBeenCalledWith("a.go");
  fireEvent.click(screen.getByRole("button", { name: "Close diff" }));
  expect(onClose).toHaveBeenCalled();
});

test("a deleted file cannot be opened", () => {
  setup(file({ Patch: "diff --git a/a.go b/a.go\ndeleted file mode 100644\n--- a/a.go\n+++ /dev/null\n@@ -1 +0,0 @@\n-x\n" }));
  expect(screen.queryByRole("button", { name: "Open file" })).toBeNull();
});

test("a large or binary diff is named, not drawn", () => {
  setup(file({ Large: true, Added: 20000, Removed: 3, Patch: "diff --git a/a.go b/a.go\n" }));
  expect(screen.getByText("This diff is too large to show")).toBeTruthy();
  expect(screen.getByLabelText("20000 added, 3 removed")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Side by side" }));
  expect(screen.getByText("This diff is too large to show")).toBeTruthy();
});
