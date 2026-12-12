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
  const lines = file.Patch.split("\n").filter((l) => l !== "" && !/^(diff --git|index |--- |\+\+\+ |new file|deleted file|similarity|rename )/.test(l));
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
