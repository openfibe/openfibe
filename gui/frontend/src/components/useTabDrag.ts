import { useRef, type MouseEvent, type PointerEvent } from "react";

// В WebView обрабатываем указатель внутри ряда, без системного переноса данных.
export function useTabDrag(ids: string[], move?: (from: number, to: number) => void) {
  const drag = useRef<{ pointer: number; buttons: number; x: number; y: number; moved: boolean } | null>(null);
  const suppress = useRef(false);
  const target = useRef<HTMLElement | null>(null);
  const clear = () => {
    target.current?.removeAttribute("data-drop");
    target.current = null;
    drag.current = null;
  };
  const locate = (e: PointerEvent<HTMLButtonElement>) => {
    // Крестик закрытия тоже входит в область, куда можно перенести вкладку.
    const item = document.elementFromPoint(e.clientX, e.clientY)?.closest(".project, .tab");
    const row = e.currentTarget.closest(".project, .tab")?.parentElement;
    if (!row || item?.parentElement !== row) return null;
    return item.querySelector<HTMLElement>("[data-tab-index]");
  };
  return (id: string) => ({
    "data-tab-index": ids.indexOf(id),
    onPointerDown(e: PointerEvent<HTMLButtonElement>) {
      suppress.current = false;
      if (!move || ids.length < 2 || e.button !== 0 || drag.current) return;
      drag.current = { pointer: e.pointerId, buttons: e.buttons, x: e.clientX, y: e.clientY, moved: false };
      e.currentTarget.setPointerCapture?.(e.pointerId);
    },
    onPointerMove(e: PointerEvent<HTMLButtonElement>) {
      const d = drag.current;
      if (!d || d.pointer !== e.pointerId) return;
      // В WebKit маска может быть нулевой уже при нажатии.
      if (d.buttons && !e.buttons) return clear();
      if (!d.moved && Math.hypot(e.clientX - d.x, e.clientY - d.y) < 5) return;
      d.moved = true;
      target.current?.removeAttribute("data-drop");
      const hit = locate(e);
      target.current = hit;
      if (hit && hit !== e.currentTarget)
        hit.dataset.drop = Number(hit.dataset.tabIndex) > ids.indexOf(id) ? "after" : "before";
    },
    onPointerUp(e: PointerEvent<HTMLButtonElement>) {
      const d = drag.current;
      if (!d || d.pointer !== e.pointerId) return;
      suppress.current = d.moved;
      const hit = d.moved ? locate(e) : null;
      clear();
      const from = ids.indexOf(id);
      const to = Number(hit?.dataset.tabIndex);
      if (from >= 0 && to >= 0 && to < ids.length && from !== to) move?.(from, to);
    },
    onLostPointerCapture: clear,
    onPointerCancel: clear,
    onClickCapture(e: MouseEvent) {
      if (suppress.current && e.detail !== 0) {
        e.preventDefault();
        e.stopPropagation();
      }
      suppress.current = false;
    },
  });
}
