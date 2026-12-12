// Поиск по проекту (desktop-app «Просмотрщик файлов»): по содержимому — git grep
// в ядре; по имени (⌘P) — по тому же списку файлов, что подсказка «@» (решение 71).
import { useEffect, useRef, useState } from "react";
import { useBackend } from "../api/backend";
import type { files } from "../api/models";
import { rankFiles } from "../chat/suggest";

export function SearchPanel({ repo, onOpen }: { repo: string; onOpen: (path: string, line: number) => void }) {
  const backend = useBackend();
  const [query, setQuery] = useState("");
  const [matchCase, setMatchCase] = useState(false);
  const [found, setFound] = useState<files.Matches | null>(null);
  const [error, setError] = useState("");

  const search = () => {
    if (!query.trim()) return;
    backend.files.Grep(repo, query, matchCase).then(
      (m) => {
        setFound(m);
        setError("");
      },
      (err) => setError(String(err)),
    );
  };

  const groups = new Map<string, files.Match[]>();
  for (const m of found?.Matches ?? []) groups.set(m.Path, [...(groups.get(m.Path) ?? []), m]);

  return (
    <section className="search-panel" aria-label="Search">
      <input
        aria-label="Search in files"
        placeholder="Search in files"
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter") search();
        }}
      />
      <label>
        <input type="checkbox" checked={matchCase} onChange={(e) => setMatchCase(e.target.checked)} /> Match case
      </label>
      {error && (
        <p role="alert" className="notice error">
          {error}
        </p>
      )}
      {found && groups.size === 0 && <p className="empty">No matches</p>}
      {found?.Truncated && <p className="notice">Showing the first {found.Matches?.length ?? 0} matches</p>}
      {[...groups].map(([path, ms]) => (
        <div key={path} className="search-file">
          <h3>{path}</h3>
          {ms.map((m) => (
            <button key={m.Line} type="button" className="search-hit" onClick={() => onOpen(m.Path, m.Line)}>
              <span className="line-no">{m.Line}</span> {m.Text}
            </button>
          ))}
        </div>
      ))}
    </section>
  );
}

export function QuickOpen({ repo, onOpen, onClose }: { repo: string; onOpen: (path: string) => void; onClose: () => void }) {
  const backend = useBackend();
  const [all, setAll] = useState<string[]>([]);
  const [query, setQuery] = useState("");
  const [at, setAt] = useState(0);
  const input = useRef<HTMLInputElement>(null);

  useEffect(() => {
    input.current?.focus();
    let live = true;
    backend.chat.Files(repo).then(
      (list) => live && setAll(list ?? []),
      () => {},
    );
    return () => {
      live = false;
    };
  }, [backend, repo]);

  const list = query ? rankFiles(all, query) : [];
  const pick = (path: string | undefined) => {
    if (!path) return;
    onOpen(path);
    onClose();
  };

  return (
    <div className="quick-open" role="dialog" aria-label="Open file">
      <input
        ref={input}
        aria-label="Open file by name"
        placeholder="File name"
        value={query}
        onChange={(e) => {
          setQuery(e.target.value);
          setAt(0);
        }}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown") setAt(Math.min(at + 1, list.length - 1));
          else if (e.key === "ArrowUp") setAt(Math.max(at - 1, 0));
          else if (e.key === "Enter") pick(list[at]);
          else if (e.key === "Escape") onClose();
          else return;
          e.preventDefault();
        }}
      />
      <ul role="listbox" aria-label="Files">
        {list.map((p, i) => (
          <li key={p} role="option" aria-selected={i === at} onClick={() => pick(p)}>
            {p}
          </li>
        ))}
      </ul>
    </div>
  );
}
