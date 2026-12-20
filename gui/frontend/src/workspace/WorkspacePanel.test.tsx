import { describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { BackendContext } from "../api/backend";
import { fakeBackend } from "../test/fakeBackend";
import { ProjectActionsContext, type ProjectActions } from "./context";
import { WorkspacePanel } from "./WorkspacePanel";
import { BranchLabel } from "./BranchLabel";
import { ProjectCaption } from "./ProjectCaption";
import { br, overview, result, wt } from "./fixtures";
import type { OverviewLike } from "./types";

function actions(): ProjectActions {
  return { openProject: vi.fn(async () => undefined), newSession: vi.fn(async () => undefined), openSession: vi.fn(), changed: vi.fn() };
}

function panel(ov: OverviewLike, workspace: Record<string, unknown> = {}, acts = actions()) {
  const backend = fakeBackend({ workspace });
  const onChanged = vi.fn();
  render(
    <BackendContext.Provider value={backend}>
      <ProjectActionsContext.Provider value={acts}>
        <WorkspacePanel dir="/dev/app" overview={ov} onChanged={onChanged} />
      </ProjectActionsContext.Provider>
    </BackendContext.Provider>,
  );
  return { backend, onChanged, acts };
}

const ok = { Refusal: null, Path: "", Warnings: null };

describe("Branches tab", () => {
  it("lists branches, marks the current one and filters by search", () => {
    panel(overview({ Branches: [br("main", { Current: true }), br("dev"), br("feature/pay")] }));
    const list = screen.getByRole("list", { name: "Local branches" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(3);
    expect((within(list).getByRole("button", { name: "main" }) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.change(screen.getByRole("searchbox", { name: "Search branches" }), { target: { value: "pay" } });
    expect(within(list).getAllByRole("listitem")).toHaveLength(1);
  });

  it("switches to a free branch and reports the change", async () => {
    const Switch = vi.fn(async () => ok);
    const { onChanged } = panel(overview(), { Switch });
    fireEvent.click(screen.getByRole("button", { name: "dev" }));
    await waitFor(() => expect(onChanged).toHaveBeenCalled());
    expect(Switch).toHaveBeenCalledWith("/dev/app", "dev");
  });

  it("shows the refusal reason", async () => {
    const Switch = vi.fn(async () => ({ ...ok, Refusal: { Kind: "tracked_changes", Count: 2 } }));
    const { onChanged } = panel(overview(), { Switch });
    fireEvent.click(screen.getByRole("button", { name: "dev" }));
    expect((await screen.findByRole("alert")).textContent).toMatch("2 tracked files changed");
    expect(onChanged).not.toHaveBeenCalled();
  });

  it("offers to open the other worktree only when its directory exists", async () => {
    const Switch = vi.fn(async () => ({ ...ok, Refusal: { Kind: "branch_in_other_worktree", Path: "/dev/wt", Missing: false } }));
    const { acts } = panel(overview({
      Branches: [br("main", { Current: true }), br("w", { WorktreePath: "/dev/wt" })],
      Worktrees: [wt({ Path: "/dev/app", Main: true, Current: true }), wt({ Path: "/dev/wt", Branch: "w", Sessions: ["x"] })],
    }), { Switch });
    expect(screen.getByText("in another worktree · 1 session")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "w" }));
    fireEvent.click(await screen.findByRole("button", { name: "Open worktree /dev/wt" }));
    expect(acts.openProject).toHaveBeenCalledWith("/dev/wt");
  });

  it("opens the worktree of a busy branch straight from the list", () => {
    const acts = actions();
    panel(overview({ Branches: [br("main", { Current: true }), br("w", { WorktreePath: "/dev/wt" }), br("g", { WorktreePath: "/dev/g", WorktreeMissing: true })] }), {}, acts);
    fireEvent.click(screen.getByRole("button", { name: "Open worktree of w" }));
    expect(acts.openProject).toHaveBeenCalledWith("/dev/wt");
    expect(screen.queryByRole("button", { name: "Open worktree of g" })).toBeNull();
  });

  it("shows a missing worktree without the open action", async () => {
    const Switch = vi.fn(async () => ({ ...ok, Refusal: { Kind: "branch_in_other_worktree", Path: "/dev/wt", Missing: true } }));
    panel(overview({ Branches: [br("main", { Current: true }), br("w", { WorktreePath: "/dev/wt", WorktreeMissing: true })] }), { Switch });
    expect(screen.getByText("in a missing worktree")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "w" }));
    expect((await screen.findByRole("alert")).textContent).toMatch(/missing/);
    expect(screen.queryByRole("button", { name: /Open worktree/ })).toBeNull();
  });

  it("creates a branch or shows why not", async () => {
    const CreateBranch = vi.fn(async () => ({ ...ok, Refusal: { Kind: "invalid_branch_name" } }));
    panel(overview(), { CreateBranch });
    fireEvent.change(screen.getByRole("textbox", { name: "New branch name" }), { target: { value: "a..b" } });
    fireEvent.click(screen.getByRole("button", { name: "Create branch" }));
    expect((await screen.findByRole("alert")).textContent).toMatch("invalid branch name");
    expect(CreateBranch).toHaveBeenCalledWith("/dev/app", "a..b");
  });
});

describe("Worktrees tab", () => {
  const ov = overview({
    Worktrees: [
      wt({ Path: "/dev/app-wt", Current: true, Branch: "fix", Sessions: ["a", "b"], Busy: { Kind: "open" } }),
      wt({ Path: "/dev/app", Main: true }),
      wt({ Path: "/dev/old", Branch: "old", Stale: { Kind: "merged", Base: "main" } }),
      wt({ Path: "/dev/gone", Missing: true, Stale: { Kind: "missing" } }),
    ],
    Swarm: [wt({ Path: "/dev/app/.fibe/wt/t-1-c1", Detached: true, Branch: "", Swarm: { Linked: true, RunID: 7, State: "failed" }, Stale: { Kind: "swarm_run_not_active", RunID: 7 } })],
  });

  function openTab(workspace: Record<string, unknown> = {}, acts = actions()) {
    const r = panel(ov, workspace, acts);
    fireEvent.click(screen.getByRole("tab", { name: "Worktrees" }));
    return r;
  }

  it("shows the current worktree first with sessions, busy state and stale reasons", () => {
    openTab();
    const items = within(screen.getByRole("list", { name: "Worktrees" })).getAllByRole("listitem");
    expect((items[0]).getAttribute("aria-label")).toBe("/dev/app-wt");
    expect((items[0]).textContent).toMatch("2 sessions");
    expect((items[0]).textContent).toMatch("open");
    expect((items[2]).textContent).toMatch("stale: merged into main");
    expect((items[3]).textContent).toMatch("stale: missing");
    // Текущий и основной не удаляются, отсутствующий — только очисткой.
    expect(within(items[0]).queryByRole("button", { name: "Remove" })).toBeNull();
    expect(within(items[1]).queryByRole("button", { name: "Remove" })).toBeNull();
    expect(within(items[3]).queryByRole("button", { name: "Remove" })).toBeNull();
    expect(within(items[3]).queryByRole("button", { name: "Open" })).toBeNull();
  });

  it("links the sessions of a worktree", () => {
    const acts = actions();
    openTab({}, acts);
    fireEvent.click(screen.getByRole("button", { name: "Open session 2 of /dev/app-wt" }));
    expect(acts.openSession).toHaveBeenCalledWith("b");
  });

  it("keeps swarm worktrees in a collapsed group", () => {
    openTab();
    const group = screen.getByText("Swarm worktrees (1)").closest("details")!;
    expect((group).hasAttribute("open")).toBe(false);
    expect((group).textContent).toMatch("run #7: failed");
    expect((group).textContent).toMatch("swarm run not active");
  });

  it("opens, starts a session and reveals in Finder", async () => {
    const Reveal = vi.fn(async () => undefined);
    const acts = actions();
    openTab({ Reveal }, acts);
    const row = screen.getByRole("listitem", { name: "/dev/old" });
    fireEvent.click(within(row).getByRole("button", { name: "Open" }));
    fireEvent.click(within(row).getByRole("button", { name: "Start session" }));
    fireEvent.click(within(row).getByRole("button", { name: "Show in Finder" }));
    expect(acts.openProject).toHaveBeenCalledWith("/dev/old");
    expect(acts.newSession).toHaveBeenCalledWith("/dev/old");
    await waitFor(() => expect(Reveal).toHaveBeenCalledWith("/dev/old"));
  });

  it("removes after a confirmation listing the warnings", async () => {
    const plan = { Path: "/dev/old", Force: false, HEAD: "h", Branch: "old", Warnings: [{ Kind: "loses_ignored" }, { Kind: "unmerged_commits", Count: 2, Base: "main" }] };
    const PlanRemove = vi.fn(async () => ({ Plan: plan, Refusal: null }));
    const Remove = vi.fn(async () => ok);
    const { onChanged } = openTab({ PlanRemove, Remove });
    const row = screen.getByRole("listitem", { name: "/dev/old" });
    fireEvent.click(within(row).getByRole("button", { name: "Remove" }));
    const dlg = await screen.findByRole("alertdialog", { name: "Confirm" });
    expect((dlg).textContent).toMatch("including ignored files");
    expect((dlg).textContent).toMatch("2 unmerged commits, the branch will be kept");
    expect(Remove).not.toHaveBeenCalled();
    fireEvent.click(within(dlg).getByRole("button", { name: "Remove" }));
    await waitFor(() => expect(onChanged).toHaveBeenCalled());
    expect(Remove).toHaveBeenCalledWith("/dev/app", plan);
  });

  it("shows a refusal of the plan without confirmation", async () => {
    const PlanRemove = vi.fn(async () => ({ Plan: null, Refusal: { Kind: "uncommitted_changes", Count: 2 } }));
    openTab({ PlanRemove });
    fireEvent.click(within(screen.getByRole("listitem", { name: "/dev/old" })).getByRole("button", { name: "Remove" }));
    expect((await screen.findByRole("alert")).textContent).toMatch("2 uncommitted changes");
    expect(screen.queryByRole("alertdialog")).toBeNull();
  });

  it("cleans up missing worktrees after listing their paths", async () => {
    const plan = { Paths: ["/dev/gone"], Warnings: null };
    const PlanPrune = vi.fn(async () => ({ Plan: plan, Refusal: null }));
    const Prune = vi.fn(async () => ok);
    openTab({ PlanPrune, Prune });
    fireEvent.click(screen.getByRole("button", { name: "Clean up missing" }));
    const dlg = await screen.findByRole("alertdialog", { name: "Confirm" });
    expect((within(dlg).getByRole("list", { name: "Paths to clean up" })).textContent).toMatch("/dev/gone");
    fireEvent.click(within(dlg).getByRole("button", { name: "Clean up" }));
    await waitFor(() => expect(Prune).toHaveBeenCalledWith("/dev/app", plan));
  });

  it("explains a blocked cleanup", async () => {
    const PlanPrune = vi.fn(async () => ({ Plan: null, Refusal: { Kind: "prune_blocked", Path: "/dev/x", Reason: "unknown_link" } }));
    openTab({ PlanPrune });
    fireEvent.click(screen.getByRole("button", { name: "Clean up missing" }));
    expect((await screen.findByRole("alert")).textContent).toMatch(/\/dev\/x.*outside the panel/);
  });

  it("creates a worktree from a chosen branch and opens it", async () => {
    const CreateWorktree = vi.fn(async () => ({ Refusal: null, Path: "/dev/app.worktrees/pay", Warnings: [{ Kind: "config_copy_skipped", Path: "/p", Reason: "unsafe_path" }] }));
    const acts = actions();
    openTab({ CreateWorktree }, acts);
    fireEvent.change(screen.getByRole("textbox", { name: "New worktree branch" }), { target: { value: "pay" } });
    fireEvent.change(screen.getByRole("combobox", { name: "Base branch" }), { target: { value: "dev" } });
    fireEvent.click(screen.getByRole("button", { name: "Create worktree" }));
    await waitFor(() => expect(acts.openProject).toHaveBeenCalledWith("/dev/app.worktrees/pay"));
    expect(CreateWorktree).toHaveBeenCalledWith("/dev/app", "pay", "dev");
    expect((screen.getByRole("list", { name: "Warnings" })).textContent).toMatch("was not copied");
  });
});

describe("BranchLabel", () => {
  function label(over: Record<string, unknown>, running = false) {
    const backend = fakeBackend({ workspace: over });
    const utils = render(
      <BackendContext.Provider value={backend}>
        <BranchLabel repo="/dev/app" sessionId="s" running={running} />
      </BackendContext.Provider>,
    );
    return { backend, ...utils };
  }

  it("shows the branch and changes and opens the panel", async () => {
    const Overview = vi.fn(async () => result(overview({ Head: { Unborn: false, Branch: "dev", Detached: false, ShortSHA: "a", Changes: 2, Tracked: 1 } })));
    label({ Overview });
    const btn = await screen.findByRole("button", { name: "Branch dev" });
    expect((btn).textContent).toMatch("2 changes");
    fireEvent.click(btn);
    expect(await screen.findByRole("dialog", { name: "Branches and worktrees" })).toBeTruthy();
  });

  it("is hidden outside a repository and without commits", async () => {
    const Overview = vi.fn(async () => result(overview({ Availability: "unborn" })));
    label({ Overview });
    await waitFor(() => expect(Overview).toHaveBeenCalled());
    expect(screen.queryByRole("button", { name: /^Branch/ })).toBeNull();
  });

  it("refreshes after the turn ends and after a swarm run event", async () => {
    const Overview = vi.fn(async () => result());
    const { rerender, backend } = label({ Overview }, true);
    await waitFor(() => expect(Overview).toHaveBeenCalledTimes(1));
    rerender(
      <BackendContext.Provider value={backend}>
        <BranchLabel repo="/dev/app" sessionId="s" running={false} />
      </BackendContext.Provider>,
    );
    await waitFor(() => expect(Overview).toHaveBeenCalledTimes(2));
    act(() => backend.emit({ Kind: "run", SessionID: "s", Seq: 1 } as never));
    await waitFor(() => expect(Overview).toHaveBeenCalledTimes(3));
    act(() => backend.emit({ Kind: "run", SessionID: "other", Seq: 2 } as never));
    expect(Overview).toHaveBeenCalledTimes(3);
  });
});

describe("ProjectCaption", () => {
  it("names repository and branch for a linked worktree and refreshes with version", async () => {
    const linked = overview({
      Root: "/dev/OpenFibe.worktrees/fix",
      Head: { Unborn: false, Branch: "fix/sidebar", Detached: false, ShortSHA: "a", Changes: 0, Tracked: 0 },
      Worktrees: [wt({ Path: "/dev/OpenFibe.worktrees/fix", Current: true }), wt({ Path: "/dev/OpenFibe", Main: true })],
    });
    const Overview = vi.fn(async () => result(linked));
    const backend = fakeBackend({ workspace: { Overview } });
    const { rerender } = render(
      <BackendContext.Provider value={backend}><ProjectCaption root="/dev/OpenFibe.worktrees/fix" version={0} /></BackendContext.Provider>,
    );
    expect(await screen.findByText("OpenFibe · fix/sidebar")).toBeTruthy();
    rerender(<BackendContext.Provider value={backend}><ProjectCaption root="/dev/OpenFibe.worktrees/fix" version={1} /></BackendContext.Provider>);
    await waitFor(() => expect(Overview).toHaveBeenCalledTimes(2));
  });

  it("has no caption for the main worktree", async () => {
    const Overview = vi.fn(async () => result());
    const backend = fakeBackend({ workspace: { Overview } });
    const { container } = render(
      <BackendContext.Provider value={backend}><ProjectCaption root="/dev/app" /></BackendContext.Provider>,
    );
    await waitFor(() => expect(Overview).toHaveBeenCalled());
    expect(container.querySelector(".project-caption")).toBeNull();
  });
});
