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
  tokens: { input: number | null; output: number | null } | null;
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

// Снимок может подтвердить только одно поле или явный ноль.
function measured(v: SessionView, owner: string, role?: string): AgentRow["tokens"] | undefined {
  const groups = v.accounting?.Groups?.filter((g) =>
    (role ? g.Owner.startsWith(owner) && g.Role === role : g.Owner === owner),
  );
  if (!groups?.length) return undefined;
  let input: number | null = null;
  let output: number | null = null;
  for (const g of groups) {
    if (g.Known.Input) input = (input ?? 0) + g.TotalInputTokens;
    if (g.Known.Output) output = (output ?? 0) + g.OutputTokens;
  }
  return { input, output };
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
          // Время агента заканчивается первым итогом, гейт берём из последней проверки.
          const results = steps.filter((x) => x.Kind === "candidate_done" && x.Index === c.Index);
          const done = results[0];
          const res = results.at(-1)?.Candidate;
          const prog = last("candidate", c.Index);
          // Гейт идёт после работы агента, поэтому его событие новее хода.
          const check = steps.filter((x) => x.Kind === "candidate_gate" && x.Index === c.Index).at(-1);
          const rechecking = !!res && !!check && !finished && r.State === "running" &&
            stages.at(-1)?.Stage === "recheck" && steps.lastIndexOf(check) > steps.lastIndexOf(results[results.length - 1]);
          const queue = (res && !rechecking) || r.State !== "running" ? "" : check ? (check.Waiting ? "waiting to run the check" : "running the check") : prog?.Progress?.Waiting ? action(prog) : "";
          rows.push({
            key: `run:${r.ID}:candidate:${c.Index}`,
            label: `Candidate ${c.Index}`,
            title: c.Lens || "",
            lens: c.Lens || "",
            state: rechecking ? "running" : res ? (res.gate_passed && !res.dq ? "done" : "failed") : r.State === "running" ? "running" : "stopped",
            model: res?.model || c.Model,
            paid: res?.lane ? res.lane === "paid" : c.Paid,
            action: queue || (res ? "" : action(prog)),
            queue,
            context: progressContext(prog),
            condensations: prog?.Progress ? prog.Progress.Condensations : null,
            tokens: measured(view, `run-${r.ID}/candidate-${c.Index}`) ?? (res ? { input: res.input_tokens, output: res.output_tokens } : progressTokens(prog)),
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
            tokens: measured(view, `run-${r.ID}/reviewer-${c.Index}`) ?? (res && (res.input_tokens || res.output_tokens) ? { input: res.input_tokens ?? 0, output: res.output_tokens ?? 0 } : progressTokens(prog)),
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
      const role = s.Stage === "plan" ? "planner" : s.Stage === "probes" ? "probe_author" : s.Stage;
      const current = attempt ? measured(view, `run-${r.ID}/test-author-${attempt}`) : measured(view, `run-${r.ID}/`, role);
      // События этой строки — до начала следующего шага: judge бывает дважды.
      const from = steps.indexOf(s);
      const own = steps.slice(from + 1, stages[i + 1] ? steps.indexOf(stages[i + 1]) : undefined);
      const usage = own.filter((x) => x.Kind === "stage_usage").at(-1);
      const res = own.find((x) => x.Kind === "candidate_done")?.Candidate; // дожим и эскалация
      rows.push({
        key: `run:${r.ID}:${s.Stage}:${i}`,
        label: s.Fix ? (s.Fallback ? "Test author · fallback fix" : "Test author · fix") : s.Fallback ? "Test author · fallback" : agent.label,
        title: "",
        gate: attempt && usage ? (usage.Reason ? "rejected — " + usage.Reason : usage.Accepted ? "accepted" : undefined) : undefined,
        state: attempt && usage?.Reason ? "failed" : running ? "running" : next || r.State === "finished" ? "done" : "stopped",
        model: res?.model || s.Model,
        paid: s.Paid,
        action: running ? action(prog) : "",
        context: progressContext(prog),
        condensations: prog?.Progress ? prog.Progress.Condensations : null,
        // Пока шаг идёт или итога шага нет (оборвался), видно измеренное журналом.
        tokens: (running || !usage ? current : undefined) ?? (usage
          ? { input: usage.InputTokens, output: usage.OutputTokens }
          : res && (res.input_tokens || res.output_tokens)
            ? { input: res.input_tokens, output: res.output_tokens }
            : progressTokens(prog)),
        started: s.Time,
        ended: next,
        recent: agent.role ? recent[`${agent.role}:${prog?.Index ?? 0}`] : undefined,
      });
    });
    return { run: r, stage: stages.at(-1)?.Stage ?? "", rows };
  });
}

// ——— Числа итога (desktop-app «Итог вызовов в панели агентов»).

// compact — от тысячи: от 10k целые тысячи, ниже — один знак; от миллиона — один знак.
export function compact(n: number): string {
  if (n >= 1_000_000) return `${Math.floor(n / 100_000) / 10}M`;
  if (n >= 10_000) return `${Math.floor(n / 1000)}k`;
  if (n >= 1_000) return `${Math.floor(n / 100) / 10}k`;
  return String(n);
}

