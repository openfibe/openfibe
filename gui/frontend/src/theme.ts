// Тема окна (desktop-app «Оформление и клавиатура»): светлая, тёмная или как в системе;
// системная смена применяется сразу, без перезапуска. Выбор — в ui_state (экран настроек, 5.9).
export type ThemePref = "system" | "light" | "dark";

// THEME — ключ ui_state с выбором темы.
export const THEME = "theme";

export function parseTheme(raw: unknown): ThemePref {
  return raw === "light" || raw === "dark" ? raw : "system";
}

// applyTheme ставит тему на root и следит за системной; возвращает отписку.
export function applyTheme(pref: ThemePref, root: HTMLElement = document.documentElement): () => void {
  const mql = typeof window.matchMedia === "function" ? window.matchMedia("(prefers-color-scheme: dark)") : null;
  const set = () => {
    root.dataset.theme = pref === "system" ? (mql?.matches ? "dark" : "light") : pref;
  };
  set();
  if (pref !== "system" || !mql) return () => {};
  mql.addEventListener("change", set);
  return () => mql.removeEventListener("change", set);
}
