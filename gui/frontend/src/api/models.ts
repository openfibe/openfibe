// Типы ядра для окна: сгенерированные модели и событие диалога, которого генератор
// не выводит (оно уходит в окно готовым JSON, см. gui/internal/app/forward.go).
import type * as chat from "../../bindings/github.com/openfibe/openfibe/internal/core/chat/models";
import type * as codex from "../../bindings/github.com/openfibe/openfibe/internal/core/codex/models";
import type * as history from "../../bindings/github.com/openfibe/openfibe/internal/core/chat/history/models";
import type * as native from "../../bindings/github.com/openfibe/openfibe/internal/core/native/models";
import type * as run from "../../bindings/github.com/openfibe/openfibe/internal/core/run/models";
import type * as files from "../../bindings/github.com/openfibe/openfibe/internal/core/files/models";
import type * as gitx from "../../bindings/github.com/openfibe/openfibe/internal/core/gitx/models";
import type * as runs from "../../bindings/github.com/openfibe/openfibe/internal/core/runs/models";
import type * as app from "../../bindings/github.com/openfibe/openfibe/gui/internal/app/models";
import type * as config from "../../bindings/github.com/openfibe/openfibe/internal/core/config/models";
import type * as stand from "../../bindings/github.com/openfibe/openfibe/internal/core/stand/models";

export type { app, chat, codex, config, files, gitx, history, native, run, runs, stand };

export type ChatEventKind =
  | "local"
  | "follow"
  | "cleanup"
  | "task"
  | "session"
  | "turn"
  | "message"
  | "delta"
  | "pending"
  | "resolved"
  | "queue"
  | "deleted"
  | "context"
  | "usage"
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
  Local?: history.LocalAttempt;
  Follow?: history.Follow;
  Cleanup?: history.Cleanup;
  Session?: history.Session | null;
  Turn?: history.Turn | null;
  Message?: history.Message | null;
  Delta?: native.StreamEvent | null;
  Partial?: native.StreamEvent[];
  Pending?: history.Pending | null;
  Resolved?: number;
  Queue?: chat.Queued[] | null;
  Context?: chat.ContextUse | null;
  Compaction?: history.Compaction | null;
  Usage?: chat.Usage | null;
  Accounting?: chat.Accounting | null;
  Notice?: string;
  Agent?: chat.AgentState | null;
  Revert?: history.Revert | null;
  Run?: history.Run | null;
  // Proposal — данные карточки прогона с предложенным набором; у события прогона без
  // него запись SwarmState.Proposals убирается.
  Proposal?: chat.SwarmProposal | null;
  RunID?: number;
  RunEvent?: run.Event | null;
}

// Содержимое карточек history.Pending (chat.QuestionCard, CommandCard, SwarmCard
// с тегами json): генератор их не выводит — в сигнатурах методов их нет.
export interface QuestionOption {
  label: string;
  description?: string;
  recommended?: boolean;
}

export interface Question {
  question: string;
  kind: "single" | "multi" | "text";
  options?: QuestionOption[];
}

export interface QuestionPayload {
  tool_use_id: string;
  questions: Question[];
}

export interface CommandPayload {
  tool_use_id: string;
  command: string;
  secrets: string[] | null;
}

// FetchPayload — карточка чтения страницы по адресу, составленному моделью (chat-web).
export interface FetchPayload {
  tool_use_id: string;
  url: string;
  site: string;
}

export interface SwarmPayload {
  tool_use_id: string;
  run: number;
}
