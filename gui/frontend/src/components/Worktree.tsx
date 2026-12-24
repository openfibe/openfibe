// Рабочая копия чата (isolate-chat-session-worktrees): путь и ветка копии, выбор
// местных правок для старого чата, перенос результата в источник и удаление копии.
// Правил здесь нет: решает ядро, окно показывает его ответ и ждёт подтверждения.
import { createContext, useCallback, useContext, useEffect, useRef, useState } from "react";
import { useBackend, type Backend } from "../api/backend";
import type { chat } from "../api/models";
import type { SessionView } from "../chat/session";
import { lastTurn } from "../chat/tabs";

const reason = (e: unknown) => (e instanceof Error ? e.message : String(e));

// togglePath выбирает путь вместе с парой переименования: старое и новое имя идут вместе.
export function togglePath(selected: Set<string>, path: string, pairs: chat.TreeView["Pairs"], on: boolean): Set<string> {
  const next = new Set(selected);
  for (const p of [path, pairs?.[path]]) {
    if (!p) continue;
    if (on) next.add(p);
    else next.delete(p);
  }
  return next;
}

// Плашка и список публикуют результат операции сразу, не дожидаясь хода.
const TREE_CHANGED = "fibe:worktree-changed";

export function treeChanged(tree: chat.TreeView) {
  window.dispatchEvent(new CustomEvent(TREE_CHANGED, { detail: tree }));
}

export function useTreeChange(onChange: (tree: chat.TreeView) => void) {
  useEffect(() => {
    const listener = (event: Event) => onChange((event as CustomEvent<chat.TreeView>).detail);
    window.addEventListener(TREE_CHANGED, listener);
    return () => window.removeEventListener(TREE_CHANGED, listener);
  }, [onChange]);
}

// Окно, плашка и подсказки читают одну сводку активной вкладки.
type ActiveTree = { tree: chat.TreeView | null; error: string; root: string | null; loading?: boolean };
const emptyTree: ActiveTree = { tree: null, error: "", root: null };
const loadingTree = { ...emptyTree, loading: true };
export const TreeContext = createContext<ActiveTree>(emptyTree);

export function useActiveTree(backend: Backend, id: string | null, version: string): ActiveTree {
  const [state, setState] = useState<{ id: string; value: ActiveTree } | null>(null);
  const asked = useRef(0);
  const accept = useCallback((tree: chat.TreeView) => {
    if (!tree || tree.ID !== id) return;
    asked.current++;
    setState({ id, value: { tree, error: "", root: tree.State === "ready" ? tree.Root : null } });
  }, [id]);
  useTreeChange(accept);
  useEffect(() => {
    if (!id) return;
    const n = ++asked.current;
    backend.chat.Worktree(id, "summary", "", null).then(
      (v) => n === asked.current && accept(v),
      (e) => n === asked.current && setState({ id, value: { ...emptyTree, error: reason(e) } }),
    );
    return () => {
      asked.current++;
    };
  }, [backend, id, version, accept]);
  return state?.id === id ? state.value : id ? loadingTree : emptyTree;
}

