import type { chat, history, run } from "../api/models";
import { applyEvent, fromState, type SessionView } from "../chat/session";
import { at, candDone, candGate, candStart, progress, reviewDone, reviewStart, runView, stage, stageUsage, T0 } from "../test/runs";
import { tstMessage, tstState, tstTurn } from "../test/state";
import { calls, compact, dialogAgents, duration, gateText, panelTree, runNodes, runTone, unrecorded, working } from "./tree";

// desktop-app «Рой в панели»: три кандидата — три строки с ракурсом, действием и контекстом.
test("three candidates make three rows with lens, action and context", () => {
  const v = runView(
    "running",
    [stage("plan", 0), stage("swarm", 30), candStart(1, "surgical", 31), candStart(2, "contract", 31), candStart(3, "boundary", 32)],
    [
      progress("candidate", 1, { Tool: "read_file", Target: "a.go", ContextUsed: 50000, Window: 200000, Condensations: 1 }),
      progress("candidate", 2, { Tool: "edit_file", Target: "b.go", ContextUsed: 12000, Window: 200000 }),
      progress("candidate", 3, { Tool: "terminal", Target: "go test ./...", ContextUsed: 0, Window: 200000 }),
    ],
  );
  const [node] = runNodes(v);
  expect(node.stage).toBe("swarm");
  const cands = node.rows.filter((r) => r.label.startsWith("Candidate"));
  expect(cands.map((r) => [r.lens, r.action, r.context.label, r.state])).toEqual([
    ["surgical", "read_file a.go", "50,000 of 200,000 · 25%", "running"],
    ["contract", "edit_file b.go", "12,000 of 200,000 · 6%", "running"],
    ["boundary", "terminal go test ./...", "Context: unknown", "running"],
  ]);
  expect(cands[0].condensations).toBe(1);
  expect(node.rows[0]).toMatchObject({ label: "Planner", state: "done", started: at(0), ended: at(30) });
  expect(working(v, [node])).toBe(3);
});

// «Агент без данных о контексте»: судья без agent_progress.
test("a judge without progress shows state and time, context and tokens unknown", () => {
  const steps = [stage("swarm", 0), candStart(1, "surgical", 0), candDone(1, 50, { input_tokens: 900, output_tokens: 80, model: "opus", lane: "paid" }), stage("judge", 60)];
  const live = runNodes(runView("running", steps, [progress("candidate", 1, { Tool: "read_file", Target: "a.go" })]))[0];
  const judge = live.rows.find((r) => r.label === "Judge")!;
  expect(judge).toMatchObject({ state: "running", started: at(60), ended: "", tokens: null, model: "" });
  expect(judge.context.known).toBe(false);
  const cand = live.rows[0];
  expect(cand).toMatchObject({ state: "done", paid: true, model: "opus", tokens: { input: 900, output: 80 }, gate: "gate passed", action: "" });
  const over = runNodes(runView("finished", [...steps, { Kind: "task_done", Time: at(90) } as unknown as run.Event], []))[0];
  expect(over.rows.find((r) => r.label === "Judge")).toMatchObject({ state: "done", ended: at(90) });
});

test("a stopped run leaves its last stage stopped and an unfinished candidate stopped", () => {
  const node = runNodes(runView("interrupted", [stage("swarm", 0), candStart(1, "surgical", 0), stage("probes", 10)], []))[0];
  expect(node.rows.map((r) => [r.label, r.state])).toEqual([
    ["Candidate 1", "stopped"],
    ["Probe author", "stopped"],
  ]);
});

test("finished runs keep no agents; other runs' progress is not mixed in", () => {
  const v = runView("running", [stage("plan", 0)], []);
  v.swarm = { ...v.swarm, Runs: [...(v.swarm.Runs ?? []), { ID: 2, State: "finished" } as unknown as history.Run] };
  const nodes = runNodes(v);
  expect(nodes.map((n) => [n.run.ID, n.rows.length])).toEqual([
    [4, 1],
    [2, 0],
  ]);
});

