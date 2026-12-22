// Вид диалога во вкладке: снимок Open и события новее его Seq (design §2).
// Правила склейки потока повторяют ядро (chat/turn.go: delta, append, конец хода).
import type { ChatEvent, chat, history, native, run } from "../api/models";

export interface SessionView {
  follow?: history.Follow;
  cleanup?: history.Cleanup;
  taskVersion?: number;
  session: history.Session;
  turns: history.Turn[];
  messages: history.Message[];
  pending: history.Pending[];
  queue: chat.Queued[];
  partial: native.StreamEvent[];
  context: chat.ContextUse;
  compactions: history.Compaction[];
  agents: chat.AgentState[];
  usage: chat.Usage;
  accounting?: chat.Accounting | null;
  revert: history.Revert | null;
  local?: history.LocalAttempt[];
  swarm: chat.SwarmState;
  // sandboxReady — режим разрешений Sandbox доступен (chat-permissions).
  sandboxReady: boolean;
  notices: string[];
  // recent — последние действия агентов прогона по «роль:номер»; живут, пока окно открыто.
  recent: Record<string, string[]>;
  deleted: boolean;
  seq: number;
}

// usageOf — итог диалога по полосам (gui-agents-panel-history, design §4); нет данных — нули.
function usageOf(u: chat.Usage | null | undefined): chat.Usage {
  const spend = (s?: history.Spend | null): history.Spend => s ?? { calls: 0, input_tokens: 0, output_tokens: 0 };
  return {
    PaidTurns: u?.PaidTurns ?? 0,
    PaidReads: u?.PaidReads ?? 0,
    PaidExploreTasks: u?.PaidExploreTasks ?? 0,
    Models: u?.Models ?? [],
    Paid: spend(u?.Paid),
    Free: spend(u?.Free),
    Unrecorded: u?.Unrecorded ?? 0,
  };
}

export function fromState(st: chat.State): SessionView {
  return {
    follow: st.Follow,
    cleanup: st.Cleanup,
    session: st.Session,
    turns: st.Turns ?? [],
    messages: st.Messages ?? [],
    pending: st.Pending ?? [],
    queue: st.Queue ?? [],
    partial: (st.Partial ?? []).map((p) => ({ ...p })),
    context: st.Context,
    compactions: st.Compactions ?? [],
    agents: st.Agents ?? [],
    usage: usageOf(st.Usage),
    accounting: st.Accounting,
    revert: st.Revert,
    local: st.Local ?? [],
    swarm: st.Swarm,
    sandboxReady: !!st.SandboxReady,
    notices: [],
    recent: {},
    deleted: false,
    seq: st.Seq,
  };
}

// Applied — итог применения события: новый вид, или reload — снимок надо
// перечитать (пропуск в Seq, событие, которое вид не умеет применить).
export type Applied = { view: SessionView; reload: false } | { view: SessionView; reload: true };

function upsert<T>(list: T[], item: T, same: (a: T) => boolean): T[] {
  const i = list.findIndex(same);
  if (i < 0) return [...list, item];
  const next = list.slice();
  next[i] = item;
  return next;
}

function mergeDelta(partial: native.StreamEvent[], d: native.StreamEvent): native.StreamEvent[] {
  if (d.Kind === "retry") return [];
  const i = partial.findIndex((p) => p.Index === d.Index && p.Kind === d.Kind);
  if (i < 0) return [...partial, { ...d }];
  const next = partial.slice();
  next[i] = { ...next[i], Text: next[i].Text + d.Text };
  return next;
}

// upsertRun вносит прогон; данные его карточки с набором — вместе с ним, а событие
// прогона без них убирает запись (набор сохранён или стёрт).
function upsertRun(swarm: chat.SwarmState, r: history.Run, p?: chat.SwarmProposal | null): chat.SwarmState {
  const key = String(r.ID) as `${number}`;
  const proposals = { ...swarm.Proposals };
  delete proposals[key];
  if (p) proposals[key] = p;
  const Progress = swarm.Progress?.Run === r.ID && r.EndedAt && !r.EndedAt.startsWith("0001-")
    ? null : swarm.Progress;
  return { ...swarm, Progress, Runs: upsert(swarm.Runs ?? [], r, (x) => x.ID === r.ID), Proposals: proposals };
}

