import { describe, expect, it } from "vitest";
import { busyText, copyReasonText, linkReasonText, pruneReasonText, refusalText, staleText, swarmLinkText, warningText } from "./text";

// Все виды из design §2 изменения branch-worktree-panel.
const REFUSALS = [
  "tracked_changes", "uncommitted_changes", "busy", "branch_in_other_worktree", "invalid_branch_name",
  "branch_exists", "branch_missing", "dir_exists", "main_worktree", "current_worktree", "locked",
  "nested_worktree", "swarm_link_unknown", "swarm_run_protected", "state_changed", "prune_blocked", "git_failed",
];
const WARNINGS = [
  "unmerged_commits", "no_base", "detached_unreachable", "loses_changes", "loses_ignored", "config_copy_skipped", "not_pruned",
];
const STALE = ["missing", "swarm_run_not_active", "merged", "no_activity"];

describe("refusalText", () => {
  it.each(REFUSALS)("gives a non-empty text for %s", (k) => {
    expect(refusalText({ Kind: k }).trim()).not.toBe("");
  });
  it("matches the spec wording", () => {
    expect(refusalText({ Kind: "tracked_changes", Count: 2 })).toBe("2 tracked files changed");
    expect(refusalText({ Kind: "uncommitted_changes", Count: 2 })).toBe("2 uncommitted changes");
    expect(refusalText({ Kind: "branch_exists" })).toBe("branch already exists");
    expect(refusalText({ Kind: "invalid_branch_name" })).toBe("invalid branch name");
  });
  it("names the turn or the run", () => {
    expect(refusalText({ Kind: "busy", By: "turn" })).toMatch(/turn/);
    expect(refusalText({ Kind: "busy", By: "run", RunID: 5 })).toMatch(/run #5/);
  });
  it("shows a missing worktree of a branch", () => {
    expect(refusalText({ Kind: "branch_in_other_worktree", Path: "/x", Missing: true })).toMatch(/missing: \/x/);
    expect(refusalText({ Kind: "branch_in_other_worktree", Path: "/x" })).toMatch(/another worktree: \/x/);
  });
  it("passes git stderr through", () => {
    expect(refusalText({ Kind: "git_failed", GitStderr: "error: x\n" })).toBe("git failed: error: x");
  });
  it("explains prune refusals with a path", () => {
    expect(refusalText({ Kind: "prune_blocked", Path: "/w", Reason: "existing_dir" })).toMatch(/\/w.*git worktree repair/);
    expect(refusalText({ Kind: "prune_blocked", Path: "/w", Reason: "unknown_link" })).toMatch(/outside the panel/);
  });
  it("never returns an empty text for an unknown kind", () => {
    expect(refusalText({ Kind: "something_new" })).toMatch(/something_new/);
    expect(refusalText({ Kind: "" }).trim()).not.toBe("");
  });
});

describe("warningText", () => {
  it.each(WARNINGS)("gives a non-empty text for %s", (k) => {
    expect(warningText({ Kind: k }).trim()).not.toBe("");
  });
  it("matches the spec wording", () => {
    expect(warningText({ Kind: "unmerged_commits", Count: 2, Base: "main" })).toBe("2 unmerged commits, the branch will be kept");
    expect(warningText({ Kind: "detached_unreachable", Count: 2 })).toMatch(/2 commits will be left without a branch/);
  });
  it("does not promise to keep a branch for a detached HEAD", () => {
    expect(warningText({ Kind: "unmerged_commits", Count: 1, Base: "main" }, true)).not.toMatch(/branch will be kept/);
    expect(warningText({ Kind: "no_base" }, true)).not.toMatch(/branch will be kept/);
  });
  it("unknown kind is not empty", () => {
    expect(warningText({ Kind: "zzz" })).toMatch(/zzz/);
  });
});

describe("staleText", () => {
  it.each(STALE)("gives a non-empty text for %s", (k) => {
    expect(staleText({ Kind: k }).trim()).not.toBe("");
  });
  it("matches the spec wording", () => {
    expect(staleText({ Kind: "merged", Base: "main" })).toBe("merged into main");
    expect(staleText({ Kind: "no_activity", Days: 20 })).toBe("no activity for 20 days");
    expect(staleText({ Kind: "swarm_run_not_active", RunID: 3 })).toBe("swarm run not active");
  });
  it("unknown kind is not empty", () => {
    expect(staleText({ Kind: "zzz" })).toMatch(/zzz/);
  });
});

describe("reason texts", () => {
  it.each(["no_record", "ambiguous", "read_error", "other"])("link reason %s", (r) => {
    expect(linkReasonText(r).trim()).not.toBe("");
  });
  it.each(["unsafe_path", "dest_exists", "io_error", "other"])("copy reason %s", (r) => {
    expect(copyReasonText(r).trim()).not.toBe("");
  });
  it.each(["busy", "existing_dir", "unknown_link", "protected_run", "protected", "unexpected", "other"])("prune reason %s", (r) => {
    expect(pruneReasonText(r).trim()).not.toBe("");
  });
  it("busy and swarm link", () => {
    expect(busyText({ Kind: "working", By: "run", RunID: 4 })).toMatch(/run #4/);
    expect(busyText({ Kind: "free" })).toBe("free");
    expect(swarmLinkText({ Linked: true, RunID: 7, State: "failed" })).toBe("run #7: failed");
    expect(swarmLinkText({ Linked: true, RunID: 9, State: "proposed", Try: true })).toMatch(/trial #9/);
    expect(swarmLinkText({ Linked: false, Reason: "ambiguous" })).toMatch(/several/);
  });
});
