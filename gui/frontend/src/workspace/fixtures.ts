// Сводки веток и ворктри для тестов.
import type { BranchLike, OverviewLike, OverviewResultLike, WorktreeLike } from "./types";

export function wt(over: Partial<WorktreeLike> = {}): WorktreeLike {
  return {
    Path: "/dev/app",
    Main: false,
    Current: false,
    Branch: "main",
    Detached: false,
    HEAD: "abcdef1234567",
    Missing: false,
    Broken: false,
    Locked: false,
    ChangesKnown: true,
    Changes: 0,
    Tracked: 0,
    Sessions: [],
    Activity: "",
    Busy: { Kind: "free" },
    Stale: null,
    Swarm: null,
    ...over,
  };
}

export function br(name: string, over: Partial<BranchLike> = {}): BranchLike {
  return { Name: name, SHA: "abc", Current: false, WorktreePath: "", WorktreeMissing: false, ...over };
}

export function overview(over: Partial<OverviewLike> = {}): OverviewLike {
  return {
    Availability: "available",
    Root: "/dev/app",
    Base: "main",
    Head: { Unborn: false, Branch: "main", Detached: false, ShortSHA: "abcdef1", Changes: 0, Tracked: 0 },
    Branches: [br("main", { Current: true }), br("dev")],
    Worktrees: [wt({ Path: "/dev/app", Main: true, Current: true })],
    Swarm: [],
    ...over,
  };
}

export function result(ov: OverviewLike = overview()): OverviewResultLike {
  return { Overview: ov, Refusal: null };
}
