// Всплывающая панель веток и ворктри у поля ввода: вкладки «Branches» и «Worktrees».
// Логика проверок — в ядре; панель показывает сводку, зовёт действия и тексты отказов.
import { useEffect, useState } from "react";
import { useBackend } from "../api/backend";
import { useProjectActions } from "./context";
import { activityText, canRemove, filterBranches, worktreeHead } from "./labels";
import { busyText, refusalText, staleText, swarmLinkText, warningText } from "./text";
import type {
  ActionResultLike, OverviewLike, PrunePlanLike, RemovalPlanLike, WorktreeLike,
} from "./types";
import type { RefusalLike, WarningLike } from "./text";

export interface WorkspacePanelProps {
  dir: string;
  overview: OverviewLike;
  onChanged(): void;
}

// План уходит обратно в ядро ровно таким, каким пришёл: тип — из привязки Wails.
type Backend = ReturnType<typeof useBackend>;
type RemovalPlan = Parameters<Backend["workspace"]["Remove"]>[1];
type PrunePlan = Parameters<Backend["workspace"]["Prune"]>[1];

type Confirm =
  | { kind: "remove"; plan: RemovalPlan; view: RemovalPlanLike; detached: boolean }
  | { kind: "prune"; plan: PrunePlan; view: PrunePlanLike };

export function WorkspacePanel({ dir, overview, onChanged }: WorkspacePanelProps) {
  const [tab, setTab] = useState<"branches" | "worktrees">("branches");
  return (
    <div className="workspace-panel" role="dialog" aria-label="Branches and worktrees">
      <div role="tablist" className="workspace-tabs">
        <button type="button" role="tab" aria-selected={tab === "branches"} onClick={() => setTab("branches")}>
          Branches
        </button>
        <button type="button" role="tab" aria-selected={tab === "worktrees"} onClick={() => setTab("worktrees")}>
          Worktrees
        </button>
      </div>
      {tab === "branches" ? (
        <BranchesTab dir={dir} overview={overview} onChanged={onChanged} />
      ) : (
        <WorktreesTab dir={dir} overview={overview} onChanged={onChanged} />
      )}
    </div>
  );
}

// sessionsOf — « · N sessions» ворктри path, где извлечена ветка; пусто без сеансов.
function sessionsOf(ov: OverviewLike, path: string): string {
  const w = [...(ov.Worktrees ?? []), ...(ov.Swarm ?? [])].find((x) => x.Path === path);
  const n = w?.Sessions?.length ?? 0;
  if (n === 0) return "";
  return n === 1 ? " · 1 session" : ` · ${n} sessions`;
}

function useAction(onChanged: () => void) {
  const [message, setMessage] = useState<string>("");
  const [warnings, setWarnings] = useState<WarningLike[]>([]);
  const run = async (fn: () => Promise<unknown>): Promise<ActionResultLike | null> => {
    setMessage("");
    setWarnings([]);
    try {
      const r = (await fn()) as ActionResultLike;
      if (r?.Refusal) {
        setMessage(refusalText(r.Refusal));
        return r;
      }
      setWarnings(r?.Warnings ?? []);
      onChanged();
      return r;
    } catch (e) {
      setMessage(String(e));
      return null;
    }
  };
  return { message, setMessage, warnings, run };
}

