import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import type { chat, history } from "../api/models";
import { fromState } from "../chat/session";
import { fakeBackend } from "../test/fakeBackend";
import { tstState } from "../test/state";
import { Carry } from "./Carry";
import { TreeContext } from "./Worktree";
import { AgentsPanel } from "./AgentsPanel";
import { SwarmCard } from "../swarm/SwarmCard";

function setup(f: Partial<history.Follow>, chat: Record<string, unknown>, cleanup?: history.Cleanup) {
  const b = fakeBackend({ chat });
  const view = fromState(tstState("s", { Follow: f as history.Follow, Cleanup: cleanup }));
  render(<BackendContext.Provider value={b}>
    <TreeContext.Provider value={{ tree: { State: "ready" } as chat.TreeView, root: "/copy", error: "" }}>
      <Carry view={view} />
    </TreeContext.Provider>
  </BackendContext.Provider>);
  return userEvent.setup();
}

test("requires a paid profile, lists existing winners and shows dirty paths", async () => {
  const enable = vi.fn().mockRejectedValue(new Error("commit uncommitted files: a.go"));
  const u = setup({}, { EnableFollow: enable, FollowOptions: async () => ({
    Changes: ["demo"], Profiles: ["opus"], Default: "", Minimum: 6, Ready: [31],
  }) });
  await u.click(screen.getByText("Carry to end"));
  expect((await screen.findByText("Start")).hasAttribute("disabled")).toBe(true);
  await u.selectOptions(screen.getByLabelText("Paid recovery profile"), "opus");
  await u.selectOptions(screen.getByLabelText("Use an existing winner"), "31");
  await u.click(screen.getByText("Start"));
  expect(enable).toHaveBeenCalledWith("s", "demo", 40, "opus", 31);
  expect((await screen.findByRole("alert")).textContent).toContain("a.go");
});

test("shows pause, progress and limit", async () => {
  const control = vi.fn();
  const u = setup({ State: "paused", Code: "budget", Change: "demo", Closed: 3, Total: 13, Spent: 12, Limit: 40 }, { ControlFollow: control });
  expect(screen.getByLabelText("Carry to end").textContent).toContain("3/13 · 12 of 40 paid");
  await u.click(screen.getByText("Resume"));
  expect(control).toHaveBeenCalledWith("s", "resume", 40);
});

test.each(["merge", "patch"])("cleanup needs a fresh confirmation for %s", async (method) => {
  const api = vi.fn().mockResolvedValue({ ID: "s", Token: "preview", Target: "main", Method: method,
    Delete: method === "merge" ? [{ Name: "fibe/session", SHA: "abc" }] : [], Keep: [{ Name: "fibe/r1", Reason: "patch only" }] });
  const u = setup({ State: "done" }, { CleanupCopy: api });
  await u.click(screen.getByText("Finish and clean up"));
  expect(await screen.findByText(/patch only/)).toBeTruthy();
  expect(screen.getByText(method === "merge" ? /fibe\/session/ : /all branches will be kept/)).toBeTruthy();
  await u.click(screen.getByText("Cancel"));
  expect(api).toHaveBeenCalledTimes(1);
  await u.click(screen.getByText("Finish and clean up"));
  await u.click(await screen.findByText("Confirm cleanup"));
  expect(api).toHaveBeenLastCalledWith("s", "preview");
});

test("interrupted cleanup offers a review", () => {
  setup({ State: "done" }, {}, { ID: "s", Removed: true, Error: "branch busy", Delete: [{ Name: "fibe/session", SHA: "abc", Reason: "" }] } as history.Cleanup);
  expect(screen.getByText("Review cleanup again")).toBeTruthy();
  expect(screen.getByText(/fibe\/session/)).toBeTruthy();
});