export const calls = (n: number) => `${n} call${n === 1 ? "" : "s"}`;

export const unrecorded = (n: number) => `Tokens of ${n} earlier run${n === 1 ? "" : "s"} were not recorded`;

// runTone — цвет строки законченного прогона: статус с победителем зелёный, failed
// красный, остальное — обычное; определяется только своей строкой.
export function runTone(r: { state: string; status: string }): "ok" | "failed" | "" {
  if (r.state === "failed") return "failed";
  return r.state === "finished" && (r.status === "READY_FOR_REVIEW" || r.status === "READY_FOR_REVIEW_UNJUDGED") ? "ok" : "";
}

// ——— Дерево панели (gui-agents-panel-history, design §5): верх — что работает или ждёт,
// история — законченное, новое сверху. Логика разбиения — здесь, компонент только рисует.

export interface RequestRow {
  key: string; // `turn:<номер>`
  label: string; // идущий запрос — «Orchestrator»; в истории пусто
  text: string; // первый текст запроса; из одних картинок — «Image»
  state: RowState;
  model: string;
  paid: boolean;
  action: string; // у идущего — из view.agents[0]
  context: ContextInfo;
  tokens: { input: number | null; output: number | null } | null;
  started: string;
  ended: string;
  reverted: boolean; // убран откатом
  reason: string; // причина остановки (Turn.Reason)
}

export interface RunRow {
  key: string; // `run:<id>`
  id: number;
  state: string; // состояние прогона
  status: string; // статус отчёта законченного
  stage: string; // текущий шаг идущего
  started: string;
  ended: string;
  usage: history.RunUsage | null; // nil — счёта нет
  paidCalls: number;
  task: string;
  error: string;
  runDir: string;
  taskID: string;
  rows: AgentRow[]; // агенты — только у идущего прогона
}

export type HistoryItem =
  | { kind: "group"; request: RequestRow; subs: AgentRow[]; runs: RunRow[]; at: number }
  | { kind: "sub"; row: AgentRow; at: number }
  | { kind: "run"; row: RunRow; at: number };

export interface PanelTree {
  active: { request: RequestRow | null; subs: AgentRow[]; runs: RunRow[] };
  history: HistoryItem[];
}

// Идущие состояния прогона: сверху. Отклонённый (rejected) — нигде.
const ACTIVE_RUN: Record<string, boolean> = { proposed: true, queued: true, trying: true, running: true };

// ms — время в миллисекундах; неизвестное — 0.
function ms(t: string): number {
  return known(t) ? Date.parse(t) : 0;
}

// agentRow — строка субагента диалога (не оркестратора).
function agentRow(a: chat.AgentState): AgentRow {
  return {
    key: `agent:${a.ID}`,
    label: a.Role === "explore" ? "Explorer" : a.Role,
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
    agent: a.ID,
  };
}

// busyRow — строка ещё не закончена (работает или ждёт).
function busyRow(r: { state: RowState }): boolean {
  return r.state === "running" || r.state === "waiting" || r.state === "idle";
}

// requestText — текст запроса: ПЕРВЫЙ текст сообщения пользователя хода (служебные
// заметки ядра — итоги роя, откаты — идут отдельными text-блоками и в название не
// входят); из одних картинок — «Image».
function requestText(msgs: history.Message[]): string {
  const m = msgs.find((x) => x.Role === "user");
  if (!m) return "";
  const c = m.Content as unknown;
  const bs: { type?: string; text?: string }[] = typeof c === "string" ? [{ type: "text", text: c }] : Array.isArray(c) ? (c as { type?: string; text?: string }[]) : [];
  const text = bs.find((b) => b.type === "text" && b.text)?.text;
  if (text) return text;
  return bs.some((b) => b.type === "image") ? "Image" : "";
}

// turnTokens — сумма сообщений ассистента хода: вход вместе с кэшем.
function turnTokens(msgs: history.Message[]): RequestRow["tokens"] {
  let input = 0;
  let output = 0;
  for (const m of msgs) {
    if (m.Role !== "assistant") continue;
    input += m.InputTokens + m.CachedTokens;
    output += m.OutputTokens;
  }
  return input || output ? { input, output } : null;
}

function requestRow(v: SessionView, t: history.Turn, isActive: boolean, msgs: history.Message[]): RequestRow {
  const first = isActive ? v.agents.find((a) => a.ID === 0) : undefined;
  return {
    key: `turn:${t.Number}`,
    label: isActive ? "Orchestrator" : "",
    text: requestText(msgs),
    state: first ? dialogState(first.State) : dialogState(t.State),
    model: t.Model,
    paid: t.Paid,
    action: first?.Action ?? "",
    context: first ? contextInfo(first.Context) : UNKNOWN,
    tokens: measured(v, `turn-${t.Number}`) ?? turnTokens(msgs),
    started: t.StartedAt,
    ended: t.EndedAt,
    reverted: msgs.some((m) => m.Role === "user" && m.RevertedBy),
    reason: t.Reason,
  };
}

