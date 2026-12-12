// Диф правки: число добавленных и удалённых строк и сами строки.
import type { chat } from "../api/models";

export function DiffStat({ file }: { file: chat.FileDiff }) {
  if (file.Binary) return <span className="diffstat">binary</span>;
  return (
    <span className="diffstat" aria-label={`${file.Added} added, ${file.Removed} removed`}>
      <span className="add">+{file.Added}</span> <span className="del">−{file.Removed}</span>
    </span>
  );
}

export function DiffView({ file }: { file: chat.FileDiff }) {
  // Заголовки git — только до первого @@: внутри куска «--- » и «+++ » — это содержимое.
  let inHunk = false;
  const lines = file.Patch.split("\n").filter((l) => {
    if (l.startsWith("diff --git")) inHunk = false;
    else if (l.startsWith("@@")) inHunk = true;
    return l !== "" && (inHunk || !/^(diff --git|index |--- |\+\+\+ |new file|deleted file|old mode|new mode|similarity|rename |Binary files)/.test(l));
  });
  return (
    <div className="diff">
      <div className="diff-head">
        <span className="diff-path">{file.Path}</span> <DiffStat file={file} />
      </div>
      {!file.Binary && (
        <pre>
          {lines.map((l, i) => (
            <div key={i} className={l.startsWith("+") ? "add" : l.startsWith("-") ? "del" : l.startsWith("@@") ? "hunk" : ""}>
              {l}
            </div>
          ))}
        </pre>
      )}
    </div>
  );
}
