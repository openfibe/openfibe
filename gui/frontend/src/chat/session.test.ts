import { SessionSync, applyEvent, fromState, streamingText, type SessionView } from "./session";
import type { ChatEvent, chat, history, native } from "../api/models";
import { tstSpend, tstUsage } from "../test/state";

// FakeCore повторяет ядро: Seq растёт на каждое событие, части ответа копятся
// по Index и Kind, законченный ответ их сбрасывает.
class FakeCore {
  seq = 0;
  partial: native.StreamEvent[] = [];
  messages: history.Message[] = [];
  subs = new Set<(ev: ChatEvent) => void>();
  openCalls = 0;
  // hold — снимок берётся и отдаётся только по release (иначе сразу).
  hold = false;
  private waiting: (() => void)[] = [];

  subscribe = (fn: (ev: ChatEvent) => void) => {
    this.subs.add(fn);
    return () => this.subs.delete(fn);
  };

  open = (id: string): Promise<chat.State> => {
    this.openCalls++;
    const snap = () => this.state(id);
    if (!this.hold) return Promise.resolve(snap());
    return new Promise((resolve) => this.waiting.push(() => resolve(snap())));
  };

  // takeSnapshot отдаёт ждущим Open снимок текущего состояния.
  takeSnapshot(): void {
    const w = this.waiting;
    this.waiting = [];
    w.forEach((f) => f());
  }

  state(id: string): chat.State {
    return {
      Follow: {} as history.Follow, Cleanup: {} as history.Cleanup, Session: session(id),
      Turns: [],
      Messages: this.messages.slice(),
      Pending: [],
      Queue: [],
      Partial: this.partial.map((p) => ({ ...p })),
      Context: { Used: 0, Window: 0, Threshold: 0, Compacting: false },
      Compactions: [],
      Agents: [],
      Accounting: null,
      Usage: tstUsage(),
      Revert: null,
      Swarm: { Slider: "balanced", Ceilings: null, Unavailable: "", Runs: [], Proposals: null, Progress: null },
      SandboxReady: false,
      Seq: this.seq,
    };
  }

  emit(ev: Omit<ChatEvent, "Seq" | "SessionID">, id = "s1"): void {
    this.seq++;
    this.subs.forEach((fn) => fn({ ...ev, SessionID: id, Seq: this.seq }));
  }

  delta(text: string, index = 0): void {
    const d = { Kind: "text", Index: index, Text: text, ToolID: "", ToolName: "" } as native.StreamEvent;
    const p = this.partial.find((x) => x.Index === index && x.Kind === d.Kind);
    if (p) p.Text += text;
    else this.partial.push({ ...d });
    this.emit({ Kind: "delta", Delta: d });
  }

  reply(id: number, text: string): void {
    const m = message(id, "assistant", text);
    this.messages.push(m);
    this.partial = [];
    this.emit({ Kind: "message", Message: m });
  }
}

function session(id: string): history.Session {
  return {
    ID: id, Repo: "/r", Title: "t", Model: "", Mode: "build", Slider: "balanced", Draft: "",
    ParentID: "", CreatedAt: "", UpdatedAt: "",
  } as history.Session;
}

function message(id: number, role: string, text: string): history.Message {
  return {
    ID: id, SessionID: "s1", Turn: 1, Role: role, Content: [{ type: "text", text }],
    Model: "m", InputTokens: 0, CachedTokens: 0, OutputTokens: 0, CreatedAt: "", RevertedBy: 0,
  } as unknown as history.Message;
}

const flush = () => new Promise((r) => setTimeout(r, 0));

function start(core: FakeCore): { sync: SessionSync; views: SessionView[] } {
  const views: SessionView[] = [];
  const sync = new SessionSync("s1", { open: core.open, subscribe: core.subscribe }, (v) => views.push(v));
  return { sync, views };
}

