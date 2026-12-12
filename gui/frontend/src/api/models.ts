// Типы ядра для окна: сгенерированные модели и событие диалога, которого генератор
// не выводит (оно уходит в окно готовым JSON, см. gui/internal/app/forward.go).
import type * as chat from "../../bindings/github.com/openfibe/openfibe/internal/core/chat/models";
import type * as history from "../../bindings/github.com/openfibe/openfibe/internal/core/chat/history/models";
import type * as native from "../../bindings/github.com/openfibe/openfibe/internal/core/native/models";
import type * as run from "../../bindings/github.com/openfibe/openfibe/internal/core/run/models";
import type * as app from "../../bindings/github.com/openfibe/openfibe/gui/internal/app/models";

export type { app, chat, history, native, run };

export type ChatEventKind =
  | "session"
  | "turn"
  | "message"
  | "delta"
  | "pending"
  | "resolved"
  | "queue"
  | "deleted"
  | "context"
  | "compaction"
  | "agent"
  | "notice"
  | "revert"
  | "run"
  | "run_progress"
  | "error";

// ChatEvent — chat.Event в JSON; заполнено поле, соответствующее Kind.
// "error" — событие не удалось закодировать: окно перечитывает диалог.
export interface ChatEvent {
  SessionID: string;
  Seq: number;
  Kind: ChatEventKind;
  Session?: history.Session | null;
  Turn?: history.Turn | null;
  Message?: history.Message | null;
  Delta?: native.StreamEvent | null;
  Pending?: history.Pending | null;
  Resolved?: number;
  Queue?: chat.Queued[] | null;
  Context?: chat.ContextUse | null;
  Compaction?: history.Compaction | null;
  Notice?: string;
  Agent?: chat.AgentState | null;
  Revert?: history.Revert | null;
  Run?: history.Run | null;
  RunID?: number;
  RunEvent?: run.Event | null;
}