function BranchesTab({ dir, overview, onChanged }: WorkspacePanelProps) {
  const backend = useBackend();
  const actions = useProjectActions();
  const [query, setQuery] = useState("");
  const [name, setName] = useState("");
  const [other, setOther] = useState<RefusalLike | null>(null);
  const { message, run } = useAction(onChanged);
  const branches = filterBranches(overview.Branches ?? [], query);

  const switchTo = async (b: string) => {
    setOther(null);
    const r = await run(() => backend.workspace.Switch(dir, b));
    if (r?.Refusal?.Kind === "branch_in_other_worktree") setOther(r.Refusal);
  };

  return (
    <div className="workspace-branches">
      <input type="search" aria-label="Search branches" placeholder="Search branches"
        value={query} onChange={(e) => setQuery(e.target.value)} />
      <ul aria-label="Local branches">
        {branches.map((b) => (
          <li key={b.Name} className={b.Current ? "current" : undefined}>
            <button type="button" disabled={b.Current} aria-current={b.Current ? "true" : undefined}
              onClick={() => void switchTo(b.Name)}>
              {b.Name}
            </button>
            {b.Current && <span className="tag">current</span>}
            {b.WorktreePath && (
              <span className="tag" title={b.WorktreePath}>
                {b.WorktreeMissing ? "in a missing worktree" : "in another worktree"}
                {sessionsOf(overview, b.WorktreePath)}
              </span>
            )}
            {b.WorktreePath && !b.WorktreeMissing && (
              <button type="button" aria-label={`Open worktree of ${b.Name}`}
                onClick={() => void actions.openProject(b.WorktreePath)}>
                Open
              </button>
            )}
          </li>
        ))}
      </ul>
      {message && <p role="alert" className="workspace-error">{message}</p>}
      {other && !other.Missing && other.Path && (
        <button type="button" onClick={() => void actions.openProject(other.Path!)}>
          Open worktree {other.Path}
        </button>
      )}
      <form className="workspace-create" onSubmit={(e) => {
        e.preventDefault();
        if (name.trim()) void run(() => backend.workspace.CreateBranch(dir, name.trim())).then((r) => {
          if (r && !r.Refusal) setName("");
        });
      }}>
        <input aria-label="New branch name" placeholder="New branch from HEAD" value={name}
          onChange={(e) => setName(e.target.value)} />
        <button type="submit" disabled={!name.trim()}>Create branch</button>
      </form>
    </div>
  );
}

function WorktreeRow({ w, onRemove, onReveal, actions }: {
  w: WorktreeLike;
  onRemove(w: WorktreeLike): void;
  onReveal(path: string): void;
  actions: ReturnType<typeof useProjectActions>;
}) {
  const sessions = w.Sessions ?? [];
  const activity = activityText(w.Activity);
  return (
    <li className={w.Current ? "current" : undefined} aria-label={w.Path}>
      <div className="wt-head">
        <span className="wt-path" title={w.Path}>{w.Path}</span>
        <span className="tag">{worktreeHead(w)}</span>
        {w.Current && <span className="tag">current</span>}
        {w.Main && <span className="tag">main worktree</span>}
        {w.Broken && <span className="tag">broken: run git worktree repair</span>}
        {w.Locked && <span className="tag">locked</span>}
      </div>
      <div className="wt-meta">
        <span>{busyText(w.Busy)}</span>
        {sessions.length > 0 && <span>{sessions.length === 1 ? "1 session" : `${sessions.length} sessions`}</span>}
        {sessions.map((id, i) => (
          <button key={id} type="button" className="link" title={id}
            aria-label={`Open session ${i + 1} of ${w.Path}`} onClick={() => actions.openSession(id)}>
            session {i + 1}
          </button>
        ))}
        {w.ChangesKnown && w.Changes > 0 && <span>{w.Changes === 1 ? "1 change" : `${w.Changes} changes`}</span>}
        {activity && <span>active {activity}</span>}
        {w.Stale && <span className="stale">stale: {staleText(w.Stale)}</span>}
        {w.Swarm && <span>{swarmLinkText(w.Swarm)}</span>}
      </div>
      <div className="wt-actions">
        {!w.Missing && !w.Current && (
          <button type="button" onClick={() => void actions.openProject(w.Path)}>Open</button>
        )}
        {!w.Missing && (
          <button type="button" onClick={() => void actions.newSession(w.Path)}>Start session</button>
        )}
        {!w.Missing && <button type="button" onClick={() => onReveal(w.Path)}>Show in Finder</button>}
        {canRemove(w) && <button type="button" onClick={() => onRemove(w)}>Remove</button>}
      </div>
    </li>
  );
}

