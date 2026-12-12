// Настройки окна в ui_state (спека app-settings «Поведение, вид и данные»): тема,
// размер шрифта, клавиша отправки, уведомления, редактор. Запись через savePref
// сразу доходит до подписчиков: экран настроек меняет вид без перезапуска.
import { useEffect, useState } from "react";
import { useBackend, type Backend } from "./api/backend";

// Ключи ui_state; EDITOR и NOTIFICATIONS — те же, что читает Go (filesapi.go, notify.go).
export const FONT_SIZE = "font_size";
export const SEND_KEY = "send_key";
export const EDITOR = "editor";
export const NOTIFICATIONS = "notifications";

export type SendKey = "enter" | "mod-enter";
export const parseSendKey = (raw: unknown): SendKey => (raw === "mod-enter" ? "mod-enter" : "enter");

// Размер шрифта окна, px: 11–20, по умолчанию 14.
export const FONT_SIZES = [11, 20];
export const DEFAULT_FONT_SIZE = 14;
export const parseFontSize = (raw: unknown): number =>
  typeof raw === "number" && Number.isInteger(raw) && raw >= FONT_SIZES[0] && raw <= FONT_SIZES[1] ? raw : DEFAULT_FONT_SIZE;

export const parseOn = (raw: unknown): boolean => raw !== false;
export const parseText = (raw: unknown): string => (typeof raw === "string" ? raw : "");

type Listener = (key: string, value: unknown) => void;
const listeners = new Set<Listener>();

// savePref пишет настройку и сообщает о ней подписчикам.
export async function savePref(backend: Backend, key: string, value: unknown): Promise<void> {
  await backend.app.SetUIState(key, value);
  listeners.forEach((fn) => fn(key, value));
}

// usePref — значение настройки key: из ui_state при монтировании и из savePref потом.
export function usePref<T>(key: string, parse: (raw: unknown) => T): T {
  const backend = useBackend();
  const [value, setValue] = useState<T>(() => parse(undefined));
  useEffect(() => {
    let live = true;
    let touched = false;
    const on: Listener = (k, v) => {
      if (k !== key) return;
      touched = true;
      setValue(parse(v));
    };
    listeners.add(on);
    backend.app.UIState(key).then(
      (raw) => live && !touched && setValue(parse(raw)),
      () => {},
    );
    return () => {
      live = false;
      listeners.delete(on);
    };
    // parse — чистая функция модуля
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [backend, key]);
  return value;
}
