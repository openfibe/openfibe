// Отрисованный Markdown: щелчок по ссылке на файл открывает просмотрщик, по
// внешней — браузер через Go (адрес виден в подсказке до щелчка).
import { useMemo, type MouseEvent } from "react";
import { useBackend } from "../api/backend";
import { renderMarkdown } from "../feed/markdown";

export interface OpenFile {
  (path: string, line?: number): void;
}

export function Markdown({ text, onOpenFile, breaks = false }: { text: string; onOpenFile?: OpenFile; breaks?: boolean }) {
  const backend = useBackend();
  const html = useMemo(() => renderMarkdown(text, breaks), [text, breaks]);
  const click = (e: MouseEvent<HTMLDivElement>) => {
    const a = (e.target as HTMLElement).closest("a");
    if (!a) return;
    e.preventDefault();
    const file = a.getAttribute("data-file");
    const external = a.getAttribute("data-external");
    if (file) onOpenFile?.(file, Number(a.getAttribute("data-line")) || undefined);
    else if (external) void backend.dialogs.OpenURL(external);
  };
  return <div className="markdown" onClick={click} dangerouslySetInnerHTML={{ __html: html }} />;
}