test("test author and repair show their progress", () => {
  const node = runNodes(
    runView("running", [stage("test_author", 0)], [progress("test_author", 1, { Tool: "write_file", Target: "x_test.go", ContextUsed: 3000, Window: 0, InputTokens: 10, OutputTokens: 2 })]),
  )[0];
  expect(node.rows[0]).toMatchObject({ label: "Test author", action: "write_file x_test.go", tokens: { input: 10, output: 2 } });
  expect(node.rows[0].context.label).toBe("3,000 tokens");
});

test("gate outcome in words", () => {
  expect(gateText({ gate_passed: false, dq: "DQ_TEST_TAMPERED", timed_out: false })).toBe("disqualified: DQ_TEST_TAMPERED");
  expect(gateText({ gate_passed: false, timed_out: true })).toBe("timed out");
  expect(gateText({ gate_passed: false, timed_out: false, gate_interrupted: true })).toBe("gate interrupted");
  expect(gateText({ gate_passed: false, timed_out: false })).toBe("gate failed");
});

test("dialog agents: orchestrator first, unknown time named unknown", () => {
  const v = fromState(
    tstState("s", {
      Agents: [
        { ID: 0, Turn: 1, Role: "orchestrator", Title: "", Model: "local", Paid: false, State: "running", Action: "", Result: "", Context: { Used: 0, Window: 0, Threshold: 0, Compacting: false }, InputTokens: 0, OutputTokens: 0, StartedAt: "0001-01-01T00:00:00Z", EndedAt: "0001-01-01T00:00:00Z" },
        { ID: 7, Turn: 1, Role: "explore", Title: "find the limiter", Model: "local", Paid: false, State: "limit", Action: "", Result: "", Context: { Used: 10, Window: 100, Threshold: 70, Compacting: false }, InputTokens: 5, OutputTokens: 1, StartedAt: T0, EndedAt: at(5) },
      ],
    }),
  );
  const rows = dialogAgents(v);
  expect(rows.map((r) => [r.label, r.state, r.agent])).toEqual([
    ["Orchestrator", "running", undefined],
    ["Explorer", "done", 7],
  ]);
  expect(duration(rows[0].started, rows[0].ended, Date.now())).toBe("unknown");
  expect(duration(rows[1].started, rows[1].ended, 0)).toBe("5s");
});

test("durations read as seconds, minutes and hours", () => {
  const now = Date.parse(T0);
  expect(duration(at(-65), "", now)).toBe("1m 05s");
  expect(duration(at(-3725), "", now)).toBe("1h 02m");
  expect(duration(at(10), "", now)).toBe("0s");
});

test("the window remembers the last actions of a run agent", () => {
  let v = runView("running", [stage("swarm", 0), candStart(1, "surgical", 0)], []);
  const ev = (seq: number, tool: string, target: string) => ({ SessionID: "s", Seq: seq, Kind: "run_progress", RunID: 4, RunEvent: progress("candidate", 1, { Tool: tool, Target: target }) });
  const acts = [["read_file", "a.go"], ["read_file", "a.go"], ["edit_file", "a.go"], ["terminal", "go test"], ["read_file", "b.go"], ["read_file", "c.go"], ["read_file", "d.go"]];
  acts.forEach(([t, g], i) => {
    v = applyEvent(v, ev(i + 1, t, g) as never).view;
  });
  expect(v.recent["candidate:1"]).toEqual(["edit_file a.go", "terminal go test", "read_file b.go", "read_file c.go", "read_file d.go"]);
  // Повтор того же действия подряд — одна запись.
  let w = runView("running", [stage("swarm", 0), candStart(1, "surgical", 0)], []);
  w = applyEvent(w, ev(1, "read_file", "a.go") as never).view;
  w = applyEvent(w, ev(2, "read_file", "a.go") as never).view;
  expect(w.recent["candidate:1"]).toEqual(["read_file a.go"]);
  expect(runNodes(v, v.recent)[0].rows[0].recent).toHaveLength(5);
});

