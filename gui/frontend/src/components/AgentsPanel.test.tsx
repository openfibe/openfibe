import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import type { chat, history } from "../api/models";
import { applyEvent, fromState, type SessionView } from "../chat/session";
import { fakeBackend } from "../test/fakeBackend";
import { at, candDone, candStart, progress, runView, stage } from "../test/runs";
import { tstMessage, tstState, tstTurn } from "../test/state";
import type { OpenRun } from "../swarm/SwarmCard";
import { tstSpend, tstUsage } from "../test/state";
import { feedItems } from "../feed/items";
import { AgentsPanel } from "./AgentsPanel";

const ctx = (Used = 0, Window = 0) => ({ Used, Window, Threshold: 0, Compacting: false });

function agent(over: Partial<chat.AgentState> = {}): chat.AgentState {
  return {
    ID: 0, Turn: 1, Role: "orchestrator", Title: "", Model: "local", Paid: false, State: "running", Action: "", Result: "",
    Context: ctx(), InputTokens: 0, OutputTokens: 0, StartedAt: at(0), EndedAt: "0001-01-01T00:00:00Z", ...over,
  };
}

// Завершившийся субагент закончившегося запроса.
const doneSub = (id: number, title: string, over: Partial<chat.AgentState> = {}): chat.AgentState =>
  agent({ ID: id, Role: "explore", Title: title, State: "done", EndedAt: at(20), InputTokens: 1200, OutputTokens: 90, ...over });

function show(v: SessionView, chatOver: Record<string, unknown> = {}, onOpenRun?: OpenRun) {
  const b = fakeBackend({ chat: chatOver });
  const r = render(
    <BackendContext.Provider value={b}>
      <AgentsPanel view={v} onOpenRun={onOpenRun} />
    </BackendContext.Provider>,
  );
  return { b, ...r };
}

// desktop-app «Запрос закончился»: запрос с двумя закончившими субагентами — первый
// в истории, оба под ним, верх говорит, что ничего не работает.
test("a finished request heads the history with its subagents under it and the top says nothing runs", () => {
  const v = fromState(
    tstState("s", {
      Turns: [tstTurn(1, "done", { StartedAt: at(0), EndedAt: at(50), Model: "opus", Paid: true })],
      Messages: [tstMessage(1, "user", "add an install section", { Turn: 1 })],
      Agents: [agent({ State: "done", StartedAt: at(0), EndedAt: at(50) }), doneSub(6, "list the callers"), doneSub(7, "find commands")],
    }),
  );
  show(v);
  expect(screen.getByText("Nothing is running")).toBeTruthy();
  const history = within(screen.getByRole("list", { name: "Finished" }));
  const items = history.getAllByRole("listitem");
  expect(items[0].textContent).toContain("add an install section");
  expect(items[1].textContent).toContain("list the callers");
  expect(items[2].textContent).toContain("find commands");
  expect(items[0].textContent).toContain("finished");
});

// «Субагент закончил раньше запроса»: закончивший — первым в истории, работающий сверху.
test("a subagent that finished before its request goes to history while the request works", () => {
  const v = fromState(
    tstState("s", {
      Turns: [tstTurn(1, "running", { StartedAt: at(0) })],
      Messages: [tstMessage(1, "user", "readme please", { Turn: 1 })],
      Agents: [agent({ StartedAt: at(0) }), doneSub(6, "list the callers"), agent({ ID: 7, Role: "explore", Title: "find commands", State: "running", Action: "read_file a.go" })],
    }),
  );
  show(v);
  const top = within(screen.getByRole("list", { name: "Active agents" }));
  expect(top.getAllByRole("listitem")[1].textContent).toContain("find commands");
  expect(top.getByTitle("read_file a.go").textContent?.trim()).toBe("read_file a.go");
  const items = within(screen.getByRole("list", { name: "Finished" })).getAllByRole("listitem");
  expect(items[0].textContent).toContain("list the callers");
});