function WorktreesTab({ dir, overview, onChanged }: WorkspacePanelProps) {
  const backend = useBackend();
  const actions = useProjectActions();
  const { message, setMessage, warnings, run } = useAction(onChanged);
  const [confirm, setConfirm] = useState<Confirm | null>(null);
  const [branch, setBranch] = useState("");
  const [from, setFrom] = useState(overview.Head.Branch || (overview.Branches ?? [])[0]?.Name || "");
  // Список веток обновился и выбранной базы в нём нет — берём текущую или первую.
  const names = (overview.Branches ?? []).map((b) => b.Name);
  useEffect(() => {
    if (!names.includes(from)) setFrom(overview.Head.Branch && names.includes(overview.Head.Branch) ? overview.Head.Branch : names[0] ?? "");
  }, [names.join("\n"), from, overview.Head.Branch]); // eslint-disable-line react-hooks/exhaustive-deps
  const list = overview.Worktrees ?? [];
  const swarm = overview.Swarm ?? [];
  const missing = [...list, ...swarm].some((w) => w.Missing);

  const askRemove = async (w: WorktreeLike) => {
    setMessage("");
    try {
      const r = await backend.workspace.PlanRemove(dir, w.Path);
      if (r.Refusal) setMessage(refusalText(r.Refusal as RefusalLike));
      else if (r.Plan) setConfirm({ kind: "remove", plan: r.Plan, view: r.Plan as unknown as RemovalPlanLike, detached: w.Detached });
      else setMessage("the core returned neither a plan nor a refusal");
    } catch (e) {
      setMessage(String(e));
    }
  };
  const askPrune = async () => {
    setMessage("");
    try {
      const r = await backend.workspace.PlanPrune(dir);
      if (r.Refusal) setMessage(refusalText(r.Refusal as RefusalLike));
      else if (r.Plan && (r.Plan.Paths ?? []).length > 0) setConfirm({ kind: "prune", plan: r.Plan, view: r.Plan as unknown as PrunePlanLike });
      else setMessage("no missing worktrees to clean up");
    } catch (e) {
      setMessage(String(e));
    }
  };
  const doConfirm = async () => {
    const c = confirm;
    setConfirm(null);
    if (!c) return;
    if (c.kind === "remove") await run(() => backend.workspace.Remove(dir, c.plan));
    else await run(() => backend.workspace.Prune(dir, c.plan));
  };
  const reveal = (path: string) => {
    backend.workspace.Reveal(path).catch((e: unknown) => setMessage(String(e)));
  };

  return (
    <div className="workspace-worktrees">
      <ul aria-label="Worktrees">
        {list.map((w) => (
          <WorktreeRow key={w.Path} w={w} onRemove={(x) => void askRemove(x)} onReveal={reveal} actions={actions} />
        ))}
      </ul>
      {swarm.length > 0 && (
        <details className="workspace-swarm">
          <summary>Swarm worktrees ({swarm.length})</summary>
          <ul aria-label="Swarm worktrees">
            {swarm.map((w) => (
              <WorktreeRow key={w.Path} w={w} onRemove={(x) => void askRemove(x)} onReveal={reveal} actions={actions} />
            ))}
          </ul>
        </details>
      )}
      {message && <p role="alert" className="workspace-error">{message}</p>}
      {warnings.length > 0 && (
        <ul className="workspace-warnings" aria-label="Warnings">
          {warnings.map((w, i) => <li key={i}>{warningText(w)}</li>)}
        </ul>
      )}
      {confirm && (
        <div className="workspace-confirm" role="alertdialog" aria-label="Confirm">
          {confirm.kind === "remove" ? (
            <p>Remove worktree {confirm.view.Path}?</p>
          ) : (
            <>
              <p>Clean up registrations of missing worktrees?</p>
              <ul aria-label="Paths to clean up">
                {(confirm.view.Paths ?? []).map((p) => <li key={p}>{p}</li>)}
              </ul>
            </>
          )}
          <ul aria-label="Confirmation warnings">
            {(confirm.view.Warnings ?? []).map((w, i) => (
              <li key={i}>{warningText(w, confirm.kind === "remove" && confirm.detached)}</li>
            ))}
          </ul>
          <button type="button" onClick={() => void doConfirm()}>
            {confirm.kind === "remove" ? "Remove" : "Clean up"}
          </button>
          <button type="button" onClick={() => setConfirm(null)}>Cancel</button>
        </div>
      )}
      {missing && <button type="button" onClick={() => void askPrune()}>Clean up missing</button>}
      <form className="workspace-create" onSubmit={(e) => {
        e.preventDefault();
        if (!branch.trim()) return;
        void run(() => backend.workspace.CreateWorktree(dir, branch.trim(), from)).then(async (r) => {
          if (r && !r.Refusal && r.Path) {
            setBranch("");
            await actions.openProject(r.Path);
          }
        });
      }}>
        <input aria-label="New worktree branch" placeholder="New branch" value={branch}
          onChange={(e) => setBranch(e.target.value)} />
        <label>
          <span>from</span>
          <select aria-label="Base branch" value={from} onChange={(e) => setFrom(e.target.value)}>
            {(overview.Branches ?? []).map((b) => <option key={b.Name} value={b.Name}>{b.Name}</option>)}
          </select>
        </label>
        <button type="submit" disabled={!branch.trim() || !from}>Create worktree</button>
      </form>
    </div>
  );
}
