// Дерево панели агентов (desktop-app «Панель агентов»): оркестратор, субагенты и
// агенты прогонов роя. Чего агент не сообщает, названо неизвестным.
import type { chat, history, run } from "../api/models";
import { contextInfo, type ContextInfo } from "../chat/contextUse";
import type { SessionView } from "../chat/session";
import { reviewText } from "../runs/format";

export type RowState = "running" | "waiting" | "done" | "failed" | "stopped" | "idle";

export interface AgentRow {
  key: string;
  label: string; // роль словами
  title: string; // поручение или ракурс
  state: RowState;
  model: string; // "" — неизвестна
  paid: boolean;
  action: string; // текущее действие; "" — нет
  queue?: string; // кандидат ждёт очереди команд проекта или проверяется; "" — нет
  context: ContextInfo;
  condensations: number | null;
  tokens: { input: number; output: number } | null;
  started: string;
  ended: string;
  agent?: number; // id субагента диалога — для его переписки
  lens?: string;
  gate?: string; // итог гейта кандидата или вывод ревьюера
  recent?: string[];
}

export interface RunNode {
  run: history.Run;
  stage: string;
  rows: AgentRow[];
}

const UNKNOWN = contextInfo({ Used: 0, Window: 0, Threshold: 0, Compacting: false });

// known — время задано (нулевое время Go — «0001-01-01…»).
export function known(t: string | undefined): boolean {
  return !!t && !t.startsWith("0001-");
}

