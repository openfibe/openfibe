import type { history, run } from "../api/models";
import { applyEvent, fromState } from "../chat/session";
import { at, candDone, candGate, candStart, progress, reviewDone, reviewStart, runView, stage, stageUsage, T0 } from "../test/runs";
import { tstState } from "../test/state";
import { dialogAgents, duration, gateText, runNodes, working } from "./tree";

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
