// Панель истории (спека «Панель истории»): диалоги проекта, поиск по названию и
// тексту сообщений, открытие во вкладке, переименование, удаление.
import { CarryBadge } from "./CarryBadge";
import { useCallback, useEffect, useId, useRef, useState } from "react";
import { useBackend } from "../api/backend";
import type { history } from "../api/models";
import { useTreeChange } from "./Worktree";

export interface HistoryPanelProps {
  repo: string;
  tabs?: import("../chat/tabs").Tab[];
  // version — меняется, когда список мог измениться (новый диалог, закрытая вкладка,
  // новое название открытого диалога).
  version?: number | string;
  onOpen(id: string): void;
  onDeleted(id: string): void;
}

export function HistoryPanel({ repo, tabs, version, onOpen, onDeleted }: HistoryPanelProps) {
  const backend = useBackend();
  const removedHint = useId();
  const [query, setQuery] = useState("");
  const [items, setItems] = useState<history.Session[]>([]);
  const [renaming, setRenaming] = useState("");
  const [title, setTitle] = useState("");
  const [deleting, setDeleting] = useState("");
  const [error, setError] = useState("");

  // Запоздалый ответ поиска не должен затирать состояние после удаления копии.
  const requested = useRef(0);
  const load = useCallback(async () => {
    const n = ++requested.current;
    try {
      const result = await backend.chat.List(repo, query);
      if (n !== requested.current) return;
      setItems(result ?? []);
      setError("");
    } catch (err) {
      if (n === requested.current) setError(String(err));
    }
  }, [backend, repo, query]);

  useEffect(() => backend.subscribe(ev => {
    if (ev.Kind === "follow" || ev.Kind === "pending" || ev.Kind === "resolved" || ev.Kind === "run") void load();
  }), [backend, load]);

  useTreeChange((tree) => {
    if (tree.State === "removed") void load();
  });

  useEffect(() => {
    const t = setTimeout(() => void load(), query ? 200 : 0);
    return () => {
      clearTimeout(t);
      requested.current++;
    };
  }, [load, query, version]);

  const rename = async (id: string) => {
    setRenaming("");
    if (!title.trim()) return;
    try {
      await backend.chat.SetTitle(id, title.trim());
    } catch (err) {
      setError(String(err));
    }
    await load();
  };

  const remove = async (id: string) => {
    setDeleting("");
    try {
      await backend.chat.Delete(id);
      onDeleted(id);
    } catch (err) {
      setError(String(err));
    }
    await load();
  };

  return (
    <section aria-label="History" className="history">
      <input type="search" aria-label="Search chats" placeholder="Search chats" value={query} onChange={(e) => setQuery(e.target.value)} />
      <span hidden id={removedHint}>Worktree removed</span>
      <ul>
        {items.map((x) => {
          const live = tabs?.find(t => t.id === x.ID);
          return (
          <li key={x.ID}>
            {renaming === x.ID ? (
              <form
                onSubmit={(e) => {
                  e.preventDefault();
                  void rename(x.ID);
                }}
              >
                <input
                  aria-label="Chat title"
                  autoFocus
                  value={title}
                  onChange={(e) => setTitle(e.target.value)}
                  onBlur={() => setRenaming("")}
                  onKeyDown={(e) => e.key === "Escape" && setRenaming("")}
                />
              </form>
            ) : (
              <button
                type="button"
                className={x.CopyRemoved ? "history-item copy-removed" : "history-item"}
                title={x.CopyRemoved ? `${x.Title || "New chat"} — Worktree removed` : x.Title || "New chat"}
                aria-describedby={x.CopyRemoved ? removedHint : undefined}
                onClick={() => onOpen(x.ID)}
              >
                {x.CopyRemoved && (
                  <svg aria-hidden="true" viewBox="0 0 16 16" width="14" height="14">
                    <path d="M1.5 4a1 1 0 0 1 1-1H6l1.5 2h6a1 1 0 0 1 1 1v6a1 1 0 0 1-1 1h-11a1 1 0 0 1-1-1zM6 9h4" />
                  </svg>
                )}
                <span>{x.Title || "New chat"}</span>
                <CarryBadge progress={live?.view ? live.view.follow : x.Carry} waiting={live?.status === "waiting" || live?.view?.swarm.Runs?.some(run => run.State === "proposed")} />
              </button>
            )}
            {renaming !== x.ID && (
              <span className="history-actions">
                <button
                  type="button"
                  title="Rename"
                  aria-label={`Rename ${x.Title || "New chat"}`}
                  onClick={() => {
                    setTitle(x.Title);
                    setRenaming(x.ID);
                  }}
                >
                  <svg aria-hidden="true" viewBox="0 0 16 16" width="14" height="14">
                    <path d="m2 14 1-4 8.5-8.5 3 3L6 13zM10 3l3 3" />
                  </svg>
                </button>
                <button type="button" title="Delete" aria-label={`Delete ${x.Title || "New chat"}`} onClick={() => setDeleting(x.ID)}>
                  <svg aria-hidden="true" viewBox="0 0 16 16" width="14" height="14">
                    <path d="M2 4h12M6 4V2h4v2M3.5 4l.8 10h7.4l.8-10M6.5 7v4M9.5 7v4" />
                  </svg>
                </button>
              </span>
            )}
            {deleting === x.ID && (
              <span role="alertdialog" aria-label="Delete chat">
                Delete “{x.Title || "New chat"}” and its snapshots?
                <button type="button" onClick={() => void remove(x.ID)}>
                  Delete
                </button>
                <button type="button" autoFocus onClick={() => setDeleting("")}>
                  Cancel
                </button>
              </span>
            )}
          </li>
          );
        })}
      </ul>
      {items.length === 0 && <p>{query ? "No chats match." : "No chats yet."}</p>}
      {error && <p role="alert">{error}</p>}
    </section>
  );
}