// Номера кандидатов в событиях — с 1, как c1, c2 в отчёте и у fibe run; кандидаты
// стартуют в любом порядке (живой прогон 5.6: сначала c2, потом c1).
test("candidates are numbered as in the report and listed by number", () => {
  const node = runNodes(runView("running", [stage("swarm", 0), candStart(2, "contract", 0), candStart(1, "surgical", 0)], []))[0];
  expect(node.rows.map((r) => [r.label, r.lens])).toEqual([
    ["Candidate 1", "surgical"],
    ["Candidate 2", "contract"],
  ]);
});

// desktop-app «Ревьюеры в панели»: строка на ревьюера с именем профиля и состоянием.
test("two reviewers make two rows with the profile and the state of each", () => {
  const steps = [stage("review", 0), reviewStart(1, "glm", 0), reviewStart(2, "opus", 0)];
  const live = runNodes(runView("running", steps, [progress("reviewer", 1, { Tool: "read_file", Target: "calc.go", ContextUsed: 3000, Window: 200000 })]))[0];
  expect(live.rows.map((r) => [r.label, r.state, r.action, r.context.known])).toEqual([
    ["Reviewer glm", "running", "read_file calc.go", true],
    ["Reviewer opus", "running", "", false],
  ]);
  const part = runNodes(
    runView("running", [
      ...steps,
      reviewDone(2, 1, { profile: "opus", state: "skipped", reason: "paid call budget exhausted" }),
      reviewDone(1, 20, { profile: "glm", model: "glm-5", verdict: "concerns", findings: [{ severity: "low", text: "x" }], input_tokens: 900, output_tokens: 80 }),
    ], []),
  )[0];
  expect(part.rows[0]).toMatchObject({ state: "done", model: "glm-5", paid: true, ended: at(20), tokens: { input: 900, output: 80 }, gate: "concerns: 1 low" });
  expect(part.rows[1]).toMatchObject({ state: "stopped", gate: "skipped: paid call budget exhausted" });
  expect(runNodes(runView("interrupted", steps, []))[0].rows.map((r) => r.state)).toEqual(["stopped", "stopped"]);
});

// agent-models, desktop-app «Модель видна во время работы».
test("every swarm agent names its model and lane from the start, and its tokens after the answer", () => {
  const steps = [
    stage("plan", 0, "opus", true),
    stageUsage("plan", 8, 100, 10),
    stageUsage("plan", 9, 200, 20),
    stage("test_author", 10, "qwen"),
    stageUsage("test_author", 19, 30, 3),
    stage("swarm", 20),
    candStart(1, "surgical", 21, "qwen"),
    candStart(9, "contract", 21, "opus", true),
    stage("judge", 30, "opus", true),
    stageUsage("judge", 39, 500, 40),
    stage("repair", 40, "qwen"),
    candDone(12, 49, { model: "qwen", input_tokens: 70, output_tokens: 7 }),
    stage("judge", 50, "opus", true),
  ];
  const node = runNodes(runView("running", steps, []))[0];
  expect(node.rows.map((r) => [r.label, r.model, r.paid, r.tokens])).toEqual([
    ["Planner", "opus", true, { input: 200, output: 20 }],
    ["Test author", "qwen", false, { input: 30, output: 3 }],
    ["Candidate 1", "qwen", false, null],
    ["Candidate 9", "opus", true, null],
    ["Judge", "opus", true, { input: 500, output: 40 }],
    ["Repair", "qwen", false, { input: 70, output: 7 }],
    ["Judge", "opus", true, null], // второй судья чужих токенов не берёт
  ]);
  expect(new Set(node.rows.map((r) => r.key)).size).toBe(node.rows.length);
});

