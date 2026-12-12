// Диф правки: число добавленных и удалённых строк и сами строки — в одну колонку
// или рядом (desktop-app «Просмотр изменений»).
import type { chat } from "../api/models";
import { diffRows, type DiffCell } from "../feed/patch";

export type DiffLayout = "unified" | "split";

export function DiffStat({ file }: { file: chat.FileDiff }) {
  if (file.Binary) return <span className="diffstat">binary</span>;
  return (
    <span className="diffstat" aria-label={`${file.Added} added, ${file.Removed} removed`}>
      <span className="add">+{file.Added}</span> <span className="del">−{file.Removed}</span>
    </span>
  );
}

export function DiffView({ file, layout = "unified", head = true }: { file: chat.FileDiff; layout?: DiffLayout; head?: boolean }) {
  return (
    <div className="diff">
      {head && (
        <div className="diff-head">
          <span className="diff-path">{file.Path}</span> <DiffStat file={file} />
        </div>
      )}
      {file.Large ? <p className="notice">This diff is too large to show</p> : !file.Binary && (layout === "split" ? <SplitLines patch={file.Patch} /> : <UnifiedLines patch={file.Patch} />)}
    </div>
  );
}

function UnifiedLines({ patch }: { patch: string }) {
  // Заголовки git — только до первого @@: внутри куска «--- » и «+++ » — это содержимое.
  let inHunk = false;
  const lines = patch.split("\n").filter((l) => {
    if (l.startsWith("diff --git")) inHunk = false;
    else if (l.startsWith("@@")) inHunk = true;
    return l !== "" && (inHunk || !/^(diff --git|index |--- |\+\+\+ |new file|deleted file|old mode|new mode|similarity|rename |Binary files)/.test(l));
  });
  return (
    <pre>
      {lines.map((l, i) => (
        <div key={i} className={l.startsWith("+") ? "add" : l.startsWith("-") ? "del" : l.startsWith("@@") ? "hunk" : ""}>
          {l}
        </div>
      ))}
    </pre>
  );
}

function Cell({ c, side }: { c: DiffCell | null; side: "left" | "right" }) {
  return (
    <div className={`${side} ${c?.kind ?? "empty"}`}>
      <span className="n">{c?.n ?? ""}</span>
      {c && <span className="text">{c.text}</span>}
    </div>
  );
}

function SplitLines({ patch }: { patch: string }) {
  return (
    <div className="split">
      {diffRows(patch).map((r, i) =>
        r.kind === "line" ? (
          <div key={i} className="split-row">
            <Cell c={r.left} side="left" />
            <Cell c={r.right} side="right" />
          </div>
        ) : (
          <div key={i} className={r.kind === "hunk" ? "hunk" : "note"}>
            {r.text}
          </div>
        ),
      )}
    </div>
  );
}
