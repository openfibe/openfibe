import { act, render, renderHook, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext, useBackend } from "../api/backend";
import type { chat, history } from "../api/models";
import { fromState } from "../chat/session";
import { runRoot } from "../swarm/SwarmCard";
import { fakeBackend } from "../test/fakeBackend";
import { tstState } from "../test/state";
import { ChatView } from "./ChatView";
import { TreesPanel, togglePath, TreeContext, useActiveTree, WorktreeBar } from "./Worktree";

function tree(over: Partial<chat.TreeView> = {}): chat.TreeView {
  return {
    ID: "s",
    Source: "/src/proj",
    Root: "/data/worktrees/p/s",
    State: "ready",
    Branch: "fibe/session-s",
    SourceBranch: "main",
    Base: "0123456789abcdef",
    Reason: "",
    Token: "",
    Diff: "",
    Paths: null,
    Pairs: null,
    Skipped: null,
    ...over,
  };
}

// jsdom пока не реализует показ модального окна.
beforeAll(() => {
  HTMLDialogElement.prototype.showModal = function () { this.open = true; };
  HTMLDialogElement.prototype.close = function () { this.open = false; };
});

function ActiveChat({ full = false, id = "s" }: { full?: boolean; id?: string }) {
  const state = useActiveTree(useBackend(), id, "");
  const view = fromState(tstState(id));
  return (
    <TreeContext.Provider value={state}>
      {full ? <ChatView view={view} /> : <WorktreeBar view={view} />}
    </TreeContext.Provider>
  );
}

function bar(worktree: ReturnType<typeof vi.fn>) {
  const b = fakeBackend({ chat: { Worktree: worktree } });
  render(
    <BackendContext.Provider value={b}>
      <ActiveChat />
    </BackendContext.Provider>,
  );
  return b;
}

test("a rename is chosen together with its pair", () => {
  const pairs = { before: "after", after: "before" };
  const on = togglePath(new Set(), "after", pairs, true);
  expect([...on].sort()).toEqual(["after", "before"]);
  expect([...togglePath(on, "before", pairs, false)]).toEqual([]);
});

test("a ready chat shows its pinned local base without asking how to create it", async () => {
  const worktree = vi.fn(async () => tree({ SourceBranch: "dev" }));
  bar(worktree);
  const status = await screen.findByRole("status", { name: "Chat copy" });
  expect(status.textContent).toContain("Base dev @ 01234567");
  expect(screen.queryByRole("button", { name: /Create from HEAD|Choose local changes/ })).toBeNull();
  expect(worktree.mock.calls).toEqual([["s", "summary", "", null]]);
});

test("an old chat shows the source and creates the copy only with the chosen files", async () => {
  const worktree = vi.fn(async (_id: string, action: string, _token?: string, _paths?: string[] | null) =>
    action === "status" || action === "summary"
      ? tree({ State: "choose", Root: "", Token: "t1", Paths: ["a.go", "after", "before"], Pairs: { after: "before", before: "after" } })
      : tree(),
  );
  bar(worktree);
  // Источник и судьба местных правок видны до создания в один клик.
  const setup = await screen.findByRole("group", { name: "Chat copy" });
  expect(setup.textContent).toContain("/src/proj");
  expect(setup.textContent).toContain("Create from HEAD leaves local changes out");
  await userEvent.click(screen.getByRole("button", { name: /Choose local changes/ }));
  expect((await screen.findByRole("dialog", { name: "Chat copy" })).textContent).toContain("/src/proj");
  expect(within(screen.getByRole("dialog")).getByRole("button", { name: "Create from HEAD" })).toBeTruthy();
  await userEvent.click(screen.getByRole("checkbox", { name: /^after/ }));
  await userEvent.click(screen.getByRole("button", { name: "Create with selected files" }));
  await waitFor(() => expect(worktree).toHaveBeenCalledWith("s", "create", "t1", expect.arrayContaining(["after", "before"])));
  const paths = worktree.mock.calls.find((c) => c[1] === "create")?.[3] ?? [];
  expect(paths).not.toContain("a.go");
  expect((await screen.findByRole("status", { name: "Chat copy" })).textContent).toContain("fibe/session-s");
});