test("a reviewer names the model of its start until its result names another", () => {
  const start = { ...reviewStart(1, "glm", 1), Model: "stand-default", Paid: true } as run.Event;
  const row = (steps: run.Event[]) => runNodes(runView("running", [stage("review", 0), start, ...steps], []))[0].rows[0];
  expect(row([])).toMatchObject({ model: "stand-default", paid: true });
  expect(row([reviewDone(1, 5, { model: "glm-5", lane: "free" })])).toMatchObject({ model: "glm-5", paid: false });
});

test("each test author attempt shows only its own progress", () => {
  const local = progress("test_author", 1, { Tool: "edit_file", Target: "a_test.go", ContextUsed: 30000, Window: 40000, InputTokens: 900, OutputTokens: 90 });
  const steps = [stage("test_author", 0, "qwen"), stage("test_author", 10, "opus", true)];
  const rows = (agents: run.Event[], more: run.Event[] = []) => runNodes(runView("running", [...steps, ...more], agents))[0].rows;
  // Платная попытка хода не сообщает: чужого действия, контекста и токенов в её строке нет.
  expect(rows([local])[1]).toMatchObject({ model: "opus", state: "running", action: "", tokens: null, condensations: null });
  expect(rows([local])[1].context).toEqual(rows([])[1].context);
  expect(rows([local], [stage("swarm", 20)])[1].tokens).toBeNull();
  // И наоборот: ход второй попытки не достаётся первой.
  const second = { ...local, Index: 2 } as run.Event;
  expect(rows([second])[0].tokens).toBeNull();
  expect(rows([second])[1]).toMatchObject({ action: "edit_file a_test.go", tokens: { input: 900, output: 90 } });
});

// serial-commands, desktop-app «Ожидание очереди кандидатом».
test("a candidate names its wait for a command, for the check, and the running check", () => {
  const row = (steps: run.Event[], agents: run.Event[]) => {
    const a = runNodes(runView("running", [stage("swarm", 0), candStart(2, "contract", 1), ...steps], agents))[0].rows[0];
    return [a.action, a.queue];
  };
  const command = (Waiting: boolean) => progress("candidate", 2, { Tool: "terminal", Target: "make check", Waiting });
  expect(row([], [command(true)])).toEqual(["waiting for its turn: make check", "waiting for its turn: make check"]);
  expect(row([], [command(false)])).toEqual(["terminal make check", ""]);
  // Гейт новее хода агента; событие другого кандидата строку не меняет.
  expect(row([candGate(2, 5, true)], [command(false)])).toEqual(["waiting to run the check", "waiting to run the check"]);
  expect(row([candGate(2, 5, true), candGate(1, 6)], [])[0]).toBe("waiting to run the check");
  expect(row([candGate(2, 5, true), candGate(2, 9)], [command(false)])).toEqual(["running the check", "running the check"]);
  expect(row([candGate(2, 5), candDone(2, 9, {})], [command(false)])).toEqual(["", ""]);
  // Прогон остановлен до итога: кандидат больше ничего не ждёт.
  const stopped = runNodes(runView("stopped", [stage("swarm", 0), candStart(2, "contract", 1), candGate(2, 5, true)], []))[0].rows[0];
  expect([stopped.state, stopped.action, stopped.queue]).toEqual(["stopped", "", ""]);
});
// ——— Дерево панели: верх и история (desktop-app «Панель агентов»).

const ctx0 = { Used: 0, Window: 0, Threshold: 0, Compacting: false };
const ag = (over: Partial<chat.AgentState>): chat.AgentState => ({
  ID: 7, Turn: 1, Role: "explore", Title: "find commands", Model: "qwen", Paid: false, State: "running", Action: "", Result: "",
  Context: ctx0, InputTokens: 0, OutputTokens: 0, StartedAt: T0, EndedAt: "", ...over,
});
const sw = (runs: history.Run[]): chat.SwarmState => ({ Slider: "balanced", Ceilings: null, Unavailable: "", Proposals: null, Progress: null, Runs: runs });
const r4 = (over: Record<string, unknown>): history.Run => ({ ID: 4, SessionID: "s", State: "finished", CreatedAt: T0, ...over } as unknown as history.Run);
const view = (over: Partial<chat.State>): SessionView => fromState(tstState("s", over));

