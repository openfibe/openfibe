// Индикатор контекста оркестратора (chat-sessions: «Заполнение контекста», desktop-app:
// «Индикатор контекста»). Доля — как ContextUse.Percent в ядре: целая часть.
import type { chat } from "../api/models";

export const SOON = 0.9; // доля порога, с которой показывается «скоро сжатие»

export interface ContextInfo {
  known: boolean;
  label: string;
  percent: number | null;
  mark: number | null; // порог сжатия, доля окна
  soon: boolean;
}

const fmt = (n: number) => n.toLocaleString("en-US");

export function contextInfo(u: chat.ContextUse): ContextInfo {
  if (!u || u.Used <= 0) return { known: false, label: "Context: unknown", percent: null, mark: null, soon: false };
  if (u.Window <= 0) return { known: true, label: `${fmt(u.Used)} tokens`, percent: null, mark: null, soon: false };
  const percent = Math.floor((u.Used * 100) / u.Window);
  return {
    known: true,
    label: `${fmt(u.Used)} of ${fmt(u.Window)} · ${percent}%`,
    percent,
    mark: u.Threshold > 0 ? u.Threshold / u.Window : null,
    soon: u.Threshold > 0 && u.Used >= u.Threshold * SOON,
  };
}

export { fmt as formatTokens };
