// Диф одного файла из списка изменений: в одну колонку или рядом; выбор вида
// запоминается в ui_state.
import { useEffect, useState } from "react";
import { useBackend } from "../api/backend";
import type { chat } from "../api/models";
import { DiffStat, DiffView, type DiffLayout } from "../components/DiffView";

// DIFF_LAYOUT — ключ ui_state с выбранным видом дифа.
export const DIFF_LAYOUT = "diff_layout";

export function DiffPane({ file, onOpenFile, onClose }: { file: chat.FileDiff; onOpenFile: (path: string) => void; onClose: () => void }) {
  const backend = useBackend();
  const [layout, setLayout] = useState<DiffLayout>("unified");
  useEffect(() => {
    let live = true;
    backend.app.UIState(DIFF_LAYOUT).then(
      (v) => live && (v === "split" || v === "unified") && setLayout(v),
      () => {},
    );
    return () => {
      live = false;
    };
  }, [backend]);
  const choose = (v: DiffLayout) => {
    setLayout(v);
    void backend.app.SetUIState(DIFF_LAYOUT, v).catch(() => {});
  };
  const deleted = /\ndeleted file mode /.test(file.Patch);
  return (
    <section className="diff-pane" aria-label={`Diff of ${file.Path}`}>
      <header className="viewer-head">
        <span className="viewer-path" title={file.Path}>
          {file.Path}
        </span>
        <DiffStat file={file} />
        <span className="segmented">
          {(["unified", "split"] as const).map((v) => (
            <button key={v} type="button" aria-pressed={layout === v} onClick={() => choose(v)}>
              {v === "unified" ? "Unified" : "Side by side"}
            </button>
          ))}
        </span>
        {!deleted && (
          <button type="button" onClick={() => onOpenFile(file.Path)}>
            Open file
          </button>
        )}
        <button type="button" aria-label="Close diff" onClick={onClose}>
          ×
        </button>
      </header>
      <div className="viewer-scroll">
        <DiffView file={file} layout={layout} head={false} />
      </div>
    </section>
  );
}