// «Запрос закончился»: запрос с двумя закончившими субагентами — первый в истории,
// субагенты под ним, верх говорит, что ничего не работает.
test("a finished request heads the history with its finished subagents under it", () => {
  const t = panelTree(
    view({
      Turns: [tstTurn(1, "done", { StartedAt: at(0), EndedAt: at(50), Model: "opus", Paid: true })],
      Messages: [
        tstMessage(1, "user", "add an install section", { Turn: 1 }),
        tstMessage(2, "assistant", "done", { Turn: 1, InputTokens: 100, CachedTokens: 50, OutputTokens: 20 }),
      ],
      Agents: [ag({ ID: 0, Turn: 1, Role: "orchestrator", State: "done", StartedAt: at(0), EndedAt: at(50) }), ag({ ID: 7, Turn: 1, State: "done", EndedAt: at(20) }), ag({ ID: 8, Turn: 1, State: "done", EndedAt: at(30) })],
    }),
  );
  expect(t.active).toEqual({ request: null, subs: [], runs: [] });
  expect(t.history).toHaveLength(1);
  const g = t.history[0];
  expect(g.kind).toBe("group");
  if (g.kind !== "group") return;
  expect(g.request.text).toBe("add an install section");
  expect(g.request.state).toBe("done");
  expect(g.request.model).toBe("opus");
  expect(g.request.paid).toBe(true);
  expect(g.request.tokens).toEqual({ input: 150, output: 20 });
  expect(g.subs.map((s) => [s.key, s.state])).toEqual([
    ["agent:7", "done"],
    ["agent:8", "done"],
  ]);
  expect(g.runs).toEqual([]);
});

// «Субагент закончил раньше запроса»: закончивший — первый в истории, второй сверху под запросом.
test("a subagent that finished before its request goes to history alone", () => {
  const t = panelTree(
    view({
      Turns: [tstTurn(1, "running", { StartedAt: at(0) })],
      Messages: [tstMessage(1, "user", "readme please", { Turn: 1 })],
      Agents: [ag({ ID: 0, Turn: 1, Role: "orchestrator", State: "running", StartedAt: at(0) }), ag({ ID: 7, Turn: 1, State: "done", EndedAt: at(10) }), ag({ ID: 8, Turn: 1, State: "running" })],
    }),
  );
  expect(t.active.request?.text).toBe("readme please");
  expect(t.active.subs.map((s) => s.key)).toEqual(["agent:8"]);
  expect(t.history.map((h) => h.kind)).toEqual(["sub"]);
  if (t.history[0].kind !== "sub") return;
  expect(t.history[0].row.key).toBe("agent:7");
});

// «Прогон дольше запроса»: прогон идущего запроса — сверху; после окончания — под запросом,
// а запрос — на первое место в истории.
test.each([0, 1])("an orchestrated run (card %i) stays on top until it ends, then joins its request", (Card) => {
  const turns = [tstTurn(1, "done", { StartedAt: at(0), EndedAt: at(10) })];
  const msgs = [tstMessage(1, "user", "fix the swarm", { Turn: 1, CreatedAt: at(0) })];
  const running = view({
    Turns: turns, Messages: msgs,
    Swarm: sw([r4({ FromModel: true, Card, State: "running", CreatedAt: at(5), StartedAt: at(6) })]),
  });
  let t = panelTree(running);
  expect(t.active.request).toBeNull();
  expect(t.active.runs.map((r) => [r.key, r.state])).toEqual([["run:4", "running"]]);
  expect(t.history.map((h) => h.kind)).toEqual(["group"]);

  const done = view({
    Turns: turns, Messages: msgs,
    Swarm: sw([r4({ FromModel: true, Card, State: "finished", Status: "READY_FOR_REVIEW", CreatedAt: at(5), StartedAt: at(6), EndedAt: at(30), Task: "fix the swarm", RunDir: "/runs/4", PaidCalls: 7 })]),
  });
  t = panelTree(done);
  expect(t.active.runs).toEqual([]);
  expect(t.history).toHaveLength(1);
  const g = t.history[0];
  expect(g.kind).toBe("group");
  if (g.kind !== "group") return;
  expect(g.request.text).toBe("fix the swarm");
  expect(g.runs.map((r) => [r.key, r.state, r.status])).toEqual([["run:4", "finished", "READY_FOR_REVIEW"]]);
  // Порядок группы — по последнему окончанию в ней: прогон окончился позже запроса.
  expect(g.at).toBe(Date.parse(at(30)));
});

