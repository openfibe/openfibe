// Действия активного диалога для карточек ленты.
import { createContext, useContext } from "react";
import type { chat } from "../api/models";

export interface ChatActions {
  answer(card: number, answers: chat.Answer[]): Promise<void>;
  decline(card: number): Promise<void>;
  decide(card: number, d: chat.Decision): Promise<void>;
}

const none = async () => {
  throw new Error("no chat");
};

export const ChatActionsContext = createContext<ChatActions>({ answer: none, decline: none, decide: none });

export function useChatActions(): ChatActions {
  return useContext(ChatActionsContext);
}

// Действия у своего сообщения в ленте: откат к состоянию перед ним и ответвление.
export interface MessageActions {
  revert(message: number): void;
  fork(message: number): void;
  locked: string; // почему откат сейчас недоступен; "" — доступен
}

export const MessageActionsContext = createContext<MessageActions | null>(null);
