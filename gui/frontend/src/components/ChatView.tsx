// Диалог активной вкладки: лента и поле ввода (задачи 4.5–4.7).
import { useEffect, useMemo, useState } from "react";
import { useBackend } from "../api/backend";
import type { chat } from "../api/models";
import type { SessionView } from "../chat/session";
import { ChatActionsContext, MessageActionsContext, type ChatActions, type MessageActions } from "../chat/actions";
import { lastTurn } from "../chat/tabs";
import { feedItems } from "../feed/items";
import { TaskBar, type PanelState } from "./TaskPanel";
import { SpecReview } from "./SpecReview";
import { Carry } from "./Carry";
import { Composer } from "./Composer";
import { Feed } from "./Feed";
import { RevertBar, RevertDialog } from "./RevertDialog";
import { WorktreeBar } from "./Worktree";
import type { OpenFile } from "./Markdown";
import type { OpenRun } from "../swarm/SwarmCard";

export function ChatView({
  taskPanel,
  view,
  onOpenFile,
  onOpenRun,
  onFork,
  onOpenSettings,
}: {
  taskPanel?: PanelState;
  view: SessionView;
  onOpenFile?: OpenFile;
  onOpenRun?: OpenRun;
  onFork?: (id: string) => void;
  onOpenSettings?: () => void;
}) {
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
  // Откат во время хода недоступен до остановки (session-rollback).
  const locked = lastTurn(view)?.State === "running" ? "Stop the turn to revert" : "";
  const [revertAt, setRevertAt] = useState<number | null>(null);
  const [forkError, setForkError] = useState("");
  const messageActions = useMemo<MessageActions>(
    () => ({
      locked,
      revert: (message) => setRevertAt(message),
      fork: (message) => {
        setForkError("");
        backend.chat.Fork(id, message).then(
          (x) => onFork?.(x.ID),
          (e) => setForkError(e instanceof Error ? e.message : String(e)),
        );
      },
    }),
    [backend, id, locked, onFork],
  );
  return (
    <section aria-label="Chat" className="chat">
      <ChatActionsContext.Provider value={actions}>
        <MessageActionsContext.Provider value={messageActions}>
          <Feed items={items} notices={view.notices} view={view} onOpenFile={onOpenFile} onOpenRun={onOpenRun} />
        </MessageActionsContext.Provider>
      </ChatActionsContext.Provider>
      {forkError && (
        <p role="alert" className="error">
          {forkError}
        </p>
      )}
      {revertAt !== null && <RevertDialog key={revertAt} view={view} message={revertAt} onClose={() => setRevertAt(null)} />}
      {/* Ключи соседей различны: одинаковый key у соседей оставлял в DOM старые копии плашки. */}
      <WorktreeBar key={`worktree:${id}`} view={view} />
      <RevertBar key={`revert-bar:${id}`} view={view} locked={locked} />
      {taskPanel && <TaskBar key={"task:" + id} panel={taskPanel} view={view} />}
      <SpecReview key={"spec:" + id} view={view} />
      <Carry key={"carry:" + id} view={view} />
      {view.cleanup?.Removed ? (
        <div className="worktree-bar">Copy removed. Start a new chat to continue.
          {view.session.Draft && <details><summary>Saved draft</summary><pre>{view.session.Draft}</pre></details>}
        </div>
      ) : <Composer key={`composer:${id}`} view={view} onOpenSettings={onOpenSettings} />}
    </section>
  );
}
