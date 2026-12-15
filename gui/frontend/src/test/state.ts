// Снимки диалогов для тестов.
import type { chat, history } from "../api/models";

export function tstSession(id: string, title = "chat " + id, repo = "/src/proj"): history.Session {
  return {
    ID: id, Repo: repo, Title: title, Model: "", Mode: "build", Permissions: "ask", Slider: "balanced", Draft: "",
    ParentID: "", CreatedAt: "", UpdatedAt: "",
  } as history.Session;
}

export function tstState(id: string, over: Partial<chat.State> = {}): chat.State {
  return {
    Session: tstSession(id),
    Turns: [],
    Messages: [],
    Pending: [],
    Queue: [],
    Partial: [],
    Context: { Used: 0, Window: 0, Threshold: 0, Compacting: false },
    Compactions: [],
    Agents: [],
    Usage: { PaidTurns: 0, Models: [] },
    Revert: null,
    Swarm: { Slider: "balanced", Ceilings: null, Unavailable: "", Runs: [], Proposals: null, Progress: null },
    SandboxReady: false,
    Seq: 0,
    ...over,
  };
}

export function tstTurn(n: number, state: string): history.Turn {
  return { SessionID: "", Number: n, State: state, Reason: "", StartedAt: "", EndedAt: "" } as history.Turn;
}

export function tstMessage(id: number, role: string, text: string, extra: Partial<history.Message> = {}): history.Message {
  return {
    ID: id, SessionID: "", Turn: 1, Role: role, Content: [{ type: "text", text }], Model: "m",
    InputTokens: 0, CachedTokens: 0, OutputTokens: 0, CreatedAt: "", RevertedBy: 0, ...extra,
  } as unknown as history.Message;
}

export const flush = () => new Promise((r) => setTimeout(r, 0));
