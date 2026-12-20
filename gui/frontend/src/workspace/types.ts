// Структурные типы сводки веток и ворктри: поля совпадают с JSON
// internal/core/workspace и gui/internal/app (WorkspaceAPI); время — строка RFC 3339.
import type { BusyLike, RefusalLike, StaleLike, SwarmLinkLike, WarningLike } from "./text";

export interface HeadStateLike {
  Unborn: boolean;
  Branch: string;
  Detached: boolean;
  ShortSHA: string;
  Changes: number;
  Tracked: number;
}

export interface BranchLike {
  Name: string;
  SHA: string;
  Current: boolean;
  WorktreePath: string;
  WorktreeMissing: boolean;
}

export interface WorktreeLike {
  Path: string;
  ID?: string;
  Main: boolean;
  Current: boolean;
  Branch: string;
  Detached: boolean;
  HEAD: string;
  Missing: boolean;
  Broken: boolean;
  Locked: boolean;
  ChangesKnown: boolean;
  Changes: number;
  Tracked: number;
  Sessions: string[] | null;
  Activity: string;
  Busy: BusyLike;
  Stale: StaleLike | null;
  Swarm: SwarmLinkLike | null;
}

export interface OverviewLike {
  Availability: string;
  Root: string;
  Base?: string;
  Head: HeadStateLike;
  Branches: BranchLike[] | null;
  Worktrees: WorktreeLike[] | null;
  Swarm: WorktreeLike[] | null;
}

export interface OverviewResultLike {
  Overview: OverviewLike;
  Refusal: RefusalLike | null;
}

export interface ActionResultLike {
  Refusal: RefusalLike | null;
  Path: string;
  Warnings: WarningLike[] | null;
}

export interface RemovalPlanLike {
  Path: string;
  Force: boolean;
  HEAD: string;
  Branch: string;
  Warnings: WarningLike[] | null;
}

export interface PrunePlanLike {
  Paths: string[] | null;
  Warnings: WarningLike[] | null;
}