// TreesPanel — сохранённые копии чатов проекта, в том числе пережившие удаление
// чата: путь, ветка, состояние и удаление после отдельного подтверждения.
export function TreesPanel({ repo, version, onOpen }: { repo: string; version?: unknown; onOpen: (id: string) => void }) {
  const backend = useBackend();
  const [trees, setTrees] = useState<chat.TreeView[] | null>(null);
  const [error, setError] = useState("");
  const [confirm, setConfirm] = useState<chat.TreeView | null>(null);
  const [busy, setBusy] = useState(false);
  const load = useCallback(() => {
    let live = true;
    backend.chat.Trees(repo).then(
      (l) => {
        if (!live) return;
        setTrees(l ?? []);
        setError("");
      },
      (e) => live && setError(reason(e)),
    );
    return () => {
      live = false;
    };
  }, [backend, repo]);
  const [revision, setRevision] = useState(0);
  useTreeChange(() => setRevision((n) => n + 1));
  useEffect(() => load(), [load, version, revision]);
  const remove = async (t: chat.TreeView) => {
    setBusy(true);
    setError("");
    try {
      const removed = await backend.chat.Worktree(t.ID, "remove", t.Root, null);
      setConfirm(null);
      treeChanged(removed);
    } catch (e) {
      setError(reason(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <section aria-label="Chat copies" className="trees-panel">
      {trees && trees.length === 0 && <p className="empty">No chat copies in this project.</p>}
      <ul>
        {(trees ?? []).map((t) => (
          <li key={t.ID}>
            <span title={t.Root}>{t.Root}</span>
            <span className="state">
              {t.Branch} — {t.State}
            </span>
            <button type="button" onClick={() => onOpen(t.ID)}>
              Open chat
            </button>
            <button type="button" disabled={busy} onClick={() => setConfirm(t)}>
              Remove
            </button>
          </li>
        ))}
      </ul>
      {confirm && (
        <div role="dialog" aria-label="Remove the chat copy" className="worktree-dialog">
          <p>
            Remove the folder {confirm.Root}? The branch {confirm.Branch} and the chat history stay. A busy copy or a copy with unsaved
            files is not removed.
          </p>
          <div className="buttons">
            <button type="button" disabled={busy} onClick={() => void remove(confirm)}>
              Remove {confirm.Root}
            </button>
            <button type="button" onClick={() => setConfirm(null)}>
              Cancel
            </button>
          </div>
        </div>
      )}
      {error && (
        <p role="alert" className="error">
          {error}
        </p>
      )}
    </section>
  );
}

export function WorktreeBar({ view }: { view: SessionView }) {
  const backend = useBackend();
  const id = view.session.ID;
  const running = lastTurn(view)?.State === "running";
  const { tree, error: loadError, loading } = useContext(TreeContext);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [choice, setChoice] = useState<chat.TreeView | null>(null);
  const [transfer, setTransfer] = useState<chat.TreeView | null>(null);
  const [removing, setRemoving] = useState(false);
  useTreeChange((next) => {
    if (next.ID !== id) return;
    setChoice(null);
    setTransfer(null);
    setRemoving(false);
    setError("");
  });

  const act = async (action: string, token: string, paths: string[] | null, then?: (v: chat.TreeView) => void) => {
    setBusy(true);
    setError("");
    try {
      const result = await backend.chat.Worktree(id, action, token, paths);
      if (then) then(result);
      else treeChanged(result);
    } catch (e) {
      setError(reason(e));
    } finally {
      setBusy(false);
    }
  };

  const alert = (error || loadError) && (
    <p role="alert" className="error">
      {error || loadError}
    </p>
  );
  const recheck = (
    <button type="button" disabled={busy} onClick={() => void act("summary", "", null)}>
      Check again
    </button>
  );
  const skipped = (v: chat.TreeView | null) =>
    (v?.Skipped ?? []).length > 0 && (
      <p className="warning">Not copied: {(v?.Skipped ?? []).join(", ")} (links and other special files are not supported).</p>
    );
  if (loading) return <div className="worktree-bar" role="status">Checking chat copy…</div>;
  if (!tree) return alert ? <div className="worktree-bar">{alert}{recheck}</div> : null;
  if (tree.State === "shared") {
    return (
      <div className="worktree-bar" role="status" aria-label="Chat copy">
        Shared folder: this folder has no git repository, so chats work in it directly, one at a time.
        {alert}
      </div>
    );
  }
  if (tree.State === "removed") {
    return (
      <div className="worktree-bar" role="status" aria-label="Chat copy">
        The chat copy was removed. The branch {tree.Branch} and the chat history stay.
        {alert}
      </div>
    );
  }
  if (tree.State === "interrupted") {
    return (
      <div className="worktree-bar warning" role="status" aria-label="Chat copy">
        <p>{tree.Reason}. The chat does not run until it is checked.</p>
        <button type="button" disabled={busy} onClick={() => void act("retry", "", null)}>
          Check the transfer
        </button>
        {alert}
      </div>
    );
  }
  if (tree.State === "empty" || tree.State === "unavailable" || tree.State === "preparing") {
    return (
      <div className="worktree-bar warning" role="status" aria-label="Chat copy">
        <p>
          The chat copy is not available{tree.Root ? ` at ${tree.Root}` : ""}: {tree.Reason || "it is not prepared yet"}. The chat does
          not run in the project folder instead.
        </p>
        {recheck}
        {tree.State === "preparing" && (
          <button type="button" disabled={busy} onClick={() => void act("retry", "", null)}>
            Finish preparing
          </button>
        )}
        {alert}
      </div>
    );
  }
  if (tree.State === "choose") {
    const choose = () => void act("status", "", null, (v) => {
      if (v.State === "choose") setChoice(v);
      else treeChanged(v);
    });
    return (
      <div className="worktree-bar worktree-setup" aria-label="Chat copy" role="group">
        <span title={tree.Base}>
          Create a chat copy of {tree.Source} before sending
          <br />
          <code>{tree.Base.slice(0, 8)}</code> {tree.SourceBranch} · Create from HEAD leaves local changes out
        </span>
        <button type="button" disabled={busy} onClick={() => void act("create", tree.Token, [])}>
          Create from HEAD
        </button>
        <button type="button" disabled={busy} onClick={choose}>
          {busy && !choice ? "Preparing…" : "Choose local changes…"}
        </button>
        {choice ? (
          <CopyDialog
            tree={choice}
            busy={busy}
            error={error}
            onRefresh={choose}
            onCreate={(paths) => void act("create", choice.Token, paths)}
            onCancel={() => {
              setChoice(null);
              setError("");
            }}
          />
        ) : alert && <>{alert}{recheck}</>}
      </div>
    );
  }

  const conflict = transfer?.Reason ?? "";
  return (
    <div className="worktree-bar" role="status" aria-label="Chat copy">
      <span title={`${tree.Root} on ${tree.Branch}`}>
        {tree.SourceBranch && tree.Base && (
          <>Base <code title={tree.Base}>{tree.SourceBranch} @ {tree.Base.slice(0, 8)}</code> · </>
        )}
        Chat copy: {tree.Root} on {tree.Branch}
      </span>
      {tree.Reason && <p className="warning">{tree.Reason}</p>}
      <details className="copy-actions">
        <summary>Copy actions</summary>
        <div className="buttons" onClick={e => { e.currentTarget.closest("details")!.open = false; }}>
      <button
        type="button"
        disabled={busy || running}
        onClick={() => void act("preview", "", null, setTransfer)}
      >
        Preview transfer
      </button>
      <button type="button" disabled={busy || running} onClick={() => setRemoving(true)}>
        Remove the copy
      </button>
        </div>
      </details>
      {transfer && (
        <div role="dialog" aria-label="Transfer to the project" className="worktree-dialog">
          {(transfer.Paths ?? []).length === 0 ? (
            <p>Nothing new to transfer.</p>
          ) : (
            <>
              <p>
                Apply to {tree.Source}
                {transfer.SourceBranch ? ` (branch ${transfer.SourceBranch})` : ""} without a commit and without staging:
              </p>
              <ul>
                {(transfer.Paths ?? []).map((p) => (
                  <li key={p}>{p}</li>
                ))}
              </ul>
              <pre className="diff">{transfer.Diff}</pre>
            </>
          )}
          {skipped(transfer)}
          {conflict && <p className="warning">{conflict}</p>}
          <div className="buttons">
            {(transfer.Paths ?? []).length > 0 && !conflict && (
              <button
                type="button"
                disabled={busy}
                onClick={() => void act("apply", transfer.Token, null)}
              >
                Apply to {tree.Source}
              </button>
            )}
            <button type="button" disabled={busy} onClick={() => void act("preview", "", null, setTransfer)}>
              Refresh
            </button>
            <button type="button" onClick={() => setTransfer(null)}>
              Cancel
            </button>
          </div>
        </div>
      )}
      {removing && (
        <div role="dialog" aria-label="Remove the chat copy" className="worktree-dialog">
          <p>
            Remove the folder {tree.Root}? The branch {tree.Branch} and the chat history stay. A copy with unsaved files is not
            removed.
          </p>
          <div className="buttons">
            <button
              type="button"
              disabled={busy}
              onClick={() => void act("remove", tree.Root, null)}
            >
              Remove {tree.Root}
            </button>
            <button type="button" onClick={() => setRemoving(false)}>
              Cancel
            </button>
          </div>
        </div>
      )}
      {alert}
    </div>
  );
}

// В DOM попадает только текущая страница списка.
const PAGE_SIZE = 50;

function CopyDialog({ tree, busy, error, onRefresh, onCreate, onCancel }: {
  tree: chat.TreeView;
  busy: boolean;
  error: string;
  onRefresh: () => void;
  onCreate: (paths: string[]) => void;
  onCancel: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [selected, setSelected] = useState(new Set<string>());
  const [filter, setFilter] = useState("");
  const [page, setPage] = useState(0);
  useEffect(() => {
    const el = dialog.current!;
    el.showModal();
    return () => el.close();
  }, []);
  useEffect(() => {
    // После обновления подтверждаем только видимые в новом снимке пары.
    const offered = new Set(tree.Paths);
    setSelected((prev) => {
      const next = new Set<string>();
      for (const p of prev) {
        const pair = tree.Pairs?.[p];
        if (offered.has(p) && (!pair || prev.has(pair))) next.add(p);
      }
      return next;
    });
    setPage(0);
  }, [tree]);
  const paths = tree.Paths ?? [];
  const query = filter.toLowerCase();
  const matches = query ? paths.filter((p) => p.toLowerCase().includes(query)) : paths;
  const start = page * PAGE_SIZE;
  return (
    <dialog className="copy-dialog" aria-label="Chat copy" ref={dialog} onCancel={(e) => {
      e.preventDefault();
      if (!busy) onCancel();
    }}>
      <h3>Copy local changes</h3>
      <p>{tree.Source} · {tree.SourceBranch} {tree.Base.slice(0, 8)}</p>
      <p>The new branch starts at HEAD. Selected files use the version on disk and stay unstaged.</p>
      {paths.length > 0 && (
        <input type="search" aria-label="Filter files" placeholder="Filter files" value={filter}
          onChange={(e) => { setFilter(e.target.value); setPage(0); }} />
      )}
      <div className="copy-files" key={`${page}:${filter}`}>
        {matches.length === 0 && <p>{paths.length ? "No matching files" : "No local changes to copy"}</p>}
        {matches.slice(start, start + PAGE_SIZE).map((p) => (
          <label key={p}>
            <input type="checkbox" disabled={busy} checked={selected.has(p)}
              onChange={(e) => setSelected(togglePath(selected, p, tree.Pairs, e.target.checked))} />
            <span>{p}{tree.Pairs?.[p] && <span className="state"> — renamed with {tree.Pairs[p]}</span>}</span>
          </label>
        ))}
        {!!tree.Skipped?.length && <p className="warning">Not copied: {tree.Skipped.join(", ")} (links and other special files are not supported).</p>}
      </div>
      {matches.length > PAGE_SIZE && (
        <div className="buttons">
          <button type="button" disabled={!page} onClick={() => setPage(page - 1)}>Previous</button>
          {start + 1}–{Math.min(start + PAGE_SIZE, matches.length)} of {matches.length}
          <button type="button" disabled={start + PAGE_SIZE >= matches.length} onClick={() => setPage(page + 1)}>Next</button>
        </div>
      )}
      {error && <p role="alert" className="error">{error}</p>}
      <div className="buttons">
        <span>{selected.size} selected</span>
        <button type="button" disabled={busy} onClick={onRefresh}>Refresh</button>
        <button type="button" disabled={busy} onClick={onCancel}>Cancel</button>
        <button type="button" disabled={busy} onClick={() => onCreate([...selected])}>
          {selected.size ? "Create with selected files" : "Create from HEAD"}
        </button>
      </div>
    </dialog>
  );
}