test("refresh drops a missing selection and creation changes the active root before a turn", async () => {
  let status = tree({ State: "choose", Root: "", Token: "old", Paths: ["gone"], Skipped: ["link"] });
  const worktree = vi.fn(async (_id: string, action: string) => action === "create" ? tree() : status);
  const b = bar(worktree);
  const { result } = renderHook(() => useActiveTree(b, "s", "").root);
  await userEvent.click(await screen.findByRole("button", { name: /Choose local changes/ }));
  await userEvent.click(await screen.findByRole("checkbox", { name: "gone" }));
  expect(screen.getByText(/Not copied: link/)).toBeTruthy();
  status = tree({ State: "choose", Root: "", Token: "new", Paths: ["other"] });
  await userEvent.click(screen.getByRole("button", { name: "Refresh" }));
  await userEvent.click(await within(screen.getByRole("dialog")).findByRole("button", { name: "Create from HEAD" }));
  expect(worktree).toHaveBeenCalledWith("s", "create", "new", []);
  await waitFor(() => expect(result.current).toBe(tree().Root));
});

test("removal in Copies refreshes the bar and clears the active root", async () => {
  const worktree = vi.fn(async (_id: string, action: string) => tree({ State: action === "remove" ? "removed" : "ready" }));
  const b = fakeBackend({ chat: { Worktree: worktree, Trees: vi.fn().mockResolvedValueOnce([tree()]).mockResolvedValue([]) } });
  render(
    <BackendContext.Provider value={b}>
      <ActiveChat />
      <TreesPanel repo="/src/proj" onOpen={vi.fn()} />
    </BackendContext.Provider>,
  );
  const { result } = renderHook(() => useActiveTree(b, "s", "").root);
  await waitFor(() => expect(result.current).toBe(tree().Root));
  await userEvent.click(await screen.findByRole("button", { name: "Remove" }));
  await userEvent.click(screen.getByRole("button", { name: "Remove " + tree().Root }));
  expect(await screen.findByText(/chat copy was removed/)).toBeTruthy();
  expect(result.current).toBeNull();
  expect(await screen.findByText(/No chat copies/)).toBeTruthy();
});

test("a refused or stale copy shows the reason and checks again", async () => {
  const worktree = vi
    .fn()
    .mockResolvedValueOnce(tree({ State: "unavailable", Reason: "worktree path was redirected" }))
    .mockResolvedValue(tree());
  bar(worktree);
  expect((await screen.findByRole("status", { name: "Chat copy" })).textContent).toContain("worktree path was redirected");
  await userEvent.click(screen.getByRole("button", { name: "Check again" }));
  expect((await screen.findByText(/Chat copy: \/data\/worktrees\/p\/s on fibe\/session-s/)).textContent).toBeTruthy();
});

test("a conflicting transfer cannot be applied, a clean one names its destination", async () => {
  let conflict = true;
  const worktree = vi.fn(async (_id: string, action: string) => {
    if (action === "preview")
      return tree({ Paths: ["a.go"], Diff: "+x", Token: "p1", Reason: conflict ? "source has conflicting changes, review a.go" : "" });
    return tree();
  });
  bar(worktree);
  await userEvent.click(await screen.findByText("Copy actions"));
  await userEvent.click(await screen.findByRole("button", { name: "Preview transfer" }));
  expect((await screen.findByRole("dialog", { name: "Transfer to the project" })).textContent).toContain("conflicting");
  expect(screen.queryByRole("button", { name: "Apply to /src/proj" })).toBeNull();
  conflict = false;
  await userEvent.click(screen.getByRole("button", { name: "Refresh" }));
  await userEvent.click(await screen.findByRole("button", { name: "Apply to /src/proj" }));
  await waitFor(() => expect(worktree).toHaveBeenCalledWith("s", "apply", "p1", null));
});

