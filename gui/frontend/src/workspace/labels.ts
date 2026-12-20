// Подписи метки ветки, полосы проектов и строк панели — чистые функции сводки.
import type { OverviewLike, WorktreeLike } from "./types";
import { plural } from "./text";

// branchLabel — текст метки у поля ввода; null — метку не показываем
// (вне репозитория, bare, ветка без первого коммита).
export function branchLabel(ov: OverviewLike | null | undefined): { text: string; changes: number } | null {
  if (!ov || ov.Availability !== "available" || ov.Head.Unborn) return null;
  const h = ov.Head;
  const text = h.Detached ? `${h.ShortSHA} (detached)` : h.Branch;
  if (!text) return null;
  return { text, changes: h.Changes };
}

// changesText — «3 changes» для метки; пусто при чистой копии.
export function changesText(n: number): string {
  return n > 0 ? plural(n, "change") : "";
}

function baseName(p: string): string {
  const parts = p.replace(/\/+$/, "").split("/");
  return parts[parts.length - 1] || p;
}

// mainWorktree — основной ворктри сводки.
export function mainWorktree(ov: OverviewLike): WorktreeLike | undefined {
  return (ov.Worktrees ?? []).find((w) => w.Main);
}

// projectCaption — подпись «репозиторий · ветка» у связанного ворктри в полосе
// проектов; null у основного ворктри и вне доступного репозитория.
export function projectCaption(ov: OverviewLike | null | undefined): string | null {
  if (!ov || ov.Availability !== "available") return null;
  const cur = (ov.Worktrees ?? []).find((w) => w.Current) ?? (ov.Swarm ?? []).find((w) => w.Current);
  if (!cur || cur.Main) return null;
  const main = mainWorktree(ov);
  const repo = main ? baseName(main.Path) : baseName(ov.Root);
  const head = ov.Head.Detached ? ov.Head.ShortSHA : ov.Head.Branch;
  return head ? `${repo} · ${head}` : null;
}

// worktreeHead — ветка или короткий SHA строки ворктри.
export function worktreeHead(w: WorktreeLike): string {
  if (w.Branch) return w.Branch;
  return w.HEAD ? `${w.HEAD.slice(0, 7)} (detached)` : "(unknown)";
}

// activityText — давность активности: «today», «3 days ago»; пусто без данных.
export function activityText(iso: string, now: Date = new Date()): string {
  const t = Date.parse(iso);
  if (!iso || Number.isNaN(t) || t <= 0 || new Date(t).getUTCFullYear() < 1971) return "";
  const days = Math.floor((now.getTime() - t) / 86_400_000);
  if (days <= 0) return "today";
  if (days === 1) return "yesterday";
  return `${days} days ago`;
}

// canRemove — показывать ли действие удаления (окончательно решает ядро планом).
export function canRemove(w: WorktreeLike): boolean {
  if (w.Main || w.Current || w.Missing || w.Broken || w.Locked) return false;
  if (w.Busy.Kind === "working") return false;
  if (w.Swarm && (!w.Swarm.Linked || w.Swarm.Protected)) return false;
  return true;
}

// filterBranches — поиск по подстроке без учёта регистра.
export function filterBranches<T extends { Name: string }>(list: T[], q: string): T[] {
  const s = q.trim().toLowerCase();
  return s ? list.filter((b) => b.Name.toLowerCase().includes(s)) : list;
}
