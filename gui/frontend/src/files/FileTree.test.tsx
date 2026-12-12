import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { BackendContext } from "../api/backend";
import { fakeBackend } from "../test/fakeBackend";
import { FileTree } from "./FileTree";

type Entry = { Name: string; Path: string; Kind: string; Ignored: boolean; Size: number; Target: string };
const e = (Path: string, Kind = "file", over: Partial<Entry> = {}): Entry => ({
  Name: Path.split("/").pop() ?? Path,
  Path,
  Kind,
  Ignored: false,
  Size: 1,
  Target: "",
  ...over,
});

function setup(dirs: Record<string, Entry[]>, ignoredDirs: Record<string, Entry[]> = {}) {
  const list = vi.fn(async (_root: string, dir: string, ignored: boolean) => ({
    Entries: [...(dirs[dir] ?? []), ...(ignored ? (ignoredDirs[dir] ?? []) : [])],
    Omitted: dir === "big" ? 12 : 0,
  }));
  const backend = fakeBackend({ files: { List: list } });
  const onOpen = vi.fn();
  render(
    <BackendContext.Provider value={backend}>
      <FileTree repo="/p" onOpen={onOpen} />
    </BackendContext.Provider>,
  );
  return { list, onOpen };
}

test("folders open on click and files open in the viewer", async () => {
  const { list, onOpen } = setup({ "": [e("cmd", "dir"), e("a.go")], cmd: [e("cmd/main.go")] });
  fireEvent.click(await screen.findByRole("button", { name: "cmd" }));
  fireEvent.click(await screen.findByRole("button", { name: "main.go" }));
  expect(onOpen).toHaveBeenCalledWith("cmd/main.go");
  expect(list).toHaveBeenCalledWith("/p", "cmd", false);
  // Повторный щелчок сворачивает.
  fireEvent.click(screen.getByRole("button", { name: "cmd" }));
  expect(screen.queryByRole("button", { name: "main.go" })).toBeNull();
});

// Сценарий «Игнорируемые файлы».
test("ignored files appear only with the switch", async () => {
  const { list } = setup({ "": [e("a.go")] }, { "": [e("build", "dir", { Ignored: true }), e("run.log", "file", { Ignored: true })] });
  await screen.findByRole("button", { name: "a.go" });
  expect(screen.queryByRole("button", { name: "run.log" })).toBeNull();
  fireEvent.click(screen.getByRole("checkbox", { name: "Show ignored" }));
  const log = await screen.findByRole("button", { name: "run.log" });
  expect(log.closest("li")?.className).toContain("ignored");
  expect(list).toHaveBeenLastCalledWith("/p", "", true);
});

// Сценарий «Ссылка за пределы проекта».
test("a link outside the project is shown but does not open", async () => {
  const { onOpen } = setup({ "": [e("secrets", "outside", { Target: "/etc" })] });
  const row = await screen.findByText("secrets");
  expect(row.closest("li")?.getAttribute("title")).toBe("Link outside the project: /etc");
  expect(screen.queryByRole("button", { name: "secrets" })).toBeNull();
  fireEvent.click(row);
  expect(onOpen).not.toHaveBeenCalled();
});

test("a huge folder says how much is not shown", async () => {
  setup({ "": [e("big", "dir")], big: [e("big/a")] });
  fireEvent.click(await screen.findByRole("button", { name: "big" }));
  expect(await screen.findByText("12 more not shown")).toBeTruthy();
});

test("refresh reads open folders again", async () => {
  const { list } = setup({ "": [e("cmd", "dir")], cmd: [] });
  fireEvent.click(await screen.findByRole("button", { name: "cmd" }));
  await waitFor(() => expect(list).toHaveBeenCalledTimes(2));
  fireEvent.click(screen.getByRole("button", { name: "Refresh files" }));
  await waitFor(() => expect(list).toHaveBeenCalledTimes(4));
});

test("an error reading a folder is shown in place", async () => {
  const backend = fakeBackend({ files: { List: vi.fn(async () => Promise.reject(new Error("list : permission denied"))) } });
  render(
    <BackendContext.Provider value={backend}>
      <FileTree repo="/p" onOpen={() => {}} />
    </BackendContext.Provider>,
  );
  expect((await screen.findByRole("alert")).textContent).toContain("permission denied");
});
