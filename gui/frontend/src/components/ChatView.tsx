// Диалог активной вкладки: лента и поле ввода (задачи 4.5–4.7).
import { useEffect, useMemo, useState } from "react";
import { useBackend } from "../api/backend";
import type { chat } from "../api/models";
import type { SessionView } from "../chat/session";
import { ChatActionsContext, type ChatActions } from "../chat/actions";
import { feedItems } from "../feed/items";
import { Composer } from "./Composer";
import { Feed } from "./Feed";
import type { OpenFile } from "./Markdown";

export function ChatView({ view, onOpenFile }: { view: SessionView; onOpenFile?: OpenFile }) {
  const backend = useBackend();
  const id = view.session.ID;
  const [diffs, setDiffs] = useState<Map<string, chat.ActionDiff>>(new Map());
  // Дифы перечитываются, когда в диалоге появляются новые сообщения: правка
  // записывается до результата инструмента.
  const count = view.messages.length;
  useEffect(() => {
    let live = true;
    void backend.chat
      .ActionDiffs(id)
      .then((list) => live && setDiffs(new Map((list ?? []).filter((d) => d.ToolID).map((d) => [d.ToolID, d]))))
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [backend, id, count]);
  const items = useMemo(() => feedItems(view, diffs), [view, diffs]);
  const actions = useMemo<ChatActions>(
    () => ({
      answer: (card, answers) => backend.chat.Answer(id, card, answers),
      decline: (card) => backend.chat.Reject(id, card),
      decide: (card, d) => backend.chat.Decide(id, card, d),
    }),
    [backend, id],
  );
  return (
    <section aria-label="Chat" className="chat">
      <ChatActionsContext.Provider value={actions}>
        <Feed items={items} notices={view.notices} onOpenFile={onOpenFile} />
      </ChatActionsContext.Provider>
      <Composer key={id} view={view} />
    </section>
  );
}
