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

export function SidebarResizer({ width, max, onChange, onCancel }: SidebarResizerProps) {
  const drag = useRef<{ x: number; w: number; id: number; moved: boolean } | null>(null);
  const clamp = (w: number) => Math.min(Math.max(w, SIDEBAR_MIN), max);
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
      aria-orientation="vertical"
      aria-label="Resize sidebar"
      aria-valuenow={width}
      aria-valuemin={SIDEBAR_MIN}
      aria-valuemax={max}
      tabIndex={0}
      onPointerDown={(e) => {
        if (e.button !== 0) return;
        e.preventDefault();
        drag.current = { x: e.clientX, w: width, id: e.pointerId, moved: false };
        e.currentTarget.setPointerCapture?.(e.pointerId);
      }}
      onPointerMove={(e) => {
        const d = drag.current;
        if (d?.id !== e.pointerId) return;
        // Кнопку отпустили, а pointerup потерялся — перетаскивание прервано.
        if (e.buttons === 0) return cancel();
        if (!d.moved && Math.abs(e.clientX - d.x) < SLOP) return;
        d.moved = true;
        onChange(at(e.clientX), false);
      }}
      onPointerUp={(e) => {
        const d = drag.current;
        if (d?.id !== e.pointerId) return;
        if (!d.moved && Math.abs(e.clientX - d.x) < SLOP) return cancel();
        drag.current = null;
        onChange(clamp(d.w + e.clientX - d.x), true);
      }}
      onPointerCancel={cancel}
      onLostPointerCapture={cancel}
      onDoubleClick={() => onChange(clamp(SIDEBAR_DEFAULT), true)}
      onKeyDown={(e) => {
        const next = {
          ArrowLeft: width - STEP,
          ArrowRight: width + STEP,
          Home: SIDEBAR_MIN,
          End: max,
        }[e.key];
        if (next === undefined) return;
        e.preventDefault();
        onChange(clamp(next), true);
      }}
    />
  );
}