test("removal needs a separate confirmation with the path and keeps a refused copy", async () => {
  const worktree = vi.fn(async (_id: string, action: string) => {
    if (action === "remove") throw new Error("worktree contains unsaved files: ?? own.txt");
    return tree();
  });
  bar(worktree);
  await userEvent.click(await screen.findByText("Copy actions"));
  await userEvent.click(await screen.findByRole("button", { name: "Remove the copy" }));
  expect(worktree).not.toHaveBeenCalledWith("s", "remove", expect.anything(), null);
  expect(screen.getByRole("dialog", { name: "Remove the chat copy" }).textContent).toContain("fibe/session-s");
  await userEvent.click(screen.getByRole("button", { name: "Remove /data/worktrees/p/s" }));
  expect((await screen.findByRole("alert")).textContent).toContain("unsaved files");
  expect(worktree).toHaveBeenCalledWith("s", "remove", "/data/worktrees/p/s", null);
});

test("an interrupted transfer blocks the chat until it is checked", async () => {
  const worktree = vi
    .fn()
    .mockResolvedValueOnce(tree({ State: "interrupted", Reason: "a transfer to the project was interrupted: check it before continuing" }))
    .mockResolvedValue(tree({ Reason: "the interrupted transfer was undone: review the changes and apply them again" }));
  bar(worktree);
  await userEvent.click(await screen.findByRole("button", { name: "Check the transfer" }));
  await waitFor(() => expect(worktree).toHaveBeenCalledWith("s", "retry", "", null));
  expect(await screen.findByText(/Chat copy: /)).toBeTruthy();
  expect(screen.getByText(/the interrupted transfer was undone/)).toBeTruthy();
});

test("the copies panel lists copies of deleted chats and removes one only after confirmation", async () => {
  const trees = vi.fn().mockResolvedValue([tree({ ID: "gone", Root: "/wt/gone", Branch: "fibe/session-gone" })]);
  const worktree = vi.fn().mockRejectedValue(new Error("swarm run 3 is running: wait for it or stop it first"));
  const b = fakeBackend({ chat: { Trees: trees, Worktree: worktree } });
  const onOpen = vi.fn();
  render(
    <BackendContext.Provider value={b}>
      <TreesPanel repo="/src/proj" onOpen={onOpen} />
    </BackendContext.Provider>,
  );
  expect(await screen.findByText("/wt/gone")).toBeTruthy();
  expect(trees).toHaveBeenCalledWith("/src/proj");
  await userEvent.click(screen.getByRole("button", { name: "Remove" }));
  expect(worktree).not.toHaveBeenCalled();
  expect(screen.getByRole("dialog", { name: "Remove the chat copy" }).textContent).toContain("fibe/session-gone");
  await userEvent.click(screen.getByRole("button", { name: "Remove /wt/gone" }));
  expect((await screen.findByRole("alert")).textContent).toContain("swarm run 3 is running");
  expect(worktree).toHaveBeenCalledWith("gone", "remove", "/wt/gone", null);
  await userEvent.click(screen.getByRole("button", { name: "Open chat" }));
  expect(onOpen).toHaveBeenCalledWith("gone");
});

test("a run report is read where the run directory is", () => {
  const run = (RunDir: string) => ({ RunDir }) as history.Run;
  expect(runRoot(run("/wt/a/.fibe/runs/t-1"), "/src/proj")).toBe("/wt/a");
  expect(runRoot(run(""), "/src/proj")).toBe("/src/proj");
});