// Перезагрузка страницы посреди ответа: событие до снимка уже в нём и не
// дублируется, событие после снимка, пришедшее до ответа Open, не теряется.
test("reloading the page mid-answer neither loses nor duplicates text", async () => {
  const core = new FakeCore();
  const first = start(core);
  await flush();
  core.delta("Hel");
  core.delta("lo, ");
  expect(streamingText(first.sync.current()!)).toBe("Hello, ");

  // Перезагрузка: старая страница ушла, новая подписалась и ждёт снимок.
  first.sync.close();
  core.hold = true;
  const second = start(core);
  core.delta("wor"); // до снимка: войдёт в Partial снимка
  core.takeSnapshot();
  core.delta("ld"); // после снимка, до ответа Open
  await flush();
  expect(streamingText(second.sync.current()!)).toBe("Hello, world");

  core.reply(10, "Hello, world");
  const v = second.sync.current()!;
  expect(streamingText(v)).toBe("");
  expect(v.messages.filter((m) => m.Role === "assistant")).toHaveLength(1);
  expect(v.seq).toBe(core.seq);
  // Старая страница после закрытия ничего не получает.
  expect(streamingText(first.sync.current()!)).toBe("Hello, ");
});

test("events already counted by the snapshot are skipped", () => {
  const core = new FakeCore();
  core.delta("abc");
  const v = fromState(core.state("s1"));
  const r = applyEvent(v, { SessionID: "s1", Seq: v.seq, Kind: "delta", Delta: core.partial[0] });
  expect(r.reload).toBe(false);
  expect(r.view).toBe(v);
});

test("a gap in Seq reloads the snapshot", async () => {
  const core = new FakeCore();
  const { sync } = start(core);
  await flush();
  expect(core.openCalls).toBe(1);
  core.seq += 2; // два события прошли мимо окна
  core.delta("x");
  await flush();
  expect(core.openCalls).toBe(2);
  expect(sync.current()!.seq).toBe(core.seq);
  expect(streamingText(sync.current()!)).toBe("x");
});

test("an unencodable event reloads the snapshot", async () => {
  const core = new FakeCore();
  start(core);
  await flush();
  core.emit({ Kind: "error", Notice: "encode message event: bad" });
  await flush();
  expect(core.openCalls).toBe(2);
});

test("retry drops the partial answer and a finished turn clears it", () => {
  const core = new FakeCore();
  core.delta("abc");
  let v = fromState(core.state("s1"));
  const retry = { Kind: "retry", Index: 0, Text: "", ToolID: "", ToolName: "" } as unknown as native.StreamEvent;
  v = applyEvent(v, { SessionID: "s1", Seq: v.seq + 1, Kind: "delta", Delta: retry }).view;
  expect(v.partial).toEqual([]);
  const d = { Kind: "text", Index: 0, Text: "z", ToolID: "", ToolName: "" } as native.StreamEvent;
  v = applyEvent(v, { SessionID: "s1", Seq: v.seq + 1, Kind: "delta", Delta: d }).view;
  expect(streamingText(v)).toBe("z");
  const turn = { SessionID: "s1", Number: 1, State: "stopped", Reason: "", StartedAt: "", EndedAt: "" } as history.Turn;
  v = applyEvent(v, { SessionID: "s1", Seq: v.seq + 1, Kind: "turn", Turn: turn }).view;
  expect(v.partial).toEqual([]);
  expect(v.turns).toHaveLength(1);
});

test("events of another chat are ignored", async () => {
  const core = new FakeCore();
  const { sync } = start(core);
  await flush();
  const before = sync.current();
  core.emit({ Kind: "notice", Notice: "other" }, "s2");
  expect(sync.current()).toBe(before);
});

test("pending cards come and go by id, the queue is replaced", () => {
  const core = new FakeCore();
  let v = fromState(core.state("s1"));
  const p = { ID: 5, SessionID: "s1", Turn: 1, Kind: "question", Payload: {}, CreatedAt: "" } as unknown as history.Pending;
  v = applyEvent(v, { SessionID: "s1", Seq: 1, Kind: "pending", Pending: p }).view;
  expect(v.pending.map((x) => x.ID)).toEqual([5]);
  v = applyEvent(v, { SessionID: "s1", Seq: 2, Kind: "queue", Queue: [{ id: 1, text: "next" }] }).view;
  expect(v.queue).toEqual([{ id: 1, text: "next" }]);
  v = applyEvent(v, { SessionID: "s1", Seq: 3, Kind: "resolved", Resolved: 5 }).view;
  expect(v.pending).toEqual([]);
  v = applyEvent(v, { SessionID: "s1", Seq: 4, Kind: "queue", Queue: null }).view;
  expect(v.queue).toEqual([]);
});