// «Подробности агента»: поручение, ход работы и ответ, только чтение; подробности —
// под выбранной строкой, внутри её li.
test("a finished subagent shows its task, work and answer read-only under its row", async () => {
  const transcript = {
    model: "small",
    messages: [
      { role: "user", content: "list the callers" },
      { role: "assistant", content: [{ type: "tool_use", name: "grep", input: { pattern: "Limit(" } }] },
      { role: "user", content: [{ type: "tool_result", content: "a.go:3\nb.go:9" }] },
    ],
  };
  const { b } = show(
    fromState(tstState("s", { Turns: [tstTurn(1, "done", { StartedAt: at(0), EndedAt: at(50) })], Messages: [tstMessage(1, "user", "ask", { Turn: 1 })], Agents: [agent({ State: "done" }), doneSub(6, "list the callers", { Result: "three callers" })] })),
    { AgentTranscript: vi.fn().mockResolvedValue(transcript) },
  );
  await userEvent.click(screen.getByRole("button", { name: "Explorer: list the callers" }));
  const details = screen.getByRole("region", { name: "Agent details" });
  expect(details.closest("li")!.textContent).toContain("list the callers");
  expect(details.textContent).toContain("Task: list the callers");
  expect(details.textContent).toContain("three callers");
  const work = await within(details).findByRole("list", { name: "Transcript" });
  expect(work.textContent).toContain('grep {"pattern":"Limit("}');
  expect(work.textContent).toContain("b.go:9");
  expect(b.chat.AgentTranscript).toHaveBeenCalledWith("s", 6);
  expect(details.querySelectorAll("input, textarea, [contenteditable]")).toHaveLength(0);
});

test("a working subagent shows what it does now; its transcript waits for the end", async () => {
  const { b } = show(fromState(tstState("s", { Turns: [tstTurn(1, "running", { StartedAt: at(0) })], Agents: [agent(), agent({ ID: 5, Role: "explore", Title: "where is the limiter", State: "running", Action: "read_file internal/x/a.go", Model: "small" })] })));
  await userEvent.click(screen.getByRole("button", { name: "Explorer: where is the limiter" }));
  const details = screen.getByRole("region", { name: "Agent details" });
  expect(details.textContent).toContain("Now: read_file internal/x/a.go");
  expect(details.textContent).toContain("The full transcript appears when the agent finishes.");
  expect(b.chat.AgentTranscript).not.toHaveBeenCalled();
  await userEvent.click(screen.getByRole("button", { name: "Explorer: where is the limiter" }));
  expect(screen.queryByRole("region", { name: "Agent details" })).toBeNull();
});

test("long tool output in a transcript is cut", async () => {
  const long = "x".repeat(5000);
  show(
    fromState(tstState("s", { Turns: [tstTurn(1, "done", { StartedAt: at(0), EndedAt: at(50) })], Messages: [tstMessage(1, "user", "ask", { Turn: 1 })], Agents: [agent({ State: "done" }), doneSub(6, "list the callers")] })),
    { AgentTranscript: vi.fn().mockResolvedValue({ messages: [{ role: "user", content: [{ type: "tool_result", content: long }] }] }) },
  );
  await userEvent.click(screen.getByRole("button", { name: "Explorer: list the callers" }));
  const work = await screen.findByRole("list", { name: "Transcript" });
  expect(work.textContent!.length).toBeLessThan(2100);
  expect(work.textContent).toContain("…");
});

test("a transcript in an unknown format is shown as it is", async () => {
  show(
    fromState(tstState("s", { Turns: [tstTurn(1, "done", { StartedAt: at(0), EndedAt: at(50) })], Messages: [tstMessage(1, "user", "ask", { Turn: 1 })], Agents: [agent({ State: "done" }), doneSub(6, "list the callers")] })),
    { AgentTranscript: vi.fn().mockResolvedValue(["plain answer"]) },
  );
  await userEvent.click(screen.getByRole("button", { name: "Explorer: list the callers" }));
  expect(await screen.findByText(/plain answer/)).toBeTruthy();
});

