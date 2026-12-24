import { useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode } from "react";
import { useBackend } from "../api/backend";
import { savePref, usePref } from "../prefs";
import { PanelResizer } from "./SidebarResizer";

function parseSize(raw: unknown) {
  return typeof raw === "number" && Number.isFinite(raw) && raw > 0 ? raw : null;
}

// Пределы окна влияют на показ, но не затирают размер, выбранный в большом окне.
function useDimension(key: string, preferred: number, min: number, max: number) {
  const backend = useBackend();
  const saved = usePref(key, parseSize);
  const [drag, setDrag] = useState<number | null>(null);
  const [error, setError] = useState("");
  const clamp = (n: number) => Math.round(Math.min(max, Math.max(min, n)));
  const size = clamp(drag ?? saved ?? preferred);
  const edge = {
    size, min, max, reset: clamp(preferred),
    onCancel: () => setDrag(null),
    onChange(n: number, commit: boolean) {
      const next = clamp(n);
      setDrag(next);
      if (!commit) return;
      setError("");
      void savePref(backend, key, next).catch(e => setError(String(e))).finally(() => {
        setDrag(current => current === next ? null : current);
      });
    },
  };
  return { edge, error };
}

interface Props {
  preview: boolean;
  agents: ReactNode;
  children: ReactNode;
}

export function RightPanel({ preview, agents, children }: Props) {
  const panel = useRef<HTMLDivElement>(null);
  const [space, setSpace] = useState({ width: 1000, height: 700 });
  useLayoutEffect(() => {
    const parent = panel.current!.parentElement!;
    const measure = () => {
      if (parent.clientWidth && parent.clientHeight)
        setSpace({ width: parent.clientWidth, height: parent.clientHeight });
    };
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(parent);
    return () => observer.disconnect();
  }, []);
  const maxWidth = Math.max(space.width - 340, Math.floor(space.width * 0.4));
  const maxHeight = Math.max(space.height - 260, Math.floor(space.height * 0.36));
  const width = useDimension("right_panel_width", Math.min(400, space.width * 0.36), Math.min(300, maxWidth), maxWidth);
  const height = useDimension("preview_height", space.height * 0.55, Math.min(120, maxHeight), maxHeight);
  const style = { width: width.edge.size, "--preview-height": height.edge.size + "px" } as CSSProperties;
  return (
    <>
      <PanelResizer {...width.edge} reverse label="Resize right panel" />
      <div ref={panel} className="right" style={style}>
        {children}
        {preview && agents && <PanelResizer {...height.edge} horizontal label="Resize preview" />}
        {agents}
        {(width.error || height.error) && <span role="alert">{width.error || height.error}</span>}
      </div>
    </>
  );
}
