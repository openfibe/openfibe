// Мост к ядру: сгенерированные вызовы ChatAPI и событие диалогов.
import { Events } from "@wailsio/runtime";
import * as ChatAPI from "../../bindings/github.com/openfibe/openfibe/gui/internal/app/chatapi";
import type { ChatEvent } from "./models";

export { ChatAPI };

// EVENT_CHAT — имя события окна (app.EventChat в Go).
export const EVENT_CHAT = "fibe:chat";

// EVENT_OPEN_CHAT — открыть вкладку диалога (app.EventOpenChat: щелчок по уведомлению).
export const EVENT_OPEN_CHAT = "fibe:open-chat";

export function subscribeOpenChat(fn: (id: string) => void): () => void {
  return Events.On(EVENT_OPEN_CHAT, (e: { data: unknown }) => fn(String(e.data)));
}

// subscribeChat подписывает fn на события всех диалогов; возвращает отписку.
export function subscribeChat(fn: (ev: ChatEvent) => void): () => void {
  return Events.On(EVENT_CHAT, (e: { data: unknown }) => fn(e.data as ChatEvent));
}