// «Законченный прогон»: задача, вызовы и токены по полосам, кнопка отчёта.
test("a finished run shows its task, lanes and a button that opens the report", async () => {
  const onOpenRun = vi.fn() as unknown as OpenRun;
  const run = { ID: 4, SessionID: "s", Card: 0, State: "finished", Status: "READY_FOR_REVIEW", Task: "fix the swarm", StartedAt: at(0), EndedAt: at(842), RunDir: "/runs/4", TaskID: "t4", PaidCalls: 7, Usage: { paid: { calls: 7, input_tokens: 412300, output_tokens: 18000 }, free: { calls: 3, input_tokens: 900, output_tokens: 80 } } } as unknown as history.Run;
  const v = fromState(tstState("s", { Swarm: { Slider: "balanced", Ceilings: null, Unavailable: "", Proposals: null, Progress: null, Runs: [run] } }));
  show(v, {}, onOpenRun);
  const row = screen.getByRole("button", { name: /Swarm run #4/ }).closest("li")!;
  expect(row.textContent).toContain("READY_FOR_REVIEW");
  expect(row.textContent).toMatch(/14m 02s/);
  await userEvent.click(screen.getByRole("button", { name: /Swarm run #4/ }));
  const details = screen.getByRole("region", { name: "Agent details" });
  expect(details.textContent).toContain("fix the swarm");
  expect(details.textContent).toContain("Paid 7 calls");
  expect(details.textContent).toContain("Free 3 calls");
  const open = within(details).getByRole("button", { name: "Open report" });
  await userEvent.click(open);
  expect(onOpenRun).toHaveBeenCalledWith("t4");
});

// Прогон без счёта: известные платные вызовы и слова о записанных токенах.
test("a finished run without usage names its paid calls and that tokens were not recorded", async () => {
  const run = { ID: 4, SessionID: "s", State: "finished", StartedAt: at(0), EndedAt: at(60), PaidCalls: 3 } as unknown as history.Run;
  const v = fromState(tstState("s", { Swarm: { Slider: "balanced", Ceilings: null, Unavailable: "", Proposals: null, Progress: null, Runs: [run] } }));
  show(v);
  await userEvent.click(screen.getByRole("button", { name: /Swarm run #4/ }));
  const details = screen.getByRole("region", { name: "Agent details" });
  expect(details.textContent).toContain("3 paid calls");
  expect(details.textContent).toContain("tokens were not recorded");
  expect(within(details).queryByRole("button", { name: "Open report" })).toBeNull();
});

// «Запрос убран откатом»: пометка об откате на строке запроса.
test("a reverted request is marked in history", () => {
  const v = fromState(
    tstState("s", {
      Turns: [tstTurn(1, "stopped", { StartedAt: at(0), EndedAt: at(10) })],
      Messages: [tstMessage(1, "user", "old request", { Turn: 1, RevertedBy: 9 })],
    }),
  );
  show(v);
  expect(within(screen.getByRole("list", { name: "Finished" })).getByText("old request").closest("li")!.textContent).toContain("reverted");
});

// «Запрос из одной картинки».
test("a request of images only is named Image", () => {
  const v = fromState(
    tstState("s", {
      Turns: [tstTurn(1, "done", { StartedAt: at(0), EndedAt: at(10) })],
      Messages: [{ ...tstMessage(1, "user", ""), Turn: 1, Content: [{ type: "image", image: "a" }] } as never],
    }),
  );
  show(v);
  expect(within(screen.getByRole("list", { name: "Finished" })).getByText("Image")).toBeTruthy();
});

// «Запрос ждёт ответа».
test("a waiting request stays on top with the waiting state", () => {
  const v = fromState(
    tstState("s", {
      Turns: [tstTurn(1, "running", { StartedAt: at(0) })],
      Messages: [tstMessage(1, "user", "which scope?", { Turn: 1 })],
      Agents: [agent({ State: "waiting", StartedAt: at(0) })],
    }),
  );
  show(v);
  const top = within(screen.getByRole("list", { name: "Active agents" })).getAllByRole("listitem")[0];
  expect(top.textContent).toContain("waiting for you");
  expect(top.textContent).toContain("which scope?");
});

// Подробности запроса: полный текст и причина остановки.
test("a request's details show the full text and the stop reason", async () => {
  const long = "y".repeat(300);
  const v = fromState(
    tstState("s", {
      Turns: [tstTurn(1, "stopped", { StartedAt: at(0), EndedAt: at(10), Reason: "stopped by the user" })],
      Messages: [tstMessage(1, "user", long, { Turn: 1 })],
    }),
  );
  show(v);
  await userEvent.click(screen.getByRole("button", { name: /old|y{10}/ }));
  const details = screen.getByRole("region", { name: "Agent details" });
  expect(details.textContent).toContain("stopped by the user");
  expect(details.textContent).toContain(long);
});

// desktop-app «Рой в панели» и «Подробности кандидата».
test("candidates of a running swarm: lens, recent actions, then the gate result", async () => {
  let v = runView("running", [stage("swarm", 0), candStart(1, "surgical", 0), candStart(2, "contract", 0), candStart(3, "boundary", 0)], [
    progress("candidate", 1, { Tool: "read_file", Target: "a.go", ContextUsed: 1000, Window: 10000 }),
    progress("candidate", 2, { Tool: "edit_file", Target: "b.go", ContextUsed: 2000, Window: 10000 }),
    progress("candidate", 3, { Tool: "terminal", Target: "go test", ContextUsed: 3000, Window: 10000 }),
  ]);
  v = { ...v, recent: { "candidate:1": ["read_file x.go", "read_file a.go"] } };
  const { rerender } = show(v);
  const run = screen.getByRole("list", { name: "Agents of swarm run 4" });
  const rows = within(run).getAllByRole("listitem");
  expect(rows).toHaveLength(3);
  expect(rows[2].textContent).toContain("boundary");
  expect(rows[2].textContent).toContain("terminal go test");
  expect(rows[2].textContent).toContain("3,000 of 10,000 · 30%");
  await userEvent.click(within(rows[0]).getByRole("button"));
  const details = screen.getByRole("region", { name: "Agent details" });
  expect(details.textContent).toContain("Lens: surgical");
  expect(within(details).getByRole("list", { name: "Last actions" }).textContent).toBe("read_file x.goread_file a.go");
  expect(details.textContent).not.toContain("gate log");
  const done = runView("running", [stage("swarm", 0), candStart(1, "surgical", 0), candDone(1, 40, { gate_passed: false, dq: "DQ_TEST_TAMPERED" })], []);
  rerender(
    <BackendContext.Provider value={fakeBackend()}>
      <AgentsPanel view={done} />
    </BackendContext.Provider>,
  );
  const after = screen.getByRole("region", { name: "Agent details" });
  expect(after.textContent).toContain("Result: disqualified: DQ_TEST_TAMPERED");
  expect(screen.getByRole("button", { name: "Candidate 1: surgical" }).closest("li")!.textContent).toContain("failed");
  expect(after.textContent).toContain("The diff and the gate log are in the run report.");
});

// «Агент без данных о контексте»: судья под claude; законченный прогон — строка истории.
test("a judge without data shows state and time; after the end tokens are unknown", () => {
  const { unmount } = show(runView("running", [stage("judge", 0, "opus", true)], []));
  const row = screen.getByRole("button", { name: "Judge" }).closest("li")!;
  expect(row.textContent).toContain("working");
  expect(row.textContent).toMatch(/opus.*paid/);
  expect(row.textContent).not.toContain("context");
  expect(row.textContent).toMatch(/\d+(s|m|h)/);
  expect(row.textContent).not.toContain("tokens unknown");
  unmount();
  const over = fromState(tstState("s", { Swarm: { Slider: "balanced", Ceilings: null, Unavailable: "", Proposals: null, Progress: null, Runs: [{ ID: 4, SessionID: "s", State: "finished", StartedAt: at(0), EndedAt: at(30) } as unknown as history.Run] } }));
  show(over);
  const item = within(screen.getByRole("list", { name: "Finished" })).getByRole("listitem");
  expect(item.textContent).toContain("Swarm run #4");
  expect(item.textContent).toContain("30s");
});

// Субагенты идущего запроса — вложенный список внутри строки запроса, как в истории.
test("working subagents stand in a nested list inside the request row", () => {
  const v = fromState(
    tstState("s", {
      Turns: [tstTurn(1, "running", { StartedAt: at(0) })],
      Messages: [tstMessage(1, "user", "readme please", { Turn: 1 })],
      Agents: [agent(), agent({ ID: 7, Role: "explore", Title: "find commands", State: "running", Action: "read_file a.go" })],
    }),
  );
  show(v);
  const subs = within(screen.getByRole("list", { name: "Subagents" })).getAllByRole("listitem");
  expect(subs[0].textContent).toContain("find commands");
  // Работающий субагент показывает контекст; закончившийся — только токены.
  expect(subs[0].textContent).toContain("context unknown");
});

// Прогон, который не начинался, длительности не показывает.
test("a proposed run shows no duration before it starts", () => {
  const run = { ID: 4, SessionID: "s", State: "proposed", Task: "fix it" } as unknown as history.Run;
  show(fromState(tstState("s", { Swarm: { Slider: "balanced", Ceilings: null, Unavailable: "", Proposals: null, Progress: null, Runs: [run] } })));
  const row = screen.getByRole("button", { name: "Swarm run #4: fix it" }).closest("li")!;
  expect(row.textContent).not.toContain("unknown");
  expect(row.textContent).toContain("waiting for you");
});

// Подробности прогона — по его состоянию: не начатый ничего не потратил, отчёт есть
// только у законченного, сорванный повтор судьи не выдаёт статус прежнего отчёта.
test("run details follow the state of the run", async () => {
  const open = async (r: object) => {
    const run = { ID: 4, SessionID: "s", Task: "fix it", RunDir: "/runs/4", TaskID: "t4", PaidCalls: 0, ...r } as unknown as history.Run;
    const { unmount } = show(fromState(tstState("s", { Swarm: { Slider: "balanced", Ceilings: null, Unavailable: "", Proposals: null, Progress: null, Runs: [run] } })), {}, vi.fn() as unknown as OpenRun);
    const button = screen.getByRole("button", { name: "Swarm run #4: fix it" });
    await userEvent.click(button);
    const text = button.closest("li")!.textContent!;
    const report = screen.queryByRole("button", { name: "Open report" }) !== null;
    unmount();
    return { text, report };
  };
  const usage = { paid: { calls: 3, input_tokens: 10, output_tokens: 1 }, free: { calls: 6, input_tokens: 20, output_tokens: 2 } };
  const proposed = await open({ State: "proposed" });
  expect(proposed.text).not.toContain("not recorded");
  const running = await open({ State: "running", StartedAt: at(0), Usage: usage });
  expect(running.text).toContain("Paid 3 calls");
  const interrupted = await open({ State: "interrupted", Status: "JUDGE_UNAVAILABLE", StartedAt: at(0), EndedAt: at(60), Usage: usage });
  expect(interrupted.text).toContain("interrupted");
  expect(interrupted.text).not.toContain("JUDGE_UNAVAILABLE");
  expect([proposed.report, running.report, interrupted.report]).toEqual([false, false, false]);
});

// Закончивший субагент — только токены, без контекста.
test("a finished subagent shows tokens, not context", () => {
  const v = fromState(
    tstState("s", {
      Turns: [tstTurn(1, "done", { StartedAt: at(0), EndedAt: at(50) })],
      Messages: [tstMessage(1, "user", "ask", { Turn: 1 })],
      Agents: [agent({ State: "done" }), doneSub(6, "list the callers")],
    }),
  );
  show(v);
  const item = within(screen.getByRole("list", { name: "Finished" })).getAllByRole("listitem")[1];
  expect(item.textContent).not.toContain("context");
  expect(item.textContent).toContain("1,200 in / 90 out");
});

// Строка прогона говорит, над чем он работает; подробности не повторяют заголовок.
test("the run row names its task and the details do not repeat the heading", async () => {
  const run = { ID: 4, SessionID: "s", State: "finished", Status: "READY_FOR_REVIEW", Task: "fix the swarm", StartedAt: at(0), EndedAt: at(60) } as unknown as history.Run;
  show(fromState(tstState("s", { Swarm: { Slider: "balanced", Ceilings: null, Unavailable: "", Proposals: null, Progress: null, Runs: [run] } })));
  const btn = screen.getByRole("button", { name: "Swarm run #4: fix the swarm" });
  expect(btn.getAttribute("title")).toBe("fix the swarm");
  expect(btn.closest("li")!.textContent).toContain("READY_FOR_REVIEW");
  await userEvent.click(btn);
  expect(screen.queryByRole("heading", { name: "Swarm run #4" })).toBeNull();
});

// desktop-app «Итог вызовов в панели агентов»: сокращённые числа и точные в подсказке.
test("totals show the lanes with compact numbers and exact hints", () => {
  const v = fromState(tstState("s", { Usage: tstUsage({ Paid: tstSpend(7, 412300, 18000), Free: tstSpend(23, 1900000, 96000) }) }));
  show(v);
  const totals = screen.getByRole("region", { name: "Totals" });
  const [paid, free] = totals.querySelectorAll("p");
  expect(paid.textContent).toContain("Paid");
  expect(paid.textContent).toContain("7 calls");
  expect(paid.textContent).toContain("412k in / 18k out");
  expect(paid.getAttribute("title")).toContain("412,300");
  expect(free.textContent).toContain("Free");
  expect(free.textContent).toContain("23 calls");
  expect(free.textContent).toContain("1.9M in / 96k out");
  expect(free.getAttribute("title")).toContain("1,900,000");
});

// «Итог виден всегда»: итог — вне прокручиваемых частей, при любой прокрутке на виду.
test("totals stand outside the scrolled parts of the panel", () => {
  show(fromState(tstState("s")));
  const totals = screen.getByRole("region", { name: "Totals" });
  expect(totals.closest(".agents-top")).toBeNull();
  expect(totals.closest(".agents-history")).toBeNull();
  expect(totals.parentElement?.classList.contains("agents")).toBe(true);
});

test.each([[10, 2], [0, 0]])("paid totals show %i reads and %i explore tasks", (reads, tasks) => {
  const Usage = tstUsage({ Paid: tstSpend(1), PaidReads: reads, PaidExploreTasks: tasks });
  show(fromState(tstState("s", { Usage })));
  const row = screen.getByText("Paid").closest("p");
  expect(screen.getByText(`${reads} reads`).closest("p")).toBe(row);
  expect(screen.getByText(`${tasks} explore tasks`).closest("p")).toBe(row);
});

test("free calls alone hide reading counts", () => {
  show(fromState(tstState("s", { Usage: tstUsage({ Free: tstSpend(2) }) })));
  expect(screen.queryByText(/\d+ (reads|explore tasks)/)).toBeNull();
});

// «Пустой диалог»: обе строки — ноль вызовов.
test("an empty dialog shows zero calls in both lanes", () => {
  show(fromState(tstState("s")));
  const totals = screen.getByRole("region", { name: "Totals" });
  expect(totals.textContent).toContain("0 calls");
});

// «Прогоны без счёта»: сколько прогонов учтены не полностью.
test("unrecorded runs are named under the totals", () => {
  show(fromState(tstState("s", { Usage: tstUsage({ Unrecorded: 2 }) })));
  expect(screen.getByRole("region", { name: "Totals" }).textContent).toContain("Tokens of 2 earlier runs were not recorded");
});

// «Итог по ходу прогона»: судья закончил — счёт вырос до окончания прогона.
test("totals grow as the dialog usage event arrives", async () => {
  const { rerender } = show(fromState(tstState("s")));
  expect(screen.getByRole("region", { name: "Totals" }).textContent).toContain("0 calls");
  rerender(
    <BackendContext.Provider value={fakeBackend()}>
      <AgentsPanel view={fromState(tstState("s", { Usage: tstUsage({ Paid: tstSpend(1, 900, 80) }) }))} />
    </BackendContext.Provider>,
  );
  expect(screen.getByRole("region", { name: "Totals" }).textContent).toContain("1 call");
  expect(screen.getByRole("region", { name: "Totals" }).textContent).toContain("900 in / 80 out");
});

test("durations of working agents tick", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  vi.setSystemTime(new Date(Date.parse(at(0)) + 5000));
  show(fromState(tstState("s", { Turns: [tstTurn(1, "running", { StartedAt: at(0) })], Agents: [agent()] })));
  const row = screen.getByRole("button", { name: "Orchestrator" }).closest("li")!;
  expect(row.textContent).toContain(" 5s");
  vi.advanceTimersByTime(2000);
  await waitFor(() => expect(row.textContent).toContain(" 7s"));
  vi.useRealTimers();
});
test("failed turns expose the full reason in the feed and a preview in the panel", () => {
  const Reason = "server refused " + "x".repeat(150);
  const v = fromState(tstState("s", { Turns: [tstTurn(1, "failed", { Reason })], Messages: [tstMessage(1, "user", "do it")] }));
  expect(feedItems(v)[1]).toMatchObject({ kind: "failure", text: Reason });
  show(v);
  expect(screen.getByText(/server refused/).textContent).toBe(Reason.slice(0, 100) + "…");
});

test("live accounting shows confirmed zero, missing fields and two running agents", () => {
  const v = fromState(tstState("s", {
    Turns: [tstTurn(1, "running", { StartedAt: at(0) })],
    Agents: [agent(), agent({ ID: 7, Role: "explore", Title: "find commands" })],
  }));
  const accounting = {
    Version: 7, Turns: 1,
    Total: { Calls: 3, Tools: 2, Known: {}, CountersExact: true, CallsWithoutUsage: 1, Completeness: "partial", Gaps: { stream_broken: 1 } },
    Groups: [
      { Owner: "turn-1", Known: { Input: true, Output: true }, TotalInputTokens: 0, OutputTokens: 4 },
      { Owner: "agent-7", Known: { Input: true, Output: false }, TotalInputTokens: 17 },
    ],
  } as unknown as chat.Accounting;
  const first = applyEvent(v, { SessionID: "s", Seq: 1, Kind: "usage", Accounting: accounting });
  const next = applyEvent(first.view, { SessionID: "s", Seq: 2, Kind: "usage", Accounting: { ...accounting, Version: 6, Groups: [] } });
  show(next.view);
  expect(screen.getByRole("button", { name: "Orchestrator" }).closest("li")!.textContent).toContain("0 in / 4 out");
  const sub = screen.getByRole("list", { name: "Subagents" });
  expect(sub.textContent).toContain("17 in / ? out");
  expect(sub.textContent).toContain("context unknown");
  const totals = screen.getByRole("region", { name: "Totals" });
  expect(totals.textContent).toContain("3 model requests · 2 tool executions");
  expect(totals.textContent).toContain("stream broken (1)");
});

test("inexact CLI totals keep unknown input distinct from a measured zero", () => {
  const Accounting = {
    Version: 2, Turns: 1,
    Total: { Known: { Output: true }, Tools: 0, CountersExact: false, CallsWithoutUsage: 1,
      Completeness: "partial", Gaps: { timed_out: 1 }, Limitations: { opaque_cli: 1 } },
    Bands: { paid: { Known: { Input: false, Output: true } } },
  } as unknown as chat.Accounting;
  show(fromState(tstState("s", { Accounting, Usage: tstUsage({ Paid: tstSpend(1, 0, 0) }) })));
  const totals = screen.getByRole("region", { name: "Totals" });
  expect(totals.textContent).toContain("? in / 0 out");
  expect(totals.textContent).toContain("? model requests");
  expect(totals.textContent).toContain("hidden CLI requests");
  expect(totals.textContent).toContain("timed out (1)");
});

// Правка по ревью: шаг, оборвавшийся без stage_usage, сохраняет измеренный журналом расход.
test("a finished stage without its own usage event keeps the measured tokens", () => {
  const Accounting = {
    Version: 3, Turns: 0,
    Total: { Known: { Input: true, Output: true }, Tools: 0, CountersExact: true, CallsWithoutUsage: 0, Completeness: "partial", Gaps: { api_error: 1 } },
    Groups: [{ Owner: "run-4/task", Role: "judge", Known: { Input: true, Output: true }, TotalInputTokens: 30, OutputTokens: 5 }],
  } as unknown as chat.Accounting;
  show(runView("running", [stage("judge", 0, "opus", true), stage("repair", 10)], [], { Accounting }));
  const row = screen.getByRole("button", { name: "Judge" }).closest("li")!;
  expect(row.textContent).toContain("30 in / 5 out");
});