// «Прошлые запросы после перезапуска»: три законченных запроса — три строки, новые сверху.
test("three finished requests form three history rows, newest first", () => {
  const t = panelTree(
    view({
      Turns: [
        tstTurn(1, "done", { StartedAt: at(0), EndedAt: at(10) }),
        tstTurn(2, "done", { StartedAt: at(10), EndedAt: at(60) }),
        tstTurn(3, "done", { StartedAt: at(60), EndedAt: at(70) }),
      ],
      Messages: [tstMessage(1, "user", "one", { Turn: 1 }), tstMessage(2, "user", "two", { Turn: 2 }), tstMessage(3, "user", "three", { Turn: 3 })],
    }),
  );
  expect(t.active.request).toBeNull();
  expect(t.history.map((h) => (h.kind === "group" ? h.request.text : "?"))).toEqual(["three", "two", "one"]);
});

// «Прогон по кнопке»: прогон без карточки — отдельная строка истории, не под запросом.
test("a run started by the button stands in history on its own", () => {
  const t = panelTree(
    view({
      Turns: [tstTurn(1, "done", { StartedAt: at(0), EndedAt: at(10) })],
      Messages: [tstMessage(1, "user", "readme", { Turn: 1 })],
      Swarm: sw([r4({ FromModel: false, Card: 0, State: "finished", StartedAt: at(6), EndedAt: at(70) })]),
    }),
  );
  // Прогон — первая строка истории; запрос хода 1 — отдельной группой, без прогонов.
  expect(t.history.map((h) => h.kind)).toEqual(["run", "group"]);
  if (t.history[0].kind !== "run") return;
  expect(t.history[0].row.key).toBe("run:4");
});

// «Отклонённый прогон»: отклонённого прогона в панели нет.
test("a rejected run is nowhere in the panel", () => {
  const t = panelTree(view({ Swarm: sw([r4({ FromModel: true, Card: 1, State: "rejected", StartedAt: at(1), EndedAt: at(2) })]) }));
  expect(t.active.runs).toEqual([]);
  expect(t.history).toEqual([]);
});

// «Запрос убран откатом»: оба убранных откатом запроса остаются в истории с пометкой.
test("reverted requests stay in history marked", () => {
  const t = panelTree(
    view({
      Turns: [
        tstTurn(1, "stopped", { StartedAt: at(0), EndedAt: at(10) }),
        tstTurn(2, "stopped", { StartedAt: at(10), EndedAt: at(30) }),
      ],
      Messages: [tstMessage(1, "user", "first", { Turn: 1, RevertedBy: 9 }), tstMessage(2, "user", "second", { Turn: 2, RevertedBy: 9 })],
    }),
  );
  expect(t.history.map((h) => (h.kind === "group" ? [h.request.text, h.request.reverted] : []))).toEqual([
    ["second", true],
    ["first", true],
  ]);
});

