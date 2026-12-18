// Рабочая копия чата (isolate-chat-session-worktrees): путь и ветка копии, выбор
// местных правок для старого чата, перенос результата в источник и удаление копии.
// Правил здесь нет: решает ядро, окно показывает его ответ и ждёт подтверждения.
import { useCallback, useEffect, useRef, useState } from "react";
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

function treeChanged(tree: chat.TreeView) {
  window.dispatchEvent(new CustomEvent(TREE_CHANGED, { detail: tree }));
}

function useTreeChange(onChange: (tree: chat.TreeView) => void) {
  useEffect(() => {
    const listener = (event: Event) => onChange((event as CustomEvent<chat.TreeView>).detail);
    window.addEventListener(TREE_CHANGED, listener);
    return () => window.removeEventListener(TREE_CHANGED, listener);
  }, [onChange]);
}

// При смене вкладки или копии игнорируем запоздалый ответ предыдущего запроса.
export function useTreeRoot(backend: Backend, id: string | null, version: unknown): string | null {
  const [tree, setTree] = useState<chat.TreeView | null>(null);
  const asked = useRef(0);
  useTreeChange((next) => {
    if (next.ID !== id) return;
    asked.current++;
    setTree(next);
  });
  useEffect(() => {
    if (!id) return;
    const n = ++asked.current;
    backend.chat.Worktree(id, "status", "", null).then(
      (v) => n === asked.current && setTree(v),
      () => n === asked.current && setTree(null),
    );
    return () => {
      asked.current++;
    };
  }, [backend, id, version]);
  return tree && tree.ID === id && tree.State === "ready" ? tree.Root : null;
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
  const [tree, setTree] = useState<chat.TreeView | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [transfer, setTransfer] = useState<chat.TreeView | null>(null);
  const [removing, setRemoving] = useState(false);
  const asked = useRef(0);

  useTreeChange((next) => {
    if (next.ID !== id) return;
    asked.current++;
    setTree(next);
    setTransfer(null);
    setRemoving(false);
    setError("");
  });

  const refresh = useCallback(async (notify = false) => {
    const n = ++asked.current;
    try {
      const v = await backend.chat.Worktree(id, "status", "", null);
      if (n === asked.current) {
        setTree(v);
        setError("");
        if (notify) treeChanged(v);
      }
    } catch (e) {
      if (n === asked.current) setError(reason(e));
    }
  }, [backend, id]);
  useEffect(() => {
    if (!running) void refresh();
    return () => {
      asked.current++;
    };
  }, [refresh, running]);

  const act = async (action: string, token: string, paths: string[] | null, then: (v: chat.TreeView) => void) => {
    setBusy(true);
    setError("");
    try {
      const result = await backend.chat.Worktree(id, action, token, paths);
      then(result);
      if (action !== "preview") treeChanged(result);
    } catch (e) {
      setError(reason(e));
    } finally {
      setBusy(false);
    }
  };

  // Выбор — только среди путей последнего ответа: пропавший после Refresh путь
  // не остаётся выбранным невидимо.
  const offered = tree?.Paths;
  useEffect(() => {
    setSelected((prev) => {
      const next = new Set([...prev].filter((p) => offered?.includes(p)));
      return next.size === prev.size ? prev : next;
    });
  }, [offered]);

  const alert = error && (
    <p role="alert" className="error">
      {error}
    </p>
  );
  const skipped = (v: chat.TreeView | null) =>
    (v?.Skipped ?? []).length > 0 && (
      <p className="warning">Not copied: {(v?.Skipped ?? []).join(", ")} (links and other special files are not supported).</p>
    );
  if (!tree) return alert || null;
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
        <button type="button" disabled={busy} onClick={() => void act("retry", "", null, setTree)}>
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
        <button type="button" disabled={busy} onClick={() => void refresh(true)}>
          Check again
        </button>
        {tree.State === "preparing" && (
          <button type="button" disabled={busy} onClick={() => void act("retry", "", null, setTree)}>
            Finish preparing
          </button>
        )}
        {alert}
      </div>
    );
  }
  if (tree.State === "choose") {
    const paths = tree.Paths ?? [];
    return (
      <div role="dialog" aria-label="Chat copy" className="worktree-dialog">
        <p>
          This chat gets its own copy of {tree.Source} on a new branch from {tree.SourceBranch || "the commit"}{" "}
          {tree.Base.slice(0, 8)}. Nothing runs until the copy exists.
        </p>
        {paths.length > 0 ? (
          <fieldset>
            <legend>Copy local changes (the version on disk, not staged)</legend>
            {paths.map((p) => (
              <label key={p}>
                <input
                  type="checkbox"
                  checked={selected.has(p)}
                  onChange={(e) => setSelected(togglePath(selected, p, tree.Pairs, e.target.checked))}
                />
                {p}
                {tree.Pairs?.[p] && <span className="state"> — renamed with {tree.Pairs[p]}</span>}
              </label>
            ))}
          </fieldset>
        ) : (
          <p>The project has no local changes: the copy starts from HEAD.</p>
        )}
        {skipped(tree)}
        <div className="buttons">
          <button
            type="button"
            disabled={busy}
            onClick={() =>
              void act("create", tree.Token, [...selected], (v) => {
                setTree(v);
                setSelected(new Set());
              })
            }
          >
            {selected.size > 0 ? "Create the copy with the chosen changes" : "Create the copy from HEAD"}
          </button>
          <button type="button" disabled={busy} onClick={() => void refresh()}>
            Refresh
          </button>
        </div>
        {alert}
      </div>
    );
  }

  const conflict = transfer?.Reason ?? "";
  return (
    <div className="worktree-bar" role="status" aria-label="Chat copy">
      <span title={tree.Root}>
        Chat copy: {tree.Root} on {tree.Branch}
      </span>
      {tree.Reason && <p className="warning">{tree.Reason}</p>}
      <button
        type="button"
        disabled={busy || running}
        onClick={() => void act("preview", "", null, setTransfer)}
      >
        Review changes for the project
      </button>
      <button type="button" disabled={busy || running} onClick={() => setRemoving(true)}>
        Remove the copy
      </button>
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
                onClick={() =>
                  void act("apply", transfer.Token, null, (v) => {
                    setTree(v);
                    setTransfer(null);
                  })
                }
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
              onClick={() =>
                void act("remove", tree.Root, null, (v) => {
                  setTree(v);
                  setRemoving(false);
                })
              }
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
