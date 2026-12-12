// Сочетания клавиш окна: ⌘ на macOS, Ctrl на других системах.
export type Shortcut =
  | { kind: "new" }
  | { kind: "close" }
  | { kind: "tab"; index: number } // 0…7; -1 — последняя
  | { kind: "next" }
  | { kind: "prev" }
  | { kind: "stop" }
  | { kind: "waiting" }
  | { kind: "quickOpen" };

export interface KeyLike {
  key: string;
  metaKey: boolean;
  ctrlKey: boolean;
  shiftKey: boolean;
  altKey: boolean;
}

export const isMac = () => /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);

// modKey — нажат ли модификатор окна: ⌘ на macOS, Ctrl на других системах, не оба.
export const modKey = (e: KeyLike, mac: boolean) => (mac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey);

// shortcut — что значит нажатие; null — не сочетание окна.
export function shortcut(e: KeyLike, mac: boolean): Shortcut | null {
  if (e.altKey) return null;
  // Ctrl+Tab листает вкладки на любой системе.
  if (e.ctrlKey && !e.metaKey && e.key === "Tab") return { kind: e.shiftKey ? "prev" : "next" };
  if (!modKey(e, mac)) return null;
  if (e.shiftKey) {
    if (e.key === "]" || e.key === "}") return { kind: "next" };
    if (e.key === "[" || e.key === "{") return { kind: "prev" };
    return null;
  }
  const key = e.key.toLowerCase();
  if (key === "t") return { kind: "new" };
  if (key === "w") return { kind: "close" };
  if (key === ".") return { kind: "stop" };
  if (key === "j") return { kind: "waiting" };
  if (key === "p") return { kind: "quickOpen" };
  if (/^[1-9]$/.test(key)) return { kind: "tab", index: key === "9" ? -1 : Number(key) - 1 };
  return null;
}

// focusWaiting переводит фокус в первую карточку, ждущую человека.
export function focusWaiting(root: ParentNode = document): boolean {
  const card = root.querySelector<HTMLElement>("[data-waiting]");
  const target = card?.querySelector<HTMLElement>("input, textarea, button:not([disabled])");
  if (!card || !target) return false;
  card.scrollIntoView?.({ block: "nearest" });
  target.focus();
  return true;
}
