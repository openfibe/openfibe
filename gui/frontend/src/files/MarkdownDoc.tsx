// Отрисованный документ Markdown в просмотрщике (desktop-app «Рендер Markdown»):
// картинки проекта приходят от Go, код подсвечивается, диаграммы рисуются; ошибка
// диаграммы — исходный текст и причина на её месте, остальной документ на месте.
import { useEffect, useMemo, useRef, type MouseEvent } from "react";
import { useBackend } from "../api/backend";
import { renderDiagram } from "./diagrams";
import { renderDocument } from "./docmd";

export function MarkdownDoc({
  repo,
  path,
  text,
  onOpenFile,
}: {
  repo: string;
  path: string;
  text: string;
  onOpenFile?: (path: string, line?: number) => void;
}) {
  const backend = useBackend();
  const html = useMemo(() => renderDocument(text, path), [text, path]);
  const box = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const root = box.current;
    if (!root) return;
    let live = true;
    const dark = document.documentElement.dataset.theme === "dark";

    for (const img of root.querySelectorAll<HTMLImageElement>("img[data-src]")) {
      backend.files.Image(repo, img.dataset.src ?? "").then(
        (d) => {
          if (live && d.Data) img.src = `data:${d.Mime};base64,${d.Data}`;
        },
        (err) => {
          if (!live) return;
          const note = document.createElement("span");
          note.className = "notice error";
          note.textContent = `${img.alt}: ${String(err)}`;
          img.replaceWith(note);
        },
      );
    }

    const code = [...root.querySelectorAll<HTMLElement>("pre > code[class*='language-']")];
    if (code.length > 0) {
      void import("./highlight").then(({ highlight, langFor }) => {
        for (const c of code) {
          const lang = /language-(\S+)/.exec(c.className)?.[1] ?? "";
          void highlight(c.textContent ?? "", langFor(`x.${lang}`) || lang).then((out) => {
            if (!live || !out || !c.parentElement) return;
            const tmp = document.createElement("div");
            tmp.innerHTML = out;
            if (tmp.firstElementChild) c.parentElement.replaceWith(tmp.firstElementChild);
          });
        }
      });
    }

    for (const pre of root.querySelectorAll<HTMLElement>("pre[data-diagram]")) {
      const kind = pre.dataset.diagram ?? "";
      renderDiagram(kind, pre.textContent ?? "", dark, (s, d) => backend.diagrams.D2(s, d)).then(
        (svg) => {
          if (!live) return;
          const fig = document.createElement("div");
          fig.className = "diagram";
          fig.dataset.diagram = kind;
          fig.innerHTML = svg;
          pre.replaceWith(fig);
        },
        (err) => {
          if (!live) return;
          const note = document.createElement("p");
          note.className = "notice error diagram-error";
          note.textContent = `Cannot draw the ${kind} diagram: ${err instanceof Error ? err.message : String(err)}`;
          pre.after(note);
        },
      );
    }
    return () => {
      live = false;
    };
  }, [html, repo, backend]);

  const click = (e: MouseEvent<HTMLDivElement>) => {
    const a = (e.target as Element).closest("a");
    if (!a) return;
    e.preventDefault();
    const file = a.getAttribute("data-file");
    const external = a.getAttribute("data-external");
    const anchor = a.getAttribute("data-anchor");
    if (file) onOpenFile?.(file, Number(a.getAttribute("data-line")) || undefined);
    else if (external) void backend.dialogs.OpenURL(external);
    else if (anchor) box.current?.querySelector(`#${CSS.escape(anchor)}`)?.scrollIntoView?.({ block: "start" });
  };

  return <div className="markdown doc" ref={box} onClick={click} dangerouslySetInnerHTML={{ __html: html }} />;
}
