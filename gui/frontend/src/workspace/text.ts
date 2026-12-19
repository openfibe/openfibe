// Английские тексты отказов, предупреждений и признаков панели веток и ворктри.
// Ядро (internal/core/workspace) отдаёт только вид и параметры; текст собирается здесь.

export interface RefusalLike {
  Kind: string;
  Count?: number;
  Path?: string;
  Missing?: boolean;
  By?: string;
  RunID?: number;
  State?: string;
  Reason?: string;
  GitStderr?: string;
}

export interface WarningLike {
  Kind: string;
  Count?: number;
  Base?: string;
  Path?: string;
  Reason?: string;
}

export interface StaleLike {
  Kind: string;
  RunID?: number;
  Base?: string;
  Days?: number;
}

export interface BusyLike {
  Kind: string;
  By?: string;
  RunID?: number;
}

export interface SwarmLinkLike {
  Linked: boolean;
  RunID?: number;
  State?: string;
  Reason?: string;
  Try?: boolean;
  Protected?: boolean;
}

// plural — «1 file» / «2 files».
export function plural(n: number, one: string, many = `${one}s`): string {
  return `${n} ${n === 1 ? one : many}`;
}

function runRef(id?: number): string {
  return id ? `run #${id}` : "a swarm run";
}

// linkReasonText — почему связь остатка роя с прогоном неизвестна.
export function linkReasonText(reason?: string): string {
  switch (reason) {
    case "no_record":
      return "no swarm run record matches it";
    case "ambiguous":
      return "several swarm runs match it";
    case "read_error":
      return "the run history could not be read";
    default:
      return reason ? `unknown link: ${reason}` : "the link to a swarm run is unknown";
  }
}

// copyReasonText — почему копия конфига fibe пропущена.
export function copyReasonText(reason?: string): string {
  switch (reason) {
    case "unsafe_path":
      return "the path is a symbolic link or not a regular file";
    case "dest_exists":
      return "the file already exists in the new worktree";
    case "io_error":
      return "the file could not be read or written";
    default:
      return reason || "unknown reason";
  }
}

// pruneReasonText — почему общая очистка отклонена.
export function pruneReasonText(reason?: string): string {
  switch (reason) {
    case "busy":
      return "a swarm run or a turn is working in it; wait until it ends";
    case "existing_dir":
      return "its directory exists but git lost the link; run git worktree repair or remove the directory by hand";
    case "unknown_link":
      return "it belongs to an unknown swarm run; check outside the panel that the run has ended";
    case "protected_run":
      return "its swarm run is not finished";
    case "protected":
      return "it is protected from removal";
    case "unexpected":
      return "git would also clean it, but it was not in the confirmed list";
    default:
      return reason || "unknown reason";
  }
}

// refusalText — причина отказа действия; неизвестный вид даёт непустой текст.
export function refusalText(r: RefusalLike): string {
  const n = r.Count ?? 0;
  switch (r.Kind) {
    case "tracked_changes":
      return `${plural(n, "tracked file")} changed`;
    case "uncommitted_changes":
      return `${plural(n, "uncommitted change")}`;
    case "busy":
      return r.By === "run"
        ? `${runRef(r.RunID)} is working in this worktree`
        : "a turn is in progress in this worktree";
    case "branch_in_other_worktree":
      return r.Missing
        ? `the branch is checked out in a worktree whose directory is missing: ${r.Path ?? ""}`
        : `the branch is checked out in another worktree: ${r.Path ?? ""}`;
    case "invalid_branch_name":
      return "invalid branch name";
    case "branch_exists":
      return "branch already exists";
    case "branch_missing":
      return "the local branch does not exist";
    case "dir_exists":
      return `directory already exists: ${r.Path ?? ""}`;
    case "main_worktree":
      return "the main worktree cannot be removed";
    case "current_worktree":
      return "the worktree of the current session cannot be removed";
    case "locked":
      return "the worktree is locked by git";
    case "nested_worktree":
      return `another worktree is inside it: ${r.Path ?? ""}`;
    case "swarm_link_unknown":
      return `cannot remove: ${linkReasonText(r.Reason)}`;
    case "swarm_run_protected":
      return `${runRef(r.RunID)} is ${r.State || "not finished"}; its worktree is kept`;
    case "state_changed":
      if (r.Reason === "missing") return "the directory is missing; only cleanup of the registration is possible";
      if (r.Reason === "broken") return "git lost the link to this directory; run git worktree repair";
      return "the worktree changed since the confirmation; check it again";
    case "prune_blocked":
      return `cleanup cancelled for ${r.Path ?? "a registration"}: ${pruneReasonText(r.Reason)}`;
    case "git_failed": {
      const msg = (r.GitStderr ?? "").trim();
      return msg ? `git failed: ${msg}` : "git failed";
    }
    default:
      return `action refused: ${r.Kind || "unknown reason"}`;
  }
}

// warningText — строка подтверждения удаления, очистки или итога создания.
export function warningText(w: WarningLike, detachedHead = false): string {
  const n = w.Count ?? 0;
  switch (w.Kind) {
    case "unmerged_commits":
      return detachedHead
        ? `${plural(n, "commit")} not merged into ${w.Base ?? "the base branch"}`
        : `${plural(n, "unmerged commit")}, the branch will be kept`;
    case "no_base":
      return detachedHead
        ? "no base branch: unmerged commits were not checked"
        : "no base branch: unmerged commits were not checked, the branch will be kept";
    case "detached_unreachable":
      return `${plural(n, "commit")} will be left without a branch and may be lost${w.Path ? ` (${w.Path})` : ""}`;
    case "loses_changes":
      return `${plural(n, "uncommitted change")} will be lost`;
    case "loses_ignored":
      return "the whole directory is removed, including ignored files and the local fibe config";
    case "config_copy_skipped":
      return `.fibe/profiles.yaml was not copied to ${w.Path ?? "the new worktree"}: ${copyReasonText(w.Reason)}`;
    case "not_pruned":
      return `registration is still present: ${w.Path ?? ""}`;
    default:
      return `warning: ${w.Kind || "unknown"}`;
  }
}

// staleText — причина устаревания ворктри.
export function staleText(s: StaleLike): string {
  switch (s.Kind) {
    case "missing":
      return "missing";
    case "swarm_run_not_active":
      return "swarm run not active";
    case "merged":
      return `merged into ${s.Base ?? "the base branch"}`;
    case "no_activity":
      return `no activity for ${plural(s.Days ?? 0, "day")}`;
    default:
      return `stale: ${s.Kind || "unknown"}`;
  }
}

// busyText — состояние занятости ворктри.
export function busyText(b: BusyLike): string {
  switch (b.Kind) {
    case "working":
      return b.By === "run" ? `working: ${runRef(b.RunID)}` : "working: turn in progress";
    case "open":
      return "open";
    case "free":
      return "free";
    default:
      return b.Kind || "unknown";
  }
}

// swarmLinkText — подпись остатка роя в свёрнутой группе.
export function swarmLinkText(l: SwarmLinkLike): string {
  if (!l.Linked) return linkReasonText(l.Reason);
  const what = l.Try ? "toolchain trial" : "run";
  return `${what} #${l.RunID ?? 0}: ${l.State || "unknown"}`;
}
