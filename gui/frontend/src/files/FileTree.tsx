// Дерево файлов проекта (desktop-app «Просмотрщик файлов»): каталоги читаются
// по раскрытию; игнорируемое git — по переключателю; ссылка наружу видна, но не открывается.
import { useCallback, useEffect, useRef, useState } from "react";
import { useBackend } from "../api/backend";
import type { files } from "../api/models";

type Dirs = Record<string, files.Listing | { error: string }>;

const kind = (e: files.Entry) => e.Kind as string;

export function FileTree({ repo, onOpen }: { repo: string; onOpen: (path: string) => void }) {
  const backend = useBackend();
  const [ignored, setIgnored] = useState(false);
  const [open, setOpen] = useState<Set<string>>(() => new Set([""]));
  const [dirs, setDirs] = useState<Dirs>({});

  const read = useCallback(
    (dir: string) =>
      backend.files.List(repo, dir, ignored).then(
        (l) => setDirs((d) => ({ ...d, [dir]: l })),
        (err) => setDirs((d) => ({ ...d, [dir]: { error: String(err) } })),
      ),
    [backend, repo, ignored],
  );

  // Смена переключателя — открытые каталоги читаются заново (другой проект — новое дерево).
  const opened = useRef(open);
  opened.current = open;
  useEffect(() => {
    opened.current.forEach((dir) => void read(dir));
  }, [read]);

  const toggle = (dir: string) => {
    const next = new Set(open);
    if (next.has(dir)) next.delete(dir);
    else {
      next.add(dir);
      void read(dir);
    }
    setOpen(next);
  };

  const refresh = () => open.forEach((dir) => void read(dir));

  const rows = (dir: string, depth: number): React.ReactNode => {
    const l = dirs[dir];
    if (!l) return null;
    if ("error" in l)
      return (
        <li role="alert" className="notice error" style={{ paddingLeft: `${depth}em` }}>
          {l.error}
        </li>
      );
    return (
      <>
        {(l.Entries ?? []).map((e) => (
          <Row key={e.Path} e={e} depth={depth} open={open.has(e.Path)} onToggle={toggle} onOpen={onOpen}>
            {kind(e) === "dir" && open.has(e.Path) && rows(e.Path, depth + 1)}
          </Row>
        ))}
        {l.Omitted > 0 && (
          <li className="empty" style={{ paddingLeft: `${depth}em` }}>
            {l.Omitted} more not shown
          </li>
        )}
      </>
    );
  };

  return (
    <section className="file-tree" aria-label="Files">
      <header>
        <h2>Files</h2>
        <label>
          <input type="checkbox" checked={ignored} onChange={(e) => setIgnored(e.target.checked)} /> Show ignored
        </label>
        <button type="button" aria-label="Refresh files" onClick={refresh}>
          ↻
        </button>
      </header>
      <ul>{rows("", 0)}</ul>
    </section>
  );
}

function Row({
  e,
  depth,
  open,
  onToggle,
  onOpen,
  children,
}: {
  e: files.Entry;
  depth: number;
  open: boolean;
  onToggle: (dir: string) => void;
  onOpen: (path: string) => void;
  children: React.ReactNode;
}) {
  const k = kind(e);
  const cls = ["tree-row", k, e.Ignored ? "ignored" : ""].filter(Boolean).join(" ");
  const pad = { paddingLeft: `${depth}em` };
  if (k === "outside") {
    return (
      <li className={cls} style={pad} title={`Link outside the project: ${e.Target}`}>
        <span aria-disabled="true">{e.Name}</span> <span aria-hidden>↗</span>
      </li>
    );
  }
  const link = e.Target ? ` → ${e.Target}` : "";
  return (
    <li className={cls} title={e.Path + link}>
      <button type="button" style={pad} aria-expanded={k === "dir" ? open : undefined} onClick={() => (k === "dir" ? onToggle(e.Path) : onOpen(e.Path))}>
        {e.Name}
      </button>
      {k === "dir" && open && <ul>{children}</ul>}
    </li>
  );
}