test("shows active recovery separately and opens archived run without Apply", async () => {
  const rec = { RunID: 31, Item: "2.1", Profile: "opus", Calls: 1, Commit: "abc", Passed: true } as history.Recovery;
  const view = fromState(tstState("s", { Follow: { Recovery: rec, Results: [rec] } as history.Follow, Cleanup: { Removed: true } as history.Cleanup }));
  const load = vi.fn().mockResolvedValue({ Candidates: [], Report: {} });
  const b = fakeBackend({ runs: { Load: load } });
  const run = { ID: 31, TaskID: "run", RunDir: "/archive/.fibe/runs/run", State: "finished", Status: "NEEDS_HUMAN" } as history.Run;
  render(<BackendContext.Provider value={b}>
    <AgentsPanel view={view} />
    <SwarmCard run={run} view={view} />
    <SwarmCard run={{ ...run, ID: 32, Status: "READY_FOR_REVIEW" }} view={view} />
  </BackendContext.Provider>);
  await userEvent.setup().click(screen.getByText("Stop recovery"));
  expect(b.chat.Stop).toHaveBeenCalledWith("s");
  expect(load).toHaveBeenCalledWith("/archive", "run");
  expect(screen.getByText("NEEDS_HUMAN")).toBeTruthy();
  expect(screen.getByText(/Direct recovery · opus/)).toBeTruthy();
  expect(screen.queryByText("Apply to working copy")).toBeNull();
});

test("archive merge requires a current preview and separate confirmation", async () => {
  const merge = vi.fn().mockResolvedValueOnce({ Branch: "dev", Current: "base", Approved: "verified-parent", Commit: "archive-child", Token: "p" })
    .mockRejectedValueOnce(new Error("archive merge preview changed"));
  const user = setup({ State: "done", Archive: { Approved: "verified-parent", Commit: "archive-child" } as history.ArchiveProof }, { MergeArchive: merge });
  expect(screen.getByText(/Reviewed verified-parent · Archive archive-child/)).toBeTruthy();
  await user.click(screen.getByText("Preview local merge"));
  expect(await screen.findByText(/Branch dev/)).toBeTruthy();
  expect(merge).toHaveBeenCalledTimes(1);
  await user.click(screen.getByText("Confirm fast-forward"));
  expect(merge).toHaveBeenCalledWith("s", "p");
  expect((await screen.findByRole("alert")).textContent).toContain("preview changed");
  expect(screen.queryByText("Confirm fast-forward")).toBeNull();
});

test("a previous completion has cleanup only", () => {
  setup({ State: "done" }, {});
  expect(screen.getByText("Finish and clean up")).toBeTruthy();
  expect(screen.queryByText("Preview local merge")).toBeNull();
});

test("archive confirmation is tied to the inspected installation", async () => {
  const cli = { Path: "/opt/openspec", Version: "2.1", Interpreter: "/opt/node", Digest: "package-hash" };
  const inspect = vi.fn().mockResolvedValueOnce(undefined).mockResolvedValue(cli);
  const user = setup({ State: "paused", Phase: "archive", Change: "demo", Reason: "installation changed" }, { ArchiveCLI: inspect });
  expect(screen.queryByText("Finish and clean up")).toBeNull();
  await user.type(screen.getByLabelText("OpenSpec executable"), cli.Path);
  await user.type(screen.getByLabelText("Node executable for npm"), cli.Interpreter);
  await user.click(screen.getByText("Inspect installation"));
  expect(await screen.findByText(/package-hash/)).toBeTruthy();
  expect(inspect).toHaveBeenCalledWith("s", cli.Path, cli.Interpreter, "");
  await user.click(screen.getByText("Trust this installation"));
  expect(inspect).toHaveBeenCalledWith("s", cli.Path, cli.Interpreter, cli.Digest);
});

test("a paused chat loads the app installation and authorizes only its shown digest", async () => {
  const control = vi.fn();
  const user = setup({ State: "paused", Phase: "archive", Change: "demo" }, {
    ArchiveCLI: async () => ({ Path: "/opt/openspec", Digest: "current" }), ControlFollow: control,
  });
  await user.click(await screen.findByText("Allow validation and archive"));
  expect(control).toHaveBeenCalledWith("s", "archive:current", 40);
});
