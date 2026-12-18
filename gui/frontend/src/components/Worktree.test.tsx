import { act, render, renderHook, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import type { chat, history } from "../api/models";
import { fromState } from "../chat/session";
import { runRoot } from "../swarm/SwarmCard";
import { fakeBackend } from "../test/fakeBackend";
import { tstState } from "../test/state";
import { TreesPanel, togglePath, useTreeRoot, WorktreeBar } from "./Worktree";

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

function bar(worktree: ReturnType<typeof vi.fn>) {
  const b = fakeBackend({ chat: { Worktree: worktree } });
  render(
    <BackendContext.Provider value={b}>
      <WorktreeBar view={fromState(tstState("s"))} />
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

test("an old chat shows the source and creates the copy only with the chosen files", async () => {
  const worktree = vi.fn(async (_id: string, action: string, _token?: string, _paths?: string[] | null) =>
    action === "status"
      ? tree({ State: "choose", Root: "", Token: "t1", Paths: ["a.go", "after", "before"], Pairs: { after: "before", before: "after" } })
      : tree(),
  );
  bar(worktree);
  expect((await screen.findByRole("dialog", { name: "Chat copy" })).textContent).toContain("/src/proj");
  expect(screen.getByRole("button", { name: "Create the copy from HEAD" })).toBeTruthy();
  await userEvent.click(screen.getByRole("checkbox", { name: /^after/ }));
  await userEvent.click(screen.getByRole("button", { name: "Create the copy with the chosen changes" }));
  await waitFor(() => expect(worktree).toHaveBeenCalledWith("s", "create", "t1", expect.arrayContaining(["after", "before"])));
  const paths = worktree.mock.calls.find((c) => c[1] === "create")?.[3] ?? [];
  expect(paths).not.toContain("a.go");
  expect((await screen.findByRole("status", { name: "Chat copy" })).textContent).toContain("fibe/session-s");
});

test("refresh drops a missing selection and creation changes the active root before a turn", async () => {
  let status = tree({ State: "choose", Root: "", Token: "old", Paths: ["gone"], Skipped: ["link"] });
  const worktree = vi.fn(async (_id: string, action: string) => action === "create" ? tree() : status);
  const b = bar(worktree);
  const { result } = renderHook(() => useTreeRoot(b, "s", 0));
  await userEvent.click(await screen.findByRole("checkbox", { name: "gone" }));
  expect(screen.getByText(/Not copied: link/)).toBeTruthy();
  status = tree({ State: "choose", Root: "", Token: "new", Paths: ["other"] });
  await userEvent.click(screen.getByRole("button", { name: "Refresh" }));
  await userEvent.click(await screen.findByRole("button", { name: "Create the copy from HEAD" }));
  expect(worktree).toHaveBeenCalledWith("s", "create", "new", []);
  await waitFor(() => expect(result.current).toBe(tree().Root));
});

test("removal in Copies refreshes the bar and clears the active root", async () => {
  const worktree = vi.fn(async (_id: string, action: string) => tree({ State: action === "remove" ? "removed" : "ready" }));
  const b = fakeBackend({ chat: { Worktree: worktree, Trees: vi.fn().mockResolvedValueOnce([tree()]).mockResolvedValue([]) } });
  render(
    <BackendContext.Provider value={b}>
      <WorktreeBar view={fromState(tstState("s"))} />
      <TreesPanel repo="/src/proj" onOpen={vi.fn()} />
    </BackendContext.Provider>,
  );
  const { result } = renderHook(() => useTreeRoot(b, "s", 0));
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
  await userEvent.click(await screen.findByRole("button", { name: "Review changes for the project" }));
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
  const { result, rerender } = renderHook(({ id }) => useTreeRoot(b, id, 0), { initialProps: { id: "a" } });
  rerender({ id: "b" });
  await act(async () => answers.b(tree({ ID: "b", Root: "/wt/b" })));
  await act(async () => answers.a(tree({ ID: "a", Root: "/wt/a" })));
  expect(result.current).toBe("/wt/b");
});
