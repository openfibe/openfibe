import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import type { chat } from "../api/models";
import { fromState, type SessionView } from "../chat/session";
import { fakeBackend } from "../test/fakeBackend";
import { at, candDone, candStart, progress, runView, stage } from "../test/runs";
import { tstState } from "../test/state";
import { AgentsPanel } from "./AgentsPanel";

const ctx = (Used = 0, Window = 0) => ({ Used, Window, Threshold: 0, Compacting: false });

function agent(over: Partial<chat.AgentState>): chat.AgentState {
  return {
    ID: 0, Turn: 1, Role: "orchestrator", Title: "", Model: "local", Paid: false, State: "running", Action: "", Result: "",
    Context: ctx(), InputTokens: 0, OutputTokens: 0, StartedAt: at(0), EndedAt: "0001-01-01T00:00:00Z", ...over,
  };
}

const AGENTS = [
  agent({ Context: ctx(85000, 200000), Action: "edit_file a.go" }),
  agent({ ID: 5, Role: "explore", Title: "where is the limiter", State: "running", Action: "read_file internal/x/a.go", Model: "small" }),
  agent({ ID: 8, Role: "explore", Title: "ask about scope", State: "waiting" }),
  agent({ ID: 6, Role: "explore", Title: "list the callers", State: "done", Result: "three callers", EndedAt: at(20), InputTokens: 1200, OutputTokens: 90 }),
];

function show(v: SessionView, chatOver: Record<string, unknown> = {}) {
  const b = fakeBackend({ chat: chatOver });
  const r = render(
    <BackendContext.Provider value={b}>
      <AgentsPanel view={v} />
    </BackendContext.Provider>,
  );
  return { b, ...r };
}

test("the orchestrator is on top, working subagents under it, finished ones folded", () => {
  show(fromState(tstState("s", { Agents: AGENTS })));
  const list = screen.getByRole("list", { name: "Chat agents" });
  const rows = within(list).getAllByRole("listitem");
  expect(rows[0].textContent).toContain("Orchestrator");
  expect(rows[0].textContent).toContain("85,000 of 200,000 · 42%");
  expect(rows[0].textContent).toContain("edit_file a.go");
  expect(rows[1].textContent).toContain("where is the limiter");
  expect(rows[1].textContent).toContain("read_file internal/x/a.go");
  expect(rows[1].textContent).toContain("context unknown");
  expect(rows[2].textContent).toContain("waiting for you");
  const folded = screen.getByText("Finished agents (1)").closest("details")!;
  expect(folded.open).toBe(false);
  expect(folded.textContent).toContain("1,200 in / 90 out");
});

// desktop-app «Подробности агента»: поручение, ход работы и ответ, только чтение.
test("a finished subagent shows its task, work and answer read-only", async () => {
  const transcript = {
    model: "small",
    messages: [
      { role: "user", content: "list the callers" },
      { role: "assistant", content: [{ type: "tool_use", name: "grep", input: { pattern: "Limit(" } }] },
      { role: "user", content: [{ type: "tool_result", content: "a.go:3\nb.go:9" }] },
    ],
  };
  const { b } = show(fromState(tstState("s", { Agents: AGENTS })), { AgentTranscript: vi.fn().mockResolvedValue(transcript) });
  await userEvent.click(screen.getByText("Finished agents (1)"));
  await userEvent.click(screen.getByRole("button", { name: "Explorer: list the callers" }));
  const details = screen.getByRole("region", { name: "Agent details" });
  expect(details.textContent).toContain("Task: list the callers");
  expect(details.textContent).toContain("three callers");
  const work = await within(details).findByRole("list", { name: "Transcript" });
  expect(work.textContent).toContain('grep {"pattern":"Limit("}');
  expect(work.textContent).toContain("b.go:9");
  expect(b.chat.AgentTranscript).toHaveBeenCalledWith("s", 6);
  expect(details.querySelectorAll("input, textarea, [contenteditable]")).toHaveLength(0);
});

test("a working subagent shows what it does now; its transcript waits for the end", async () => {
  const { b } = show(fromState(tstState("s", { Agents: AGENTS })));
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
  show(fromState(tstState("s", { Agents: AGENTS })), {
    AgentTranscript: vi.fn().mockResolvedValue({ messages: [{ role: "user", content: [{ type: "tool_result", content: long }] }] }),
  });
  await userEvent.click(screen.getByText("Finished agents (1)"));
  await userEvent.click(screen.getByRole("button", { name: "Explorer: list the callers" }));
  const work = await screen.findByRole("list", { name: "Transcript" });
  expect(work.textContent!.length).toBeLessThan(2100);
  expect(work.textContent).toContain("…");
});

test("a transcript in an unknown format is shown as it is", async () => {
  show(fromState(tstState("s", { Agents: AGENTS })), { AgentTranscript: vi.fn().mockResolvedValue(["plain answer"]) });
  await userEvent.click(screen.getByText("Finished agents (1)"));
  await userEvent.click(screen.getByRole("button", { name: "Explorer: list the callers" }));
  expect(await screen.findByText(/plain answer/)).toBeTruthy();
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

// «Агент без данных о контексте»: судья под claude.
test("a judge without data shows state and time; after the end tokens are unknown", () => {
  const { unmount } = show(runView("running", [stage("judge", 0, "opus", true)], []));
  const row = screen.getByRole("button", { name: "Judge" }).closest("li")!;
  expect(row.textContent).toContain("working");
  expect(row.textContent).toMatch(/opus.*paid/);
  expect(row.textContent).not.toContain("context");
  expect(row.textContent).toMatch(/\d+(s|m|h)/);
  expect(row.textContent).not.toContain("tokens unknown");
  unmount();
  show(runView("finished", [stage("judge", 0), { Kind: "task_done", Time: at(30) } as never], []));
  const done = screen.getByText(/Swarm run #4 · finished/).closest("details")!;
  expect(done.open).toBe(false);
  expect(done.textContent).toContain("tokens unknown");
  expect(done.textContent).toContain("30s");
});

test("durations of working agents tick", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  vi.setSystemTime(new Date(Date.parse(at(0)) + 5000));
  show(fromState(tstState("s", { Agents: [AGENTS[0]] })));
  const row = screen.getByRole("button", { name: "Orchestrator" }).closest("li")!;
  expect(row.textContent).toContain(" 5s");
  vi.advanceTimersByTime(2000);
  await waitFor(() => expect(row.textContent).toContain(" 7s"));
  vi.useRealTimers();
});