export function duration(started: string, ended: string, now: number): string {
  if (!known(started)) return "unknown";
  const end = known(ended) ? Date.parse(ended) : now;
  const s = Math.max(0, Math.round((end - Date.parse(started)) / 1000));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m ${String(s % 60).padStart(2, "0")}s`;
  return `${Math.floor(m / 60)}h ${String(m % 60).padStart(2, "0")}m`;
}

function dialogState(s: string): RowState {
  switch (s) {
    case "running":
    case "waiting":
    case "idle":
    case "done":
    case "failed":
    case "stopped":
      return s;
    case "limit":
      return "done";
    default:
      return "stopped"; // interrupted
  }
}

export function dialogAgents(view: SessionView): AgentRow[] {
  return view.agents.map((a: chat.AgentState) => ({
    key: `agent:${a.ID}`,
    label: a.ID === 0 ? "Orchestrator" : a.Role === "explore" ? "Explorer" : a.Role,
    title: a.Title,
    state: dialogState(a.State),
    model: a.Model,
    paid: a.Paid,
    action: a.Action,
    context: contextInfo(a.Context),
    condensations: null,
    tokens: a.InputTokens || a.OutputTokens ? { input: a.InputTokens, output: a.OutputTokens } : null,
    started: a.StartedAt,
    ended: a.EndedAt,
    agent: a.ID === 0 ? undefined : a.ID,
  }));
}

const STAGE_AGENT: Record<string, { label: string; role?: string }> = {
  plan: { label: "Planner" },
  test_author: { label: "Test author", role: "test_author" },
  probes: { label: "Probe author" },
  judge: { label: "Judge" },
  repair: { label: "Repair", role: "repair" },
  escalate: { label: "Escalation", role: "escalate" },
};

// Пропущенный ревьюер не сломан: причина — в его итоге.
const REVIEW_STATE: Record<string, RowState> = { done: "done", skipped: "stopped", interrupted: "stopped", failed: "failed", timed_out: "failed" };

function action(p: run.Event | undefined): string {
  const pr = p?.Progress;
  if (!pr?.Tool) return "";
  if (pr.Waiting) return `waiting for its turn: ${pr.Target || pr.Tool}`;
  return pr.Target ? `${pr.Tool} ${pr.Target}` : pr.Tool;
}

function progressContext(p: run.Event | undefined): ContextInfo {
  const pr = p?.Progress;
  if (!pr) return UNKNOWN;
  return contextInfo({ Used: pr.ContextUsed, Window: pr.Window, Threshold: 0, Compacting: false });
}

function progressTokens(p: run.Event | undefined): AgentRow["tokens"] {
  const pr = p?.Progress;
  return pr && (pr.InputTokens || pr.OutputTokens) ? { input: pr.InputTokens, output: pr.OutputTokens } : null;
}

export function gateText(c: { gate_passed: boolean; dq?: string; timed_out: boolean; gate_interrupted?: boolean }): string {
  if (c.dq) return `disqualified: ${c.dq}`;
  if (c.timed_out) return "timed out";
  if (c.gate_interrupted) return "gate interrupted";
  return c.gate_passed ? "gate passed" : "gate failed";
}

// runNodes — прогоны диалога; агенты — только у идущего (ядро держит ход прогона в памяти).
export function runNodes(view: SessionView, recent: Record<string, string[]> = {}): RunNode[] {
  const p = view.swarm.Progress;
  return (view.swarm.Runs ?? []).map((r) => {
    if (!p || p.Run !== r.ID) return { run: r, stage: "", rows: [] };
    const steps = p.Steps ?? [];
    const last = (role: string, index?: number) =>
      (p.Agents ?? []).filter((a) => a.Role === role && (index === undefined || a.Index === index)).at(-1);
    const finished = steps.find((s) => s.Kind === "task_done");
    const stages = steps.filter((s) => s.Kind === "stage_start");
    const rows: AgentRow[] = [];
    stages.forEach((s, i) => {
      const next = stages[i + 1]?.Time ?? finished?.Time ?? "";
      const running = !next && r.State === "running";
      if (s.Stage === "swarm") {
        // Номер кандидата — с 1, как c1, c2 в отчёте; порядок — по номеру, не по старту.
        const starts = steps.filter((x) => x.Kind === "candidate_start").sort((a, b) => a.Index - b.Index);
        for (const c of starts) {
          const done = steps.find((x) => x.Kind === "candidate_done" && x.Index === c.Index);
          const res = done?.Candidate;
          const prog = last("candidate", c.Index);
          // Гейт идёт после работы агента, поэтому его событие новее хода.
          const check = steps.filter((x) => x.Kind === "candidate_gate" && x.Index === c.Index).at(-1);
          const queue = res || r.State !== "running" ? "" : check ? (check.Waiting ? "waiting to run the check" : "running the check") : prog?.Progress?.Waiting ? action(prog) : "";
          rows.push({
            key: `run:${r.ID}:candidate:${c.Index}`,
            label: `Candidate ${c.Index}`,
            title: c.Lens || "",
            lens: c.Lens || "",
            state: res ? (res.gate_passed && !res.dq ? "done" : "failed") : r.State === "running" ? "running" : "stopped",
            model: res?.model || c.Model,
            paid: res?.lane ? res.lane === "paid" : c.Paid,
            action: res ? "" : queue || action(prog),
            queue,
            context: progressContext(prog),
            condensations: prog?.Progress ? prog.Progress.Condensations : null,
            tokens: res ? { input: res.input_tokens, output: res.output_tokens } : progressTokens(prog),
            started: c.Time,
            ended: done?.Time ?? "",
            gate: res ? gateText(res) : undefined,
            recent: recent[`candidate:${c.Index}`],
          });
        }
        return;
      }
      if (s.Stage === "review") {
        for (const c of steps.filter((x) => x.Kind === "review_start")) {
          const done = steps.find((x) => x.Kind === "review_done" && x.Index === c.Index);
          const res = done?.Review;
          const prog = last("reviewer", c.Index);
          rows.push({
            key: `run:${r.ID}:reviewer:${c.Index}`,
            label: `Reviewer ${c.Reviewer}`,
            title: "",
            state: res ? REVIEW_STATE[res.state] ?? "failed" : r.State === "running" ? "running" : "stopped",
            model: res?.model || c.Model,
            paid: res?.lane ? res.lane === "paid" : c.Paid,
            action: res ? "" : action(prog),
            context: progressContext(prog),
            condensations: prog?.Progress ? prog.Progress.Condensations : null,
            tokens: res && (res.input_tokens || res.output_tokens) ? { input: res.input_tokens ?? 0, output: res.output_tokens ?? 0 } : progressTokens(prog),
            started: c.Time,
            ended: done?.Time ?? "",
            gate: res ? reviewText(res) : undefined,
            recent: recent[`reviewer:${c.Index}`],
          });
        }
        return;
      }
      const agent = STAGE_AGENT[s.Stage];
      if (!agent) return;
      // У автора тестов Index хода — номер попытки, а каждая попытка — свой шаг.
      const attempt = s.Stage === "test_author" ? stages.slice(0, i + 1).filter((x) => x.Stage === s.Stage).length : undefined;
      const prog = agent.role ? last(agent.role, attempt) : undefined;
      // События этой строки — до начала следующего шага: judge бывает дважды.
      const from = steps.indexOf(s);
      const own = steps.slice(from + 1, stages[i + 1] ? steps.indexOf(stages[i + 1]) : undefined);
      const usage = own.filter((x) => x.Kind === "stage_usage").at(-1);
      const res = own.find((x) => x.Kind === "candidate_done")?.Candidate; // дожим и эскалация
      rows.push({
        key: `run:${r.ID}:${s.Stage}:${i}`,
        label: agent.label,
        title: "",
        state: running ? "running" : next || r.State === "finished" ? "done" : "stopped",
        model: res?.model || s.Model,
        paid: s.Paid,
        action: running ? action(prog) : "",
        context: progressContext(prog),
        condensations: prog?.Progress ? prog.Progress.Condensations : null,
        tokens: usage
          ? { input: usage.InputTokens, output: usage.OutputTokens }
          : res && (res.input_tokens || res.output_tokens)
            ? { input: res.input_tokens, output: res.output_tokens }
            : progressTokens(prog),
        started: s.Time,
        ended: next,
        recent: agent.role ? recent[`${agent.role}:${prog?.Index ?? 0}`] : undefined,
      });
    });
    return { run: r, stage: stages.at(-1)?.Stage ?? "", rows };
  });
}

// working — сколько агентов работает: для кнопки скрытой панели.
export function working(view: SessionView, runs: RunNode[]): number {
  const own = dialogAgents(view).filter((a) => a.state === "running").length;
  // Проба набора идёт без агентов: сама она — работа (swarm-unknown-toolchain).
  return own + runs.reduce((n, r) => n + r.rows.filter((a) => a.state === "running").length + (r.run.State === "trying" ? 1 : 0), 0);
}
