// Панель истории (спека «Панель истории»): диалоги проекта, поиск по названию и
// тексту сообщений, открытие во вкладке, переименование, удаление.
import { useCallback, useEffect, useState } from "react";
import { useBackend } from "../api/backend";
import type { history } from "../api/models";

export interface HistoryPanelProps {
  repo: string;
  // version — меняется, когда список мог измениться (новый диалог, закрытая вкладка,
  // новое название открытого диалога).
  version?: number | string;
  onOpen(id: string): void;
  onDeleted(id: string): void;
}

export function HistoryPanel({ repo, version, onOpen, onDeleted }: HistoryPanelProps) {
  const backend = useBackend();
  const [query, setQuery] = useState("");
  const [items, setItems] = useState<history.Session[]>([]);
  const [renaming, setRenaming] = useState("");
  const [title, setTitle] = useState("");
  const [deleting, setDeleting] = useState("");
  const [error, setError] = useState("");

  const load = useCallback(async () => {
    try {
      setItems((await backend.chat.List(repo, query)) ?? []);
      setError("");
    } catch (err) {
      setError(String(err));
    }
  }, [backend, repo, query]);

  useEffect(() => {
    const t = setTimeout(() => void load(), query ? 200 : 0);
    return () => clearTimeout(t);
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
      <ul>
        {items.map((x) => (
          <li key={x.ID}>
            {renaming === x.ID ? (
              <form
                onSubmit={(e) => {
                  e.preventDefault();
                  void rename(x.ID);
                }}
              >
                <input aria-label="Chat title" autoFocus value={title} onChange={(e) => setTitle(e.target.value)} onKeyDown={(e) => e.key === "Escape" && setRenaming("")} />
              </form>
            ) : (
              <button type="button" className="history-item" onClick={() => onOpen(x.ID)}>
                {x.Title || "New chat"}
              </button>
            )}
            <button
              type="button"
              aria-label={`Rename ${x.Title || "New chat"}`}
              onClick={() => {
                setTitle(x.Title);
                setRenaming(x.ID);
              }}
            >
              Rename
            </button>
            <button type="button" aria-label={`Delete ${x.Title || "New chat"}`} onClick={() => setDeleting(x.ID)}>
              Delete
            </button>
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
        ))}
      </ul>
      {items.length === 0 && <p>{query ? "No chats match." : "No chats yet."}</p>}
      {error && <p role="alert">{error}</p>}
    </section>
  );
}