test("a late answer for the previous tab does not change the root", async () => {
  const answers: Record<string, (v: chat.TreeView) => void> = {};
  const worktree = vi.fn((id: string) => new Promise<chat.TreeView>((r) => (answers[id] = r)));
  const b = fakeBackend({ chat: { Worktree: worktree } });
  const { result, rerender } = renderHook(({ id }) => useActiveTree(b, id, "").root, { initialProps: { id: "a" } });
  rerender({ id: "b" });
  await act(async () => answers.b(tree({ ID: "b", Root: "/wt/b" })));
  await act(async () => answers.a(tree({ ID: "a", Root: "/wt/a" })));
  expect(result.current).toBe("/wt/b");
});

test("a late summary keeps the draft and loads a large list only on request", async () => {
  const paths = Array.from({ length: 2000 }, (_, i) => `dist/file-${i}.bin`);
  let resolve!: (v: chat.TreeView) => void;
  const summary = new Promise<chat.TreeView>((r) => (resolve = r));
  const worktree = vi.fn(async (_id: string, action: string) => {
    if (action === "summary") return summary;
    if (action === "status") return tree({ State: "choose", Root: "", Token: "full", Paths: paths });
    return tree();
  });
  const backend = fakeBackend({ chat: { Worktree: worktree, ActionDiffs: vi.fn().mockResolvedValue([]) } });
  render(<BackendContext.Provider value={backend}><ActiveChat full /></BackendContext.Provider>);
  const input = screen.getByRole("combobox", { name: "Message" }) as HTMLTextAreaElement;
  await userEvent.type(input, "draft");
  expect((screen.getByRole("button", { name: "Send" }) as HTMLButtonElement).disabled).toBe(true);
  await act(async () => resolve(tree({ State: "choose", Root: "", Token: "head" })));
  expect(worktree).toHaveBeenCalledTimes(1);
  expect(worktree).toHaveBeenCalledWith("s", "summary", "", null);
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.getByRole("combobox", { name: "Message" })).toBe(input);
  await userEvent.type(input, "{Enter}");
  expect(backend.chat.Send).not.toHaveBeenCalled();
  await userEvent.click(screen.getByRole("button", { name: /Choose local changes/ }));
  const dialog = within(await screen.findByRole("dialog"));
  expect(dialog.getAllByRole("checkbox").length).toBeLessThan(100);
  await userEvent.click(dialog.getByRole("button", { name: "Next" }));
  await userEvent.type(dialog.getByRole("searchbox"), "file-1999");
  await userEvent.click(dialog.getByRole("checkbox", { name: paths[1999] }));
  await userEvent.click(dialog.getByRole("button", { name: "Cancel" }));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(input.value).toBe("draft");
  expect(worktree).toHaveBeenCalledTimes(2);
  await userEvent.click(screen.getByRole("button", { name: "Create from HEAD" }));
  expect(worktree).toHaveBeenLastCalledWith("s", "create", "head", []);
  expect(input.value).toBe("draft");
  expect((screen.getByRole("button", { name: "Send" }) as HTMLButtonElement).disabled).toBe(false);
});

test("a file list requested in a previous tab cannot open over the active chat", async () => {
  let resolve!: (v: chat.TreeView) => void;
  const files = new Promise<chat.TreeView>((r) => (resolve = r));
  const worktree = vi.fn(async (id: string, action: string) => {
    if (action === "status") return files;
    return id === "s" ? tree({ State: "choose", Root: "" }) : tree({ ID: id, Root: "/wt/b", Branch: "another" });
  });
  const backend = fakeBackend({ chat: { Worktree: worktree, ActionDiffs: vi.fn().mockResolvedValue([]) } });
  const tab = (id: string) => <BackendContext.Provider value={backend}><ActiveChat full id={id} /></BackendContext.Provider>;
  const { rerender } = render(tab("s"));
  await userEvent.click(await screen.findByRole("button", { name: /Choose local changes/ }));
  rerender(tab("b"));
  await screen.findByText(/Chat copy: .*another/);
  await act(async () => resolve(tree({ State: "choose", Paths: ["old"] })));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(worktree.mock.calls).toEqual([["s", "summary", "", null], ["s", "status", "", null], ["b", "summary", "", null]]);
});