// «Запрос из одной картинки»: текст запроса — Image; текст вместе с картинкой — текст.
test("a request of images only is named Image", () => {
  const shots = [{ type: "image", image: "a" }, { type: "image", image: "b" }];
  const v = view({
    Turns: [tstTurn(1, "done", { StartedAt: at(0), EndedAt: at(10) })],
    Messages: [{ ...tstMessage(1, "user", ""), Turn: 1, Content: shots } as never],
  });
  const g = panelTree(v).history[0];
  expect(g.kind === "group" && g.request.text).toBe("Image");
  const mixed = { ...tstMessage(1, "user", "look", { Turn: 1 }), Content: [{ type: "image", image: "a" }, { type: "text", text: "look" }] } as never;
  const v2 = view({ Turns: [tstTurn(1, "done", { StartedAt: at(0), EndedAt: at(10) })], Messages: [mixed] });
  const g2 = panelTree(v2).history[0];
  expect(g2.kind === "group" && g2.request.text).toBe("look");
});

// «Запрос ждёт ответа»: состояние идущего запроса — из view.agents[0].
test("a waiting request stays on top with the waiting state", () => {
  const t = panelTree(
    view({
      Turns: [tstTurn(1, "running", { StartedAt: at(0) })],
      Messages: [tstMessage(1, "user", "which scope?", { Turn: 1 })],
      Agents: [ag({ ID: 0, Turn: 1, Role: "orchestrator", State: "waiting", Action: "", StartedAt: at(0) })],
    }),
  );
  expect(t.active.request?.state).toBe("waiting");
  expect(t.active.request?.label).toBe("Orchestrator");
  expect(t.history).toEqual([]);
});

// Прогон, предложенный оркестратором, привязывается к последнему ходу, начатому не
// позже его карточки; proposed стоит сверху с состоянием ожидания.
test("a proposed run binds to the turn that started before its card", () => {
  const t = panelTree(
    view({
      Turns: [
        tstTurn(1, "done", { StartedAt: at(0), EndedAt: at(10) }),
        tstTurn(2, "running", { StartedAt: at(20) }),
      ],
      Swarm: sw([r4({ FromModel: true, Card: 5, State: "proposed", CreatedAt: at(15) })]),
    }),
  );
  expect(t.active.runs.map((r) => [r.key, r.state])).toEqual([["run:4", "proposed"]]);
  // Карточка (at(15)) старше начала хода 2: когда прогон закончится, он встанет под запрос хода 1.
  const done = panelTree(
    view({
      Turns: [
        tstTurn(1, "done", { StartedAt: at(0), EndedAt: at(10) }),
        tstTurn(2, "done", { StartedAt: at(20), EndedAt: at(80) }),
      ],
      Swarm: sw([r4({ FromModel: true, Card: 5, State: "finished", CreatedAt: at(15), EndedAt: at(90) })]),
    }),
  );
  const gs = done.history.flatMap((h) => (h.kind === "group" ? [h as { request: { key: string }; runs: { key: string }[] }] : []));
  expect(gs.find((g) => g.runs.length > 0)?.request.key).toBe("turn:1");
});

// Порядок истории — по времени последнего окончания в группе, новое сверху.
test("history is ordered by the last end of each group", () => {
  const t = panelTree(
    view({
      Turns: [
        tstTurn(1, "done", { StartedAt: at(0), EndedAt: at(40) }),
        tstTurn(2, "done", { StartedAt: at(40), EndedAt: at(50) }),
      ],
      Swarm: sw([r4({ FromModel: true, Card: 1, State: "finished", CreatedAt: at(5), EndedAt: at(70) })]),
    }),
  );
  // Группа хода 1 закончилась прогоном в at(70) — она первая.
  const first = t.history[0];
  expect(first.kind).toBe("group");
  expect(first.kind === "group" && first.request.key).toBe("turn:1");
});

// desktop-app «Сокращённые числа»: от тысячи — целые тысячи (от 10k) или один знак,
// от миллиона — один знак; граница 999 999 не даёт 1000k.
test("compact numbers: 412k and 1.9M, one decimal below 10k, no 1000k at the border", () => {
  expect(compact(412300)).toBe("412k");
  expect(compact(1900000)).toBe("1.9M");
  expect(compact(1234)).toBe("1.2k");
  expect(compact(1500)).toBe("1.5k");
  expect(compact(1000)).toBe("1k");
  expect(compact(10000)).toBe("10k");
  expect(compact(999)).toBe("999");
  expect(compact(999999)).toBe("999k");
  expect(compact(2000000)).toBe("2M");
});

