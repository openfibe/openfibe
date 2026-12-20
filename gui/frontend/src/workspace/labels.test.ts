import { describe, expect, it } from "vitest";
import { activityText, branchLabel, canRemove, changesText, filterBranches, projectCaption, worktreeHead } from "./labels";
import { br, overview, wt } from "./fixtures";

describe("branchLabel", () => {
  it("shows the branch and the number of changes", () => {
    const ov = overview({ Head: { Unborn: false, Branch: "dev", Detached: false, ShortSHA: "abc1234", Changes: 3, Tracked: 1 } });
    expect(branchLabel(ov)).toEqual({ text: "dev", changes: 3 });
    expect(changesText(3)).toBe("3 changes");
    expect(changesText(1)).toBe("1 change");
    expect(changesText(0)).toBe("");
  });
  it("shows a short SHA with a mark for a detached HEAD", () => {
    const ov = overview({ Head: { Unborn: false, Branch: "", Detached: true, ShortSHA: "abc1234", Changes: 0, Tracked: 0 } });
    expect(branchLabel(ov)?.text).toBe("abc1234 (detached)");
  });
  it.each(["outside_git", "unborn", "unsupported_bare"])("is hidden for %s", (a) => {
    expect(branchLabel(overview({ Availability: a }))).toBeNull();
  });
  it("is hidden without data", () => {
    expect(branchLabel(null)).toBeNull();
  });
});

describe("projectCaption", () => {
  it("names the repository and the branch of a linked worktree", () => {
    const ov = overview({
      Root: "/dev/OpenFibe.worktrees/fix-sidebar",
      Head: { Unborn: false, Branch: "fix/sidebar", Detached: false, ShortSHA: "abc1234", Changes: 0, Tracked: 0 },
      Worktrees: [
        wt({ Path: "/dev/OpenFibe.worktrees/fix-sidebar", Current: true, Branch: "fix/sidebar" }),
        wt({ Path: "/dev/OpenFibe", Main: true }),
      ],
    });
    expect(projectCaption(ov)).toBe("OpenFibe · fix/sidebar");
  });
  it("uses the short SHA for a detached linked worktree", () => {
    const ov = overview({
      Head: { Unborn: false, Branch: "", Detached: true, ShortSHA: "abc1234", Changes: 0, Tracked: 0 },
      Worktrees: [wt({ Path: "/dev/x-wt", Current: true }), wt({ Path: "/dev/x", Main: true })],
    });
    expect(projectCaption(ov)).toBe("x · abc1234");
  });
  it("is absent for the main worktree and outside git", () => {
    expect(projectCaption(overview())).toBeNull();
    expect(projectCaption(overview({ Availability: "outside_git" }))).toBeNull();
  });
});

describe("rows", () => {
  it("worktree head", () => {
    expect(worktreeHead(wt({ Branch: "w" }))).toBe("w");
    expect(worktreeHead(wt({ Branch: "", Detached: true, HEAD: "1234567890" }))).toBe("1234567 (detached)");
  });
  it("activity", () => {
    const now = new Date("2026-06-10T12:00:00Z");
    expect(activityText("2026-06-10T10:00:00Z", now)).toBe("today");
    expect(activityText("2026-06-09T10:00:00Z", now)).toBe("yesterday");
    expect(activityText("2026-05-21T12:00:00Z", now)).toBe("20 days ago");
    expect(activityText("0001-01-01T00:00:00Z", now)).toBe("");
    expect(activityText("", now)).toBe("");
  });
  it("removal is offered only where the core may allow it", () => {
    expect(canRemove(wt())).toBe(true);
    expect(canRemove(wt({ Main: true }))).toBe(false);
    expect(canRemove(wt({ Current: true }))).toBe(false);
    expect(canRemove(wt({ Missing: true }))).toBe(false);
    expect(canRemove(wt({ Locked: true }))).toBe(false);
    expect(canRemove(wt({ Busy: { Kind: "working", By: "run", RunID: 1 } }))).toBe(false);
    expect(canRemove(wt({ Swarm: { Linked: false, Reason: "no_record" } }))).toBe(false);
    expect(canRemove(wt({ Swarm: { Linked: true, RunID: 1, State: "failed", Protected: false } }))).toBe(true);
  });
  it("branch search", () => {
    expect(filterBranches([br("main"), br("Feature/X"), br("dev")], "feat").map((b) => b.Name)).toEqual(["Feature/X"]);
    expect(filterBranches([br("a"), br("b")], " ").length).toBe(2);
  });
});
