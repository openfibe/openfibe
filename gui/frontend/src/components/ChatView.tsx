// Диалог активной вкладки: лента и поле ввода (задачи 4.5–4.7).
import type { SessionView } from "../chat/session";

export function ChatView({ view }: { view: SessionView }) {
  return <section aria-label="Chat" className="chat">{view.session.Title || "New chat"}</section>;
}