test("calls are counted in words: one call, two calls", () => {
  expect(calls(1)).toBe("1 call");
  expect(calls(2)).toBe("2 calls");
  expect(calls(0)).toBe("0 calls");
});

// desktop-app «Прогоны без счёта».
test("unrecorded runs are named: one run, two runs", () => {
  expect(unrecorded(1)).toBe("Tokens of 1 earlier run were not recorded");
  expect(unrecorded(2)).toBe("Tokens of 2 earlier runs were not recorded");
});

// Служебные заметки ядра (итоги роя, откаты) дописываются к сообщению пользователя
// отдельными text-блоками: в название запроса идёт только первый текст.
test("the request text is the first text block, service notes do not join it", () => {
  const msgs = (content: unknown[]) =>
    view({
      Turns: [tstTurn(1, "done", { StartedAt: at(0), EndedAt: at(10) })],
      Messages: [{ ...tstMessage(1, "user", ""), Turn: 1, Content: content } as never],
    });
  const text = (v: SessionView) => {
    const g = panelTree(v).history[0];
    return g.kind === "group" ? g.request.text : "";
  };
  expect(text(msgs([{ type: "text", text: "readme" }, { type: "text", text: "the swarm finished: READY_FOR_REVIEW" }]))).toBe("readme");
  expect(text(msgs([{ type: "image", image: "a" }, { type: "text", text: "look" }, { type: "text", text: "reverted" }]))).toBe("look");
});

// Цвет законченного прогона определяется только своей строкой: статус с победителем —
// зелёный, failed — красный, остальное — обычное.
test("runTone colors a finished run by its own state and status", () => {
  expect(runTone({ state: "finished", status: "READY_FOR_REVIEW" })).toBe("ok");
  expect(runTone({ state: "finished", status: "READY_FOR_REVIEW_UNJUDGED" })).toBe("ok");
  expect(runTone({ state: "failed", status: "" })).toBe("failed");
  expect(runTone({ state: "finished", status: "JUDGE_UNAVAILABLE" })).toBe("");
  expect(runTone({ state: "running", status: "" })).toBe("");
});
test("a paid fallback corrects tests without changing candidate time or calls", () => {
  const events = [
    stage("test_author", 0, "terra", true), stage("swarm", 2), candStart(1, "surgical", 3),
    candDone(1, 4, { gate_passed: false }), { ...stage("test_author", 5, "astra", true), Fix: true, Fallback: true },
    { ...stageUsage("test_author", 6, 120, 50), Accepted: true }, stage("recheck", 7), candDone(1, 10, {}),
  ];
  const rows = runNodes(runView("running", events, []))[0].rows;
  expect(rows).toHaveLength(3);
  expect(rows[1]).toMatchObject({ ended: at(4), gate: "gate passed" });
  expect(rows[2]).toMatchObject({ label: "Test author · fallback fix", paid: true, model: "astra", gate: "accepted", tokens: { input: 120, output: 50 } });
});

test("recheck shows queue and gate progress without losing the original finish", () => {
  const steps = [stage("swarm", 0), candStart(1, "contract", 1), candDone(1, 2, { gate_passed: false }), stage("recheck", 3)];
  const row = () => runNodes(runView("running", steps, []))[0].rows[0];
  steps.push(candGate(1, 4, true));
  expect(row()).toMatchObject({ state: "running", ended: at(2), gate: "gate failed", queue: "waiting to run the check" });
  steps.push(candGate(1, 5));
  expect(row().action).toBe("running the check");
  steps.push(candDone(1, 6, {}));
  expect(row()).toMatchObject({ state: "done", ended: at(2), gate: "gate passed", queue: "", action: "" });
});
