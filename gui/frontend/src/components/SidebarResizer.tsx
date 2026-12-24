// Край левой панели (спека desktop-app «Левая панель»): тянется мышью, стрелки
// меняют ширину на 16 px, Home и End — к пределам, двойной щелчок — сброс.
import { useRef } from "react";

export const SIDEBAR_WIDTH = "sidebar_width";
export const SIDEBAR_DEFAULT = 240;
export const SIDEBAR_MIN = 180;
export const SIDEBAR_MAX = 600;
const STEP = 16;
// SLOP — сдвиг меньше него от точки нажатия считается щелчком, не перетаскиванием.
const SLOP = 3;

// maxWidth — наибольшая ширина в окне win: 600 и не шире половины окна, но
// нижний предел главнее.
export function maxWidth(win: number): number {
  return Math.max(SIDEBAR_MIN, Math.min(SIDEBAR_MAX, Math.floor(win / 2)));
}

// clampWidth прижимает ширину w к пределам окна win; негодная — умолчание.
export function clampWidth(w: unknown, win: number): number {
  const n = typeof w === "number" && Number.isFinite(w) ? w : SIDEBAR_DEFAULT;
  return Math.round(Math.min(Math.max(n, SIDEBAR_MIN), maxWidth(win)));
}

export interface SidebarResizerProps {
  width: number;
  max: number;
  // onChange получает новую ширину; commit — изменение окончено и его пора сохранить.
  onChange(width: number, commit: boolean): void;
  // onCancel — перетаскивание кончилось без изменения: щелчок без сдвига или
  // прерванное; показ возвращается к ширине до него, ничего не сохраняется.
  onCancel(): void;
}

export function SidebarResizer({ width, ...props }: SidebarResizerProps) {
  return <PanelResizer {...props} size={width} min={SIDEBAR_MIN} reset={SIDEBAR_DEFAULT} label="Resize sidebar" />;
}

type PanelResizerProps = Omit<SidebarResizerProps, "width"> & {
  size: number;
  min: number;
  reset: number;
  label: string;
  horizontal?: boolean;
  reverse?: boolean;
};

export function PanelResizer({ size, min, max, reset, label, horizontal, reverse, onChange, onCancel }: PanelResizerProps) {
  const sign = reverse ? -1 : 1;
  const position = (e: React.PointerEvent) => sign * (horizontal ? e.clientY : e.clientX);
  const drag = useRef<{ x: number; w: number; id: number; buttons: number; moved: boolean } | null>(null);
  const clamp = (w: number) => Math.min(Math.max(w, min), max);
  const at = (x: number) => clamp(drag.current!.w + x - drag.current!.x);
  const cancel = () => {
    if (!drag.current) return;
    drag.current = null;
    onCancel();
  };
  return (
    <div
      className="sidebar-resizer"
      role="separator"
      aria-orientation={horizontal ? "horizontal" : "vertical"}
      aria-label={label}
      aria-valuenow={size}
      aria-valuemin={min}
      aria-valuemax={max}
      tabIndex={0}
      onPointerDown={(e) => {
        if (e.button !== 0 || drag.current) return;
        e.preventDefault();
        drag.current = { x: position(e), w: size, id: e.pointerId, buttons: e.buttons, moved: false };
        e.currentTarget.setPointerCapture?.(e.pointerId);
      }}
      onPointerMove={(e) => {
        const d = drag.current;
        if (d?.id !== e.pointerId) return;
        // Кнопку отпустили, а pointerup потерялся — перетаскивание прервано.
        if (d.buttons && !e.buttons) return cancel();
        if (!d.moved && Math.abs(position(e) - d.x) < SLOP) return;
        d.moved = true;
        onChange(at(position(e)), false);
      }}
      onPointerUp={(e) => {
        const d = drag.current;
        if (d?.id !== e.pointerId) return;
        if (!d.moved && Math.abs(position(e) - d.x) < SLOP) return cancel();
        drag.current = null;
        onChange(clamp(d.w + position(e) - d.x), true);
      }}
      onPointerCancel={cancel}
      onLostPointerCapture={cancel}
      onDoubleClick={() => onChange(clamp(reset), true)}
      onKeyDown={(e) => {
        const next = {
          [horizontal ? "ArrowUp" : "ArrowLeft"]: size - sign * STEP,
          [horizontal ? "ArrowDown" : "ArrowRight"]: size + sign * STEP,
          Home: min,
          End: max,
        }[e.key];
        if (next === undefined) return;
        e.preventDefault();
        onChange(clamp(next), true);
      }}
    />
  );
}
