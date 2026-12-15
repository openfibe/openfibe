// События прогона роя для тестов панели агентов.
import type { chat, history, run } from "../api/models";
import { fromState, type SessionView } from "../chat/session";
import { tstState } from "./state";

export const T0 = "2026-12-12T10:00:00Z";
export const at = (s: number) => new Date(Date.parse(T0) + s * 1000).toISOString();

export function stage(name: string, s: number, model = "", paid = false): run.Event {
  return { Kind: "stage_start", Stage: name, Time: at(s), Model: model, Paid: paid } as unknown as run.Event;
}
export function stageUsage(name: string, s: number, input: number, output: number): run.Event {
  return { Kind: "stage_usage", Stage: name, Time: at(s), InputTokens: input, OutputTokens: output } as unknown as run.Event;
}
export function candStart(i: number, lens: string, s: number, model = "", paid = false): run.Event {
  return { Kind: "candidate_start", Index: i, Lens: lens, Time: at(s), Model: model, Paid: paid } as unknown as run.Event;
}
export function candGate(i: number, s: number, waiting = false): run.Event {
  return { Kind: "candidate_gate", Index: i, Time: at(s), Waiting: waiting } as unknown as run.Event;
}
export function candDone(i: number, s: number, c: Record<string, unknown>): run.Event {
  return { Kind: "candidate_done", Index: i, Time: at(s), Candidate: { gate_passed: true, timed_out: false, input_tokens: 0, output_tokens: 0, model: "qwen", lane: "free", ...c } } as unknown as run.Event;
}
export function reviewStart(i: number, name: string, s: number): run.Event {
  return { Kind: "review_start", Index: i, Reviewer: name, Time: at(s) } as unknown as run.Event;
}
export function reviewDone(i: number, s: number, r: Record<string, unknown>): run.Event {
  return { Kind: "review_done", Index: i, Time: at(s), Review: { family: "glm", lane: "paid", state: "done", ...r } } as unknown as run.Event;
}
export function progress(role: string, i: number, p: Record<string, unknown>): run.Event {
  return { Kind: "agent_progress", Role: role, Index: i, Progress: { Tool: "", Target: "", ContextUsed: 0, Window: 0, InputTokens: 0, OutputTokens: 0, Condensations: 0, ...p } } as unknown as run.Event;
}
export function runView(state: string, steps: run.Event[], agents: run.Event[], over: Partial<chat.State> = {}): SessionView {
  return fromState(
    tstState("s", {
      Swarm: {
        Slider: "balanced",
        Ceilings: null,
        Unavailable: "",
        Proposals: null,
        Runs: [{ ID: 4, SessionID: "s", State: state } as unknown as history.Run],
        Progress: { Run: 4, Steps: steps, Agents: agents },
      },
      ...over,
    }),
  );
}