test("a usage event replaces the dialog usage", () => {
  const core = new FakeCore();
  let v = fromState(core.state("s1"));
  expect(v.usage).toEqual(tstUsage());
  const u = tstUsage({ PaidTurns: 1, Models: [{ Model: "opus", Paid: true, Turns: 1, InputTokens: 123, OutputTokens: 9, Searches: 0 }], Paid: tstSpend(7, 412300, 18000), Free: tstSpend(23, 1900000, 96000), Unrecorded: 2 });
  const r = applyEvent(v, { SessionID: "s1", Seq: 1, Kind: "usage", Usage: u });
  expect(r.reload).toBe(false);
  v = r.view;
  expect(v.usage).toEqual(u);
});

test("a tab closed while the snapshot loads stays silent", async () => {
  const core = new FakeCore();
  core.hold = true;
  const { sync, views } = start(core);
  sync.close();
  core.takeSnapshot();
  await flush();
  expect(views).toEqual([]);
  expect(sync.current()).toBeNull();
});

// gui-agents-panel-history: событие run_usage — нарастающий счёт: в шаги прогона оно не
// входит, а счёт своего прогона обновляет.
test("a run_usage event updates its run and leaves the progress untouched", () => {
  const core = new FakeCore();
  let v = fromState(core.state("s1"));
  v = { ...v, swarm: { ...v.swarm, Runs: [{ ID: 4, State: "running" }, { ID: 5, State: "queued" }] as never } };
  v = applyEvent(v, { SessionID: "s1", Seq: 1, Kind: "run_progress", RunID: 4, RunEvent: { Kind: "stage_start", Stage: "plan", Time: "" } as never }).view;
  const withStep = v.swarm;
  v = applyEvent(v, { SessionID: "s1", Seq: 2, Kind: "run_progress", RunID: 4, RunEvent: { Kind: "run_usage", Time: "", Usage: { paid: { calls: 1, input_tokens: 10, output_tokens: 1 }, free: { calls: 0, input_tokens: 0, output_tokens: 0 } } } as never }).view;
  expect(v.swarm.Progress).toEqual(withStep.Progress);
  expect(v.swarm.Runs?.[0].Usage?.paid).toEqual({ calls: 1, input_tokens: 10, output_tokens: 1 });
  expect(v.swarm.Runs?.[1]).toEqual(withStep.Runs?.[1]);
});

test("the last actions of run agents survive a snapshot reload", async () => {
  const core = new FakeCore();
  const { sync } = start(core);
  await flush();
  core.emit({
    Kind: "run_progress",
    RunID: 4,
    RunEvent: { Kind: "agent_progress", Role: "candidate", Index: 0, Progress: { Tool: "read_file", Target: "a.go" } } as never,
  });
  expect(sync.current()!.recent["candidate:0"]).toEqual(["read_file a.go"]);
  core.emit({ Kind: "error", Notice: "encode message event: bad" });
  await flush();
  expect(core.openCalls).toBe(2);
  expect(sync.current()!.recent["candidate:0"]).toEqual(["read_file a.go"]);
});

// Сценарий 7.3: ядро запечатывает откат в начале следующего хода (turn.go, SealReverts),
// отдельного события об этом нет — плашка «можно отменить» уходит по событию хода.
test("a new turn seals the finished revert, an unfinished one stays", () => {
  const core = new FakeCore();
  const rev = { ID: 1, SessionID: "s1", Message: 3, Kind: "all", Before: "", After: "", Paths: [], State: "done", CreatedAt: "" } as history.Revert;
  const turn = { SessionID: "s1", Number: 2, State: "running", Reason: "", StartedAt: "", EndedAt: "" } as history.Turn;
  let v: SessionView = { ...fromState(core.state("s1")), revert: rev };
  v = applyEvent(v, { SessionID: "s1", Seq: v.seq + 1, Kind: "turn", Turn: turn }).view;
  expect(v.revert?.State).toBe("sealed");
  let w: SessionView = { ...fromState(core.state("s1")), revert: { ...rev, State: "applying" as history.RevertState } };
  w = applyEvent(w, { SessionID: "s1", Seq: w.seq + 1, Kind: "turn", Turn: turn }).view;
  expect(w.revert?.State).toBe("applying");
});
