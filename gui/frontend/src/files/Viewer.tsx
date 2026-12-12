// Просмотрщик файла проекта (desktop-app «Просмотрщик файлов»): только чтение,
// подсветка, номера строк, переход к строке, поиск в файле, внешний редактор.
// Открытый файл опрашивается раз в секунду, пока окно видно (design §10):
// изменение на диске показывается само, прокрутка остаётся на месте.
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { useBackend } from "../api/backend";
import type { files } from "../api/models";
import { isMac, modKey } from "../shortcuts";
import { MarkdownDoc } from "./MarkdownDoc";

// OpenAt — что открыть: путь и строка; nonce меняется при каждом открытии,
// чтобы повторная ссылка на ту же строку снова к ней вела.
export interface OpenAt {
  path: string;
  line?: number;
  nonce: number;
}

// POLL — как часто сверяется версия открытого файла.
export const POLL = 1000;

// toRel — путь от корня проекта: абсолютный внутри проекта укорачивается.
export function toRel(repo: string, path: string): string {
  if (path.startsWith(repo + "/")) return path.slice(repo.length + 1);
  return path.replace(/^(\.\/)+/, "");
}

export function formatSize(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KiB`;
  return `${(n / 1024 / 1024).toFixed(1)} MiB`;
}

const MAX_VIEW = 5 * 1024 * 1024;

interface Loaded {
  content: files.Content;
  html: string | null;
}

async function load(read: () => Promise<files.Content>, path: string): Promise<Loaded> {
  const content = await read();
  // Подсветка грузится при первом открытом файле: shiki велик для главного чанка.
  const html = content.Binary
    ? null
    : await import("./highlight").then(({ highlight, langFor }) => highlight(content.Text, langFor(path))).catch(() => null);
  return { content, html };
}

// isMarkdown — файл показывается отрисованным документом.
export const isMarkdown = (path: string) => /\.(md|markdown|mdown|mkd)$/i.test(path);

export function Viewer({
  repo,
  at,
  onClose,
  onOpenFile,
}: {
  repo: string;
  at: OpenAt;
  onClose: () => void;
  onOpenFile?: (path: string, line?: number) => void;
}) {
  const backend = useBackend();
  const rel = toRel(repo, at.path);
  const [source, setSource] = useState(false);
  const rendered = isMarkdown(rel) && !source;
  const [doc, setDoc] = useState<Loaded | null>(null);
  const [error, setError] = useState(""); // чтение файла: опрос его сбрасывает
  const [editorError, setEditorError] = useState(""); // внешний редактор: до следующей попытки
  const [line, setLine] = useState(0);
  const [goTo, setGoTo] = useState("");
  const [query, setQuery] = useState("");
  const [hit, setHit] = useState(0);
  const box = useRef<HTMLDivElement>(null);
  const code = useRef<HTMLDivElement>(null);
  const findField = useRef<HTMLInputElement>(null);
  const goField = useRef<HTMLInputElement>(null);
  const version = useRef("");

  // Открытие файла; повторная ссылка (новый nonce) ведёт к строке без перечитывания.
  useEffect(() => {
    let live = true;
    setDoc(null);
    setError("");
    version.current = "";
    load(() => backend.files.Read(repo, rel), rel).then(
      (d) => {
        if (!live) return;
        version.current = d.content.Version;
        setDoc(d);
      },
      (err) => live && setError(String(err)),
    );
    return () => {
      live = false;
    };
  }, [backend, repo, rel]);

  // Ссылка на строку документа открывает его исходный текст: метка строки — там.
  useEffect(() => {
    setLine(at.line ?? 0);
    setSource(Boolean(at.line));
  }, [at.nonce, at.line]);

  // Опрос версии: изменился — перечитать, сохранив прокрутку.
  useEffect(() => {
    let busy = false;
    const tick = async () => {
      if (busy || !version.current || document.visibilityState === "hidden") return;
      busy = true;
      try {
        const v = await backend.files.Version(repo, rel);
        if (v !== version.current) {
          // Прокрутка остаётся сама: контейнер тот же, меняется только текст.
          const d = await load(() => backend.files.Read(repo, rel), rel);
          version.current = d.content.Version;
          setDoc(d);
        }
        setError("");
      } catch (err) {
        setError(String(err));
      } finally {
        busy = false;
      }
    };
    const id = setInterval(() => void tick(), POLL);
    return () => clearInterval(id);
  }, [backend, repo, rel]);

  const lines = useMemo(() => {
    if (!doc || doc.content.Binary) return [];
    const t = doc.content.Text;
    return (t.endsWith("\n") ? t.slice(0, -1) : t).split("\n");
  }, [doc]);

  const matches = useMemo(() => {
    const q = query.toLowerCase();
    if (!q) return [];
    const out: number[] = [];
    lines.forEach((l, i) => {
      if (l.toLowerCase().includes(q)) out.push(i + 1);
    });
    return out;
  }, [lines, query]);

  const clamp = (n: number) => Math.min(Math.max(1, n), Math.max(1, lines.length));

  // Строка-метка и прокрутка к ней: при открытии и переходе, но не при обновлении с диска.
  const ready = doc !== null;
  useLayoutEffect(() => {
    if (!line || !box.current || !code.current) return;
    const lh = lineHeight(code.current);
    box.current.scrollTop = Math.max(0, (clamp(line) - 1) * lh - box.current.clientHeight / 3);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [line, at.nonce, ready]);

  const step = (dir: 1 | -1) => {
    if (matches.length === 0) return;
    const next = (hit + dir + matches.length) % matches.length;
    setHit(next);
    setLine(matches[next]);
  };

  const onFind = (q: string) => {
    setQuery(q);
    setHit(0);
    const lower = q.toLowerCase();
    const first = lower ? lines.findIndex((l) => l.toLowerCase().includes(lower)) : -1;
    if (first >= 0) setLine(first + 1);
  };

  const onKey = (e: React.KeyboardEvent) => {
    if (!modKey(e, isMac()) || e.altKey || e.shiftKey) return;
    const k = e.key.toLowerCase();
    if (k === "f") findField.current?.focus();
    else if (k === "l") goField.current?.focus();
    else return;
    e.preventDefault();
  };

  const openEditor = () => {
    backend.files.OpenInEditor(repo, rel).then(
      () => setEditorError(""),
      (err) => setEditorError(String(err)),
    );
  };

  const c = doc?.content;
  return (
    <section className="viewer" aria-label={`File ${rel}`} onKeyDown={onKey}>
      <header className="viewer-head">
        <span className="viewer-path" title={rel}>
          {rel}
        </span>
        {c && !c.Binary && isMarkdown(rel) && (
          <span className="segmented">
            <button type="button" aria-pressed={!source} onClick={() => setSource(false)}>
              Rendered
            </button>
            <button type="button" aria-pressed={source} onClick={() => setSource(true)}>
              Source
            </button>
          </span>
        )}
        {c && !c.Binary && !rendered && (
          <>
            <input
              ref={findField}
              aria-label="Find in file"
              placeholder="Find"
              value={query}
              onChange={(e) => onFind(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter") step(e.shiftKey ? -1 : 1);
              }}
            />
            {query && <span className="viewer-count">{matches.length ? `${hit + 1} of ${matches.length}` : "No results"}</span>}
            <input
              ref={goField}
              aria-label="Go to line"
              placeholder="Line"
              inputMode="numeric"
              value={goTo}
              onChange={(e) => setGoTo(e.target.value.replace(/\D/g, ""))}
              onKeyDown={(e) => {
                if (e.key === "Enter" && goTo) setLine(Number(goTo));
              }}
            />
          </>
        )}
        <button type="button" onClick={openEditor}>
          Open in editor
        </button>
        <button type="button" aria-label="Close file" onClick={onClose}>
          ×
        </button>
      </header>
      {[error, editorError].filter(Boolean).map((e) => (
        <p key={e} role="alert" className="notice error">
          {e}
        </p>
      ))}
      {c?.Truncated && (
        <p className="notice">
          Showing the first {formatSize(MAX_VIEW)} of {formatSize(c.Size)}
        </p>
      )}
      <div className="viewer-scroll" data-testid="viewer-scroll" ref={box} tabIndex={-1}>
        {c?.Binary && <p className="empty">Binary file, {formatSize(c.Size)}</p>}
        {c && !c.Binary && rendered && <MarkdownDoc repo={repo} path={rel} text={c.Text} onOpenFile={onOpenFile} />}
        {c && !c.Binary && !rendered && (
          <div className="viewer-body">
            <pre className="gutter" aria-label="Line numbers">
              {lines.map((_, i) => i + 1).join("\n")}
            </pre>
            <div className="code" ref={code}>
              {line > 0 && <div className="current-line" data-line={clamp(line)} style={{ top: `calc(${clamp(line) - 1} * var(--code-line))` }} />}
              {doc.html ? <div dangerouslySetInnerHTML={{ __html: doc.html }} /> : <pre className="plain">{c.Text}</pre>}
            </div>
          </div>
        )}
      </div>
    </section>
  );
}

// lineHeight — высота строки кода в пикселях (в тестах без раскладки — 18).
function lineHeight(el: HTMLElement): number {
  const v = parseFloat(getComputedStyle(el).lineHeight);
  return Number.isFinite(v) && v > 0 ? v : 18;
}