function runRow(r: history.Run, nodes: RunNode[]): RunRow {
  const node = nodes.find((n) => n.run.ID === r.ID);
  return {
    key: `run:${r.ID}`,
    id: r.ID,
    state: r.State,
    status: r.Status,
    stage: node?.stage ?? "",
    started: r.StartedAt,
    ended: r.EndedAt,
    usage: r.Usage ?? null,
    paidCalls: r.PaidCalls,
    task: r.Task,
    error: r.Error,
    runDir: r.RunDir,
    taskID: r.TaskID,
    // Агенты — только у идущего прогона; строка законченного — без них.
    rows: ACTIVE_RUN[r.State] ? node?.rows ?? [] : [],
  };
}

// Прогон оркестратора относится к последнему ходу, начатому до его создания.
function boundTurn(v: SessionView, r: history.Run): history.Turn | null {
  if (!r.FromModel || !ms(r.CreatedAt)) return null;
  let best: history.Turn | null = null;
  for (const t of v.turns) {
    const s = ms(t.StartedAt);
    if (s && s <= ms(r.CreatedAt) && (!best || t.Number > best.Number)) best = t;
  }
  return best;
}

// panelTree строит дерево панели. Узлы прогонов можно передать готовыми (окно считает
// их один раз на вид); группировка по ходам — сообщений и субагентов диалога — делается
// здесь один раз: панель перерисовывается на каждый чанк ответа.
export function panelTree(v: SessionView, nodes: RunNode[] = runNodes(v, v.recent)): PanelTree {
  const turns = [...v.turns].sort((a, b) => a.Number - b.Number);
  // Идущий запрос — последний ход в состоянии running; ожидание ответа приходит в view.agents[0].
  const activeTurn = turns.filter((t) => t.State === "running").at(-1) ?? null;
  const raw = (v.swarm.Runs ?? []).filter((r) => r.State !== "rejected");
  const runs = raw.map((r) => runRow(r, nodes));
  // Привязка прогона к ходу — по данным прогона из снимка (у строки их нет).
  const bound = new Map(raw.map((r) => [r.ID, boundTurn(v, r)]));
  const msgsByTurn = new Map<number, history.Message[]>();
  for (const m of v.messages) {
    const list = msgsByTurn.get(m.Turn);
    if (list) list.push(m);
    else msgsByTurn.set(m.Turn, [m]);
  }
  const subsByTurn = new Map<number, AgentRow[]>();
  for (const a of v.agents) {
    if (a.ID === 0) continue;
    const list = subsByTurn.get(a.Turn);
    const row = agentRow(a);
    row.tokens = measured(v, `agent-${a.ID}`) ?? row.tokens;
    if (list) list.push(row);
    else subsByTurn.set(a.Turn, [row]);
  }
  const msgsOf = (n: number): history.Message[] => msgsByTurn.get(n) ?? [];
  const subsOf = (n: number): AgentRow[] => subsByTurn.get(n) ?? [];
  const items: (HistoryItem & { seq: number })[] = [];
  let seq = 0;
  const push = (item: HistoryItem) => items.push({ ...item, seq: seq++ });

  for (const t of turns) {
    if (t === activeTurn) continue;
    const request = requestRow(v, t, false, msgsOf(t.Number));
    const subs = subsOf(t.Number).filter((a) => !busyRow(a));
    const own = runs.filter((r) => bound.get(r.id)?.Number === t.Number && !ACTIVE_RUN[r.state]);
    const at = Math.max(ms(request.ended), ...subs.map((s) => ms(s.ended)), ...own.map((r) => ms(r.ended)));
    push({ kind: "group", request, subs, runs: own, at });
  }
  // Одиночные строки: закончившиеся субагенты и прогоны идущего запроса, прогон с кнопки.
  if (activeTurn) for (const a of subsOf(activeTurn.Number)) if (!busyRow(a)) push({ kind: "sub", row: a, at: ms(a.ended) });
  for (const r of runs) {
    if (ACTIVE_RUN[r.state]) continue;
    const bt = bound.get(r.id);
    if (bt && bt.Number !== activeTurn?.Number) continue; // уже в группе своего запроса
    push({ kind: "run", row: r, at: ms(r.ended) });
  }
  // Порядок — по времени последнего окончания, новое сверху; при равенстве — позже вставленное.
  items.sort((a, b) => b.at - a.at || b.seq - a.seq);

  return {
    active: {
      request: activeTurn ? requestRow(v, activeTurn, true, msgsOf(activeTurn.Number)) : null,
      subs: activeTurn ? subsOf(activeTurn.Number).filter(busyRow) : [],
      runs: runs.filter((r) => ACTIVE_RUN[r.state]),
    },
    history: items.map(({ seq: _seq, ...item }) => item as HistoryItem),
  };
}

// working — сколько агентов работает: для кнопки скрытой панели.
export function working(view: SessionView, runs: RunNode[]): number {
  const own = dialogAgents(view).filter((a) => a.state === "running").length;
  // Проба набора идёт без агентов: сама она — работа (swarm-unknown-toolchain).
  return own + runs.reduce((n, r) => n + r.rows.filter((a) => a.state === "running").length + (r.run.State === "trying" ? 1 : 0), 0);
}
