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