function addProgress(swarm: chat.SwarmState, runID: number, ev: run.Event): chat.SwarmState {
  // Счёт прогона (run_usage) — нарастающий итог, не шаг: он обновляет сам прогон.
  if (ev.Kind === "run_usage") {
    if (!ev.Usage) return swarm;
    const version = ev.UsageDetail?.version;
    const usage = version ? { ...ev.Usage, version } : ev.Usage;
    return { ...swarm, Runs: (swarm.Runs ?? []).map((r) => (r.ID === runID && (!version || version >= (r.Usage?.version ?? 0)) ? { ...r, Usage: usage } : r)) };
  }
  const cur: chat.RunProgress =
    swarm.Progress && swarm.Progress.Run === runID ? swarm.Progress : { Run: runID, Steps: [], Agents: [] };
  if (ev.Generation) {
    const Generation = upsert(cur.Generation ?? [], ev.Generation, (a) => a.Stand === ev.Generation?.Stand);
    return { ...swarm, Progress: { ...cur, Generation } };
  }
  if (ev.Timing) return { ...swarm, Progress: { ...cur, Timing: ev.Timing } };
  if (ev.Kind === "agent_progress") {
    const agents = upsert(cur.Agents ?? [], ev, (a) => a.Role === ev.Role && a.Index === ev.Index);
    return { ...swarm, Progress: { ...cur, Agents: agents } };
  }
  return { ...swarm, Progress: { ...cur, Steps: [...(cur.Steps ?? []), ev] } };
}

// RECENT — сколько последних действий агента прогона помнит окно.
export const RECENT = 5;

function addRecent(recent: Record<string, string[]>, ev: run.Event): Record<string, string[]> {
  const p = ev.Progress;
  if (ev.Kind !== "agent_progress" || !p?.Tool) return recent;
  const key = `${ev.Role}:${ev.Index}`;
  const act = p.Target ? `${p.Tool} ${p.Target}` : p.Tool;
  const list = recent[key] ?? [];
  if (list.at(-1) === act) return recent;
  return { ...recent, [key]: [...list, act].slice(-RECENT) };
}

// applyEvent применяет событие своего диалога. Уже учтённое (Seq не новее)
// пропускается без изменений.
export function applyEvent(v: SessionView, ev: ChatEvent): Applied {
  if (ev.Seq <= v.seq) return { view: v, reload: false };
  if (ev.Seq !== v.seq + 1) return { view: v, reload: true };
  const next: SessionView = { ...v, seq: ev.Seq };
  switch (ev.Kind) {
    case "follow":
      next.follow = ev.Follow;
      break;
    case "cleanup":
      next.cleanup = ev.Cleanup;
      break;
    case "task":
      next.taskVersion = ev.Seq;
      break;
    case "session":
      if (ev.Session) next.session = ev.Session;
      break;
    case "turn":
      if (ev.Turn) {
        const t = ev.Turn;
        next.turns = upsert(v.turns, t, (x) => x.Number === t.Number);
        if (t.State !== "running") next.partial = [];
        // Ядро запечатывает законченный откат в начале хода (SealReverts) без своего события.
        if (t.State === "running" && v.revert?.State === "done") next.revert = { ...v.revert, State: "sealed" as history.RevertState };
      }
      break;
    case "message":
      if (ev.Message) {
        const m = ev.Message;
        next.messages = upsert(v.messages, m, (x) => x.ID === m.ID);
        if (m.Role === "assistant") next.partial = ev.Partial ?? [];
      }
      break;
    case "delta":
      if (ev.Delta) next.partial = mergeDelta(v.partial, ev.Delta);
      break;
    case "pending":
      if (ev.Pending) {
        const p = ev.Pending;
        next.pending = upsert(v.pending, p, (x) => x.ID === p.ID);
      }
      break;
    case "resolved":
      next.pending = v.pending.filter((p) => p.ID !== ev.Resolved);
      break;
    case "queue":
      next.queue = ev.Queue ?? [];
      break;
    case "context":
      if (ev.Context) next.context = ev.Context;
      break;
    case "usage":
      if (ev.Accounting && v.accounting && ev.Accounting.Version <= v.accounting.Version) break;
      if (ev.Accounting) next.accounting = ev.Accounting;
      if (ev.Usage) next.usage = usageOf(ev.Usage);
      break;
    case "local":
      if (ev.Local) {
        const row = ev.Local;
        next.local = upsert(v.local ?? [], row, (a) =>
          a.Turn === row.Turn || (row.SelectionID < 0 && a.SelectionID === row.SelectionID));
      }
      break;
    case "agent":
      if (ev.Agent) {
        const a = ev.Agent;
        next.agents = upsert(v.agents, a, (x) => x.ID === a.ID);
      }
      break;
    case "notice":
      if (ev.Notice) next.notices = [...v.notices, ev.Notice];
      break;
    case "run":
      if (ev.Run) next.swarm = upsertRun(v.swarm, ev.Run, ev.Proposal);
      break;
    case "run_progress":
      if (ev.RunEvent && ev.RunID) {
        next.swarm = addProgress(v.swarm, ev.RunID, ev.RunEvent);
        next.recent = addRecent(v.recent, ev.RunEvent);
      }
      break;
    case "deleted":
      next.deleted = true;
      break;
    default:
      // compaction, revert, error: меняют уже показанные сообщения — снимок заново.
      return { view: next, reload: true };
  }
  return { view: next, reload: false };
}

// streamingText — текст ещё не законченного ответа по блокам text.
export function streamingText(v: SessionView): string {
  return v.partial
    .filter((p) => p.Kind === "text")
    .sort((a, b) => a.Index - b.Index)
    .map((p) => p.Text)
    .join("");
}

export interface SyncDeps {
  open(id: string): Promise<chat.State>;
  subscribe(fn: (ev: ChatEvent) => void): () => void;
}

// SessionSync держит вид одного диалога: подписывается до Open, копит события,
// пока снимок не пришёл, затем применяет только новее его Seq. При пропуске
// номера или событии, которое вид не применяет, перечитывает снимок.
export class SessionSync {
  private view: SessionView | null = null;
  private buffer: ChatEvent[] = [];
  private loading = false;
  private stopped = false;
  private readonly unsubscribe: () => void;

  constructor(
    private readonly id: string,
    private readonly deps: SyncDeps,
    private readonly onChange: (v: SessionView) => void,
    private readonly onError: (err: unknown) => void = () => {},
  ) {
    this.unsubscribe = deps.subscribe((ev) => this.receive(ev));
    void this.load();
  }

  current(): SessionView | null {
    return this.view;
  }

  close(): void {
    this.stopped = true;
    this.unsubscribe();
  }

  // reload перечитывает снимок; события, пришедшие за это время, применятся после.
  reload(): Promise<void> {
    return this.load();
  }

  private receive(ev: ChatEvent): void {
    if (this.stopped || ev.SessionID !== this.id) return;
    if (this.loading || !this.view) {
      this.buffer.push(ev);
      return;
    }
    this.apply([ev]);
  }

  private apply(evs: ChatEvent[]): void {
    let v = this.view!;
    for (const ev of evs) {
      const r = applyEvent(v, ev);
      v = r.view;
      if (r.reload) {
        this.view = v;
        this.onChange(v);
        void this.load();
        return;
      }
    }
    this.view = v;
    this.onChange(v);
  }

  private async load(): Promise<void> {
    if (this.loading) return;
    this.loading = true;
    let st: chat.State;
    try {
      st = await this.deps.open(this.id);
    } catch (err) {
      this.loading = false;
      if (!this.stopped) this.onError(err);
      return;
    }
    this.loading = false;
    if (this.stopped) return;
    const keep = this.view?.notices ?? [];
    this.view = { ...fromState(st), notices: keep, recent: this.view?.recent ?? {} };
    // Уже учтённые снимком события отсеет applyEvent.
    const pending = this.buffer;
    this.buffer = [];
    this.apply(pending);
  }
}
