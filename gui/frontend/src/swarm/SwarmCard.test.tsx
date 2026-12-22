import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import type { history, run } from "../api/models";
import { fromState, type SessionView } from "../chat/session";
import { fakeBackend } from "../test/fakeBackend";
import { at, candDone, candGate, candStart, progress, stage } from "../test/runs";
import { flush, tstState } from "../test/state";
import { SwarmCard } from "./SwarmCard";

// add-gui 5.6, спека chat-swarm: «Запуск роя из диалога», «Ход прогона в
// диалоге», «Итог прогона», «Применение результата».

const CEILINGS = { cheap: 1, balanced: 5, quality: 8 };

function mkRun(over: Record<string, unknown> = {}): history.Run {
  return {
    ID: 4, SessionID: "s", Card: 0, Task: "fix the bug", Reason: "", Slider: "balanced",
    Base: "0123456789abcdef0123456789abcdef01234567", Dirty: [], State: "proposed", TaskID: "", Status: "",
    RunDir: "", Error: "", PaidCalls: 0, Noted: false, CreatedAt: at(0), QueuedAt: "", StartedAt: "", EndedAt: "", ...over,
  } as unknown as history.Run;
}

function mkView(r: history.Run, steps: run.Event[] = [], agents: run.Event[] = [], unavailable = ""): SessionView {
  return fromState(
    tstState("s", {
      Swarm: {
        Slider: "balanced", Ceilings: CEILINGS, Unavailable: unavailable, Runs: [r], Proposals: null,
        Progress: steps.length || agents.length ? { Run: r.ID, Steps: steps, Agents: agents } : null,
      },
    }),
  );
}

function show(r: history.Run, opts: { view?: SessionView; chat?: Record<string, unknown>; runs?: Record<string, unknown> } = {}) {
  const backend = fakeBackend({ chat: opts.chat, runs: opts.runs });
  const onOpenRun = vi.fn();
  const view = opts.view ?? mkView(r);
  const ui = (v: SessionView, x: history.Run) => (
    <BackendContext.Provider value={backend}>
      <SwarmCard run={x} view={v} onOpenRun={onOpenRun} />
    </BackendContext.Provider>
  );
  const out = render(ui(view, r));
  return { backend, onOpenRun, rerender: (v: SessionView, x: history.Run) => out.rerender(ui(v, x)) };
}

const card = () => screen.getByRole("region", { name: /Swarm run #4/ });

test("a proposed run shows the task, price, ceiling, base and the files it leaves out; Start saves edits first", async () => {
  const calls: string[] = [];
  const EditSwarm = vi.fn(async () => void calls.push("edit"));
  const ConfirmSwarm = vi.fn(async () => void calls.push("confirm"));
  show(mkRun({ Reason: "it needs several tries", Dirty: ["a.go", "b/c.go"] }), { chat: { EditSwarm, ConfirmSwarm } });
  const c = card();
  expect(within(c).getByText("it needs several tries")).toBeTruthy();
  const task = within(c).getByRole("textbox", { name: "Swarm task" }) as HTMLTextAreaElement;
  expect(task.value).toBe("fix the bug");
  const price = within(c).getByRole("radiogroup", { name: "Run price" });
  expect((within(price).getByRole("radio", { name: /Balanced/ }) as HTMLInputElement).checked).toBe(true);
  expect(within(price).getByText(/≤1 paid/)).toBeTruthy();
  expect(within(c).getByText("At most 5 paid calls")).toBeTruthy();
  expect(within(c).getByText("0123456").getAttribute("title")).toBe("0123456789abcdef0123456789abcdef01234567");
  const dirty = within(c).getByRole("list", { name: "Uncommitted files" });
  expect(within(dirty).getAllByRole("listitem").map((x) => x.textContent)).toEqual(["a.go", "b/c.go"]);
  expect(within(c).getByText(/starts from the commit without your uncommitted changes/)).toBeTruthy();

  fireEvent.change(task, { target: { value: "fix the bug fully" } });
  fireEvent.click(within(price).getByRole("radio", { name: /Power/ }));
  expect(within(c).getByText("At most 8 paid calls")).toBeTruthy();
  fireEvent.click(within(price).getByRole("radio", { name: /Cheap/ }));
  expect(within(c).getByText("At most 1 paid call")).toBeTruthy();
  fireEvent.click(within(price).getByRole("radio", { name: /Power/ }));
  await act(async () => fireEvent.click(within(c).getByRole("button", { name: "Start swarm" })));
  expect(EditSwarm).toHaveBeenCalledWith("s", 4, "fix the bug fully", "quality");
  expect(ConfirmSwarm).toHaveBeenCalledWith("s", 4);
  expect(calls).toEqual(["edit", "confirm"]);
});

test.each(["queued", "trying", "running"])("a %s run shows exactly the files excluded from the commit", (State) => {
  const run = mkRun({ State, FromModel: true, Dirty: ["a.go", "src/b.go"] });
  const { rerender } = show(run);
  const list = screen.getByRole("list", { name: "Uncommitted files" });
  expect(within(list).getAllByRole("listitem").map((item) => item.textContent)).toEqual(["a.go", "src/b.go"]);
  expect(screen.queryByRole("button", { name: "Start swarm" })).toBeNull();

  const clean = mkRun({ State, FromModel: true, Dirty: [] });
  rerender(mkView(clean), clean);
  expect(screen.queryByRole("list", { name: "Uncommitted files" })).toBeNull();
});

test("Start without edits only confirms; an error stays on the card until the next try", async () => {
  const EditSwarm = vi.fn(async () => {});
  const ConfirmSwarm = vi
    .fn()
    .mockRejectedValueOnce(new Error("the project HEAD has changed since the swarm run was proposed"))
    .mockResolvedValueOnce(undefined);
  show(mkRun(), { chat: { EditSwarm, ConfirmSwarm } });
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Start swarm" })));
  expect(EditSwarm).not.toHaveBeenCalled();
  expect(screen.getByRole("alert").textContent).toMatch(/HEAD has changed/);
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Start swarm" })));
  expect(screen.queryByRole("alert")).toBeNull();
  expect(ConfirmSwarm).toHaveBeenCalledTimes(2);
});

test("an edited task is kept when the core sends the run again; an empty task cannot start", async () => {
  const r = mkRun();
  const { rerender } = show(r);
  const task = screen.getByRole("textbox", { name: "Swarm task" }) as HTMLTextAreaElement;
  fireEvent.change(task, { target: { value: "mine" } });
  rerender(mkView(r), { ...r, Base: "fedcba9876543210" });
  expect((screen.getByRole("textbox", { name: "Swarm task" }) as HTMLTextAreaElement).value).toBe("mine");
  rerender(mkView(r), { ...r, Base: "fedcba9876543210", Task: "core text", Slider: "cheap" });
  expect((screen.getByRole("textbox", { name: "Swarm task" }) as HTMLTextAreaElement).value).toBe("mine");
  expect((screen.getByRole("radio", { name: /Balanced/ }) as HTMLInputElement).checked).toBe(true);
  expect(screen.getByText("fedcba9")).toBeTruthy();
  fireEvent.change(task, { target: { value: "  " } });
  expect((screen.getByRole("button", { name: "Start swarm" }) as HTMLButtonElement).disabled).toBe(true);
});

test("a task the core changed replaces the shown one while the user has not edited it", () => {
  const r = mkRun();
  const { rerender } = show(r);
  rerender(mkView(r), { ...r, Task: "new from core", Slider: "cheap" });
  expect((screen.getByRole("textbox", { name: "Swarm task" }) as HTMLTextAreaElement).value).toBe("new from core");
  expect((screen.getByRole("radio", { name: /Cheap/ }) as HTMLInputElement).checked).toBe(true);
});

test("an unavailable swarm cannot start and says why", () => {
  show(mkRun(), { view: mkView(mkRun(), [], [], "the project has no tracked go.mod") });
  expect((screen.getByRole("button", { name: "Start swarm" }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.getByText(/the project has no tracked go.mod/)).toBeTruthy();
});

test("declining asks for a comment and sends it", async () => {
  const RejectSwarm = vi.fn(async () => {});
  show(mkRun(), { chat: { RejectSwarm } });
  fireEvent.click(screen.getByRole("button", { name: "Decline…" }));
  fireEvent.change(screen.getByRole("textbox", { name: "Why decline" }), { target: { value: "not now" } });
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Decline run" })));
  expect(RejectSwarm).toHaveBeenCalledWith("s", 4, "not now");
});

test("a declined run shows the comment; a queued run can be cancelled", async () => {
  const StopSwarm = vi.fn(async () => {});
  const { rerender } = show(mkRun({ State: "rejected", Error: "not now" }), { chat: { StopSwarm } });
  expect(card().textContent).toMatch(/declined/);
  expect(screen.getByText("not now")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Start swarm" })).toBeNull();
  const q = mkRun({ State: "queued" });
  rerender(mkView(q), q);
  expect(card().textContent).toMatch(/waiting for its turn/);
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Cancel run" })));
  expect(StopSwarm).toHaveBeenCalledWith("s", 4);
});

test("a running run shows the step, each candidate's lens, state and context, paid calls and the time", async () => {
  vi.useFakeTimers({ now: Date.parse(at(70)) });
  try {
    const StopSwarm = vi.fn(async () => {});
    const r = mkRun({ State: "running", TaskID: "t1", StartedAt: at(0) });
    const steps = [
      stage("plan", 0),
      { Kind: "paid_call", PaidCalls: 1, Time: at(5) } as unknown as run.Event,
      stage("swarm", 10),
      candStart(1, "minimal", 11),
      candStart(2, "robust", 11),
      candDone(2, 50, { gate_passed: false }),
      { Kind: "paid_call", PaidCalls: 2, Time: at(55) } as unknown as run.Event,
    ];
    const agents = [progress("candidate", 1, { ContextUsed: 1000, Window: 10000, Condensations: 2 })];
    show(r, { view: mkView(r, steps, agents), chat: { StopSwarm } });
    const c = card();
    expect(within(c).getByText("Step: swarm")).toBeTruthy();
    expect(within(c).getByText("Paid calls: 2 of 5")).toBeTruthy();
    expect(within(c).getByText("1m 10s")).toBeTruthy();
    const rows = within(within(c).getByRole("list", { name: "Candidates of swarm run 4" })).getAllByRole("listitem");
    expect(rows).toHaveLength(2);
    expect(rows[0].textContent).toMatch(/Candidate 1.*minimal.*working.*1,000 of 10,000 · 10%.*compacted 2×/);
    expect(rows[1].textContent).toMatch(/Candidate 2.*robust.*failed/);
    expect(rows[1].textContent).not.toContain("context");
    act(() => void vi.advanceTimersByTime(2000));
    expect(within(c).getByText("1m 12s")).toBeTruthy();
    await act(async () => fireEvent.click(within(c).getByRole("button", { name: "Stop run" })));
    expect(StopSwarm).toHaveBeenCalledWith("s", 4);
  } finally {
    vi.useRealTimers();
  }
});

test("a running run shows which candidate checks and which one waits", () => {
  const r = mkRun({ State: "running", TaskID: "t1", StartedAt: at(0) });
  const steps = [stage("swarm", 0), candStart(1, "minimal", 1), candStart(2, "robust", 1), candGate(1, 5), candGate(2, 9, true)];
  show(r, { view: mkView(r, steps, [progress("candidate", 1, { Tool: "terminal", Target: "ls" })]) });
  const rows = within(screen.getByRole("list", { name: "Candidates of swarm run 4" })).getAllByRole("listitem");
  expect(rows[0].textContent).toContain("running the check");
  expect(rows[1].textContent).toContain("waiting to run the check");
});

test("a running run without paid calls yet shows zero against the ceiling", () => {
  const r = mkRun({ State: "running", TaskID: "t1", StartedAt: at(0), Slider: "cheap" });
  show(r, { view: mkView(r, [stage("plan", 0)]) });
  expect(screen.getByText("Paid calls: 0 of 1")).toBeTruthy();
  expect(screen.getByText("Step: plan")).toBeTruthy();
});

const detail = {
  ID: "t1",
  Report: { status: "READY_FOR_REVIEW", winner_index: 2 },
  Candidates: [
    { Label: "c1", Result: { index: 1, lens: "minimal" } },
    { Label: "c2", Result: { index: 2, lens: "robust" } },
  ],
};

test("a finished run names the branch and the winner, opens its diff and applies it", async () => {
  const Load = vi.fn(async () => detail);
  const ApplySwarm = vi.fn(async () => ({ Branch: "fibe/t1", Files: ["a.go", "b.go"], Conflicts: null }));
  const r = mkRun({ State: "finished", Status: "READY_FOR_REVIEW", TaskID: "t1", PaidCalls: 3, StartedAt: at(0), EndedAt: at(95) });
  const { onOpenRun } = show(r, { runs: { Load }, chat: { ApplySwarm } });
  await act(flush);
  const c = card();
  expect(c.querySelector("details.swarm-task")?.hasAttribute("open")).toBe(false);
  expect(Load).toHaveBeenCalledWith("/src/proj", "t1");
  expect(within(c).getByText("READY_FOR_REVIEW")).toBeTruthy();
  expect(within(c).getByText("fibe/t1")).toBeTruthy();
  expect(within(c).getByText("Winner: c2 (robust)")).toBeTruthy();
  expect(within(c).getByText("Paid calls: 3 of 5")).toBeTruthy();
  expect(within(c).getByText("1m 35s")).toBeTruthy();
  fireEvent.click(within(c).getByRole("button", { name: "Show winner diff" }));
  expect(onOpenRun).toHaveBeenLastCalledWith("t1", "c2");
  fireEvent.click(within(c).getByRole("button", { name: "Open run" }));
  expect(onOpenRun).toHaveBeenLastCalledWith("t1", undefined);
  await act(async () => fireEvent.click(within(c).getByRole("button", { name: "Apply to working copy" })));
  expect(ApplySwarm).toHaveBeenCalledWith("s", 4);
  expect(within(c).getByRole("status").textContent).toBe("Applied fibe/t1 to the working copy: a.go, b.go");
});

test("a conflict on apply names the branch and files; nothing says applied", async () => {
  const ApplySwarm = vi
    .fn()
    .mockResolvedValueOnce({ Branch: "fibe/t1", Files: ["a.go"], Conflicts: null })
    .mockRejectedValueOnce(new Error("the changes do not apply to the working copy: branch fibe/t1, files: a.go"));
  const r = mkRun({ State: "finished", Status: "READY_FOR_REVIEW_UNJUDGED", TaskID: "t1" });
  show(r, { runs: { Load: vi.fn(async () => detail) }, chat: { ApplySwarm } });
  await act(flush);
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Apply to working copy" })));
  expect(screen.getByRole("status")).toBeTruthy();
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Apply to working copy" })));
  expect(screen.getByRole("alert").textContent).toMatch(/branch fibe\/t1, files: a.go/);
  expect(screen.queryByRole("status")).toBeNull();
});

test("a judge that was unavailable offers a paid retry of the pick and no apply", async () => {
  const ReselectSwarm = vi.fn(async () => {});
  const r = mkRun({ State: "finished", Status: "JUDGE_UNAVAILABLE", TaskID: "t1", Error: "judge: 429" });
  show(r, { runs: { Load: vi.fn(async () => ({ ...detail, Report: { status: "JUDGE_UNAVAILABLE" } })) }, chat: { ReselectSwarm } });
  await act(flush);
  expect(screen.getByText("judge: 429")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Apply to working copy" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Show winner diff" })).toBeNull();
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Retry the pick (paid call)" })));
  expect(ReselectSwarm).toHaveBeenCalledWith("s", 4);
});

test("runs without a winner keep their candidates viewable and offer no apply", async () => {
  const Load = vi.fn(async () => ({
    ...detail,
    Report: { status: "NEEDS_HUMAN", judge: { verdict: "none fits" } },
    Candidates: [
      { Label: "c1", Result: { index: 1, lens: "minimal", gate_passed: true, timed_out: false } },
      { Label: "c2", Result: { index: 2, lens: "robust", gate_passed: true, timed_out: false, dq: "DQ_TEST_TAMPERED" } },
    ],
  }));
  const r = mkRun({ State: "finished", Status: "NEEDS_HUMAN", TaskID: "t1" });
  const { onOpenRun, rerender } = show(r, { runs: { Load } });
  await act(flush);
  expect(screen.queryByRole("button", { name: "Apply to working copy" })).toBeNull();
  expect(screen.queryByText(/Winner/)).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Open run" }));
  expect(onOpenRun).toHaveBeenCalledWith("t1", undefined);
  const list = screen.getByRole("list", { name: "Candidates of swarm run 4" });
  expect(within(list).getAllByRole("listitem").map((x) => x.textContent)).toEqual([
    "c1 minimal · gate passed",
    "c2 robust · disqualified: DQ_TEST_TAMPERED",
  ]);
  fireEvent.click(within(list).getByRole("button", { name: "c2" }));
  expect(onOpenRun).toHaveBeenLastCalledWith("t1", "c2");
  expect(screen.getByText("Judge: none fits")).toBeTruthy();

  const i = mkRun({ State: "interrupted", Status: "INTERRUPTED", TaskID: "t1", RunDir: "/src/proj/.fibe/runs/t1" });
  rerender(mkView(i), i);
  await act(flush);
  expect(screen.getByText("interrupted")).toBeTruthy();
  expect(screen.getByText("/src/proj/.fibe/runs/t1")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Apply to working copy" })).toBeNull();
});

test("a run that failed before its report shows the reason and the paid calls spent", async () => {
  const Load = vi.fn(async () => detail);
  const r = mkRun({ State: "failed", TaskID: "t1", RunDir: "/runs/t1", Error: "planner did not produce a valid plan", PaidCalls: 2, Slider: "quality" });
  show(r, { runs: { Load } });
  await act(flush);
  expect(screen.getByText("planner did not produce a valid plan")).toBeTruthy();
  expect(screen.getByText("Paid calls: 2 of 8")).toBeTruthy();
  expect(screen.getByText("failed")).toBeTruthy();
  // Отчёта нет — читать прогон нечего.
  expect(Load).not.toHaveBeenCalled();
  expect(screen.queryByRole("button", { name: "Open run" })).toBeNull();
});

test("the winner is read again when the run changes and a late answer for the old run is dropped", async () => {
  let release: (v: unknown) => void = () => {};
  const Load = vi
    .fn()
    .mockImplementationOnce(() => new Promise((res) => (release = res)))
    .mockResolvedValueOnce({ ...detail, Report: { status: "READY_FOR_REVIEW", winner_index: 1 } });
  const r = mkRun({ State: "finished", Status: "JUDGE_UNAVAILABLE", TaskID: "t1" });
  const { rerender } = show(r, { runs: { Load } });
  const done = { ...r, Status: "READY_FOR_REVIEW" };
  rerender(mkView(done), done);
  await act(flush);
  expect(screen.getByText("Winner: c1 (minimal)")).toBeTruthy();
  await act(async () => release(detail));
  expect(screen.getByText("Winner: c1 (minimal)")).toBeTruthy();
  expect(Load).toHaveBeenCalledTimes(2);
});

test("a winner that cannot be read leaves the branch and the run viewable", async () => {
  const Load = vi.fn(async () => {
    throw new Error("report.json is missing");
  });
  const r = mkRun({ State: "finished", Status: "READY_FOR_REVIEW", TaskID: "t1" });
  show(r, { runs: { Load } });
  await act(flush);
  expect(screen.getByText(/report.json is missing/)).toBeTruthy();
  expect(screen.getByText("fibe/t1")).toBeTruthy();
  expect(screen.getByRole("button", { name: "Open run" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "Apply to working copy" })).toBeTruthy();
});

test("only the changed part is saved before the start: the price alone, the task alone", async () => {
  const EditSwarm = vi.fn(async () => {});
  const r = mkRun();
  const { unmount } = render(
    <BackendContext.Provider value={fakeBackend({ chat: { EditSwarm } })}>
      <SwarmCard run={r} view={mkView(r)} />
    </BackendContext.Provider>,
  );
  fireEvent.click(screen.getByRole("radio", { name: /Cheap/ }));
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Start swarm" })));
  expect(EditSwarm).toHaveBeenLastCalledWith("s", 4, "fix the bug", "cheap");
  unmount();
  show(r, { chat: { EditSwarm } });
  fireEvent.change(screen.getByRole("textbox", { name: "Swarm task" }), { target: { value: "other" } });
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Start swarm" })));
  expect(EditSwarm).toHaveBeenLastCalledWith("s", 4, "other", "balanced");
  expect(EditSwarm).toHaveBeenCalledTimes(2);
});

test("a running card ignores the progress of another run", () => {
  const r = mkRun({ State: "running", StartedAt: at(0), PaidCalls: 0 });
  const v = mkView(r, [stage("swarm", 0), { Kind: "paid_call", PaidCalls: 3 } as unknown as run.Event]);
  v.swarm = { ...v.swarm, Progress: { ...v.swarm.Progress!, Run: 9 } };
  show(r, { view: v });
  expect(screen.getByText("Step: starting")).toBeTruthy();
  expect(screen.getByText("Paid calls: 0 of 5")).toBeTruthy();
});

test("what was read for the old state of the run goes away when it changes", async () => {
  let release: (v: unknown) => void = () => {};
  const Load = vi
    .fn()
    .mockRejectedValueOnce(new Error("report.json is missing"))
    .mockResolvedValueOnce(detail)
    .mockImplementationOnce(() => new Promise((res) => (release = res)));
  const r = mkRun({ State: "finished", Status: "JUDGE_UNAVAILABLE", TaskID: "t1" });
  const { rerender } = show(r, { runs: { Load } });
  await act(flush);
  expect(screen.getByText(/report.json is missing/)).toBeTruthy();
  const again = { ...r, Status: "NEEDS_HUMAN" };
  rerender(mkView(again), again);
  await act(flush);
  expect(screen.queryByText(/report.json is missing/)).toBeNull();
  expect(screen.getByRole("list", { name: "Candidates of swarm run 4" })).toBeTruthy();
  const ready = { ...r, Status: "READY_FOR_REVIEW" };
  rerender(mkView(ready), ready);
  await act(flush);
  expect(screen.queryByRole("list", { name: "Candidates of swarm run 4" })).toBeNull();
  await act(async () => release(detail));
  expect(screen.getByText("Winner: c2 (robust)")).toBeTruthy();
});

test("an interrupted retry of the pick offers neither apply nor another retry; a run cancelled in the queue has no time", async () => {
  const r = mkRun({ State: "interrupted", Status: "JUDGE_UNAVAILABLE", TaskID: "t1", StartedAt: at(0), EndedAt: at(5) });
  show(r, { runs: { Load: vi.fn(async () => detail) } });
  await act(flush);
  expect(screen.getByText("interrupted")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Retry the pick (paid call)" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Apply to working copy" })).toBeNull();
  expect(screen.getByText("5s")).toBeTruthy();
});

test("an interrupted run whose report says ready is still not applied; a cancelled queued run shows no time", async () => {
  const r = mkRun({ State: "interrupted", Status: "READY_FOR_REVIEW", TaskID: "t1" });
  const { rerender } = show(r, { runs: { Load: vi.fn(async () => detail) } });
  await act(flush);
  expect(screen.queryByRole("button", { name: "Apply to working copy" })).toBeNull();
  const c = mkRun({ State: "interrupted", StartedAt: "0001-01-01T00:00:00Z" });
  rerender(mkView(c), c);
  expect(screen.queryByText("Time")).toBeNull();
  expect(screen.queryByText("unknown")).toBeNull();
});

// chat-swarm «Замечания ревьюеров».
test("a finished run shows each reviewer's verdict and counts or the reason; apply stays available", async () => {
  const reviews = [
    { profile: "glm", state: "done", verdict: "concerns", findings: [{ severity: "low", text: "a" }, { severity: "high", text: "b" }, { severity: "low", text: "c" }] },
    { profile: "gemini", state: "skipped", reason: "paid call budget exhausted" },
  ];
  const r = mkRun({ State: "finished", Status: "READY_FOR_REVIEW", TaskID: "t1" });
  show(r, { runs: { Load: vi.fn(async () => ({ ...detail, Report: { ...detail.Report, reviews } })) } });
  await act(flush);
  const list = within(card()).getByRole("list", { name: "Reviewers of swarm run 4" });
  expect(within(list).getAllByRole("listitem").map((x) => x.textContent)).toEqual(["glm: concerns: 1 high, 2 low", "gemini: skipped: paid call budget exhausted"]);
  expect((screen.getByRole("button", { name: "Apply to working copy" }) as HTMLButtonElement).disabled).toBe(false);
});

test("the queued profile stays visible when the chat model changes", () => {
  const r = mkRun({ State: "queued", ReserveModel: "astra" });
  const v = mkView(r);
  v.swarm.TestAuthors = { balanced: "terra" };
  v.swarm.ReserveLanes = { astra: "paid" };
  show(r, { view: v });
  expect(card().textContent).toContain("One fallback on astra (paid)");
});

test("a finished run shows actual attempts instead of today's profiles", async () => {
  const r = mkRun({ State: "finished", TaskID: "t1", ReserveModel: "astra" });
  const view = mkView(r);
  view.swarm.TestAuthors = { balanced: "new-author" };
  const test_author = { rechecked: true, attempts: [
    { attempt: 1, profile: "terra", lane: "paid", accepted: true, input_tokens: 7, output_tokens: 2 },
    { attempt: 2, profile: "astra", lane: "free", fix: true, fallback: true, accepted: true, input_tokens: 15, output_tokens: 5 },
  ] };
  const Load = vi.fn(async () => ({ ...detail, Report: { ...detail.Report, test_author } }));
  show(r, { view, runs: { Load } });
  expect(await screen.findByText(/fallback fix · astra \(free\) · fixed and rechecked/)).toBeTruthy();
  expect(card().textContent).toContain("terra (paid)");
  expect(card().textContent).not.toContain("new-author");
});

test("model waiting counts and stops belong to the selected run", async () => {
  const StopSwarm = vi.fn(async () => {});
  for (const ID of [4, 5]) {
    const r = mkRun({ ID, State: "running", StartedAt: at(0) });
    const view = mkView(r);
    view.swarm.Progress = { Run: ID, Steps: [], Agents: [], Generation: [
      { Stand: "local", Role: "candidate", Request: ID, Time: at(0), State: "waiting", Active: 0, Waiting: ID - 4, Limit: 2 },
    ] };
    show(r, { view, chat: { StopSwarm } });
  }
  expect(screen.getByText(/Model requests 0.2 · Waiting for model 1/)).toBeTruthy();
  fireEvent.click(screen.getAllByRole("button", { name: "Stop run" })[1]);
  await flush();
  expect(StopSwarm).toHaveBeenCalledWith("s", 5);
  expect(StopSwarm).toHaveBeenCalledTimes(1);
});

test("repair timeout keeps the saved generation history", async () => {
  const Load = vi.fn(async () => ({ Report: { generation: [
    { Time: at(1), Stand: "local", Role: "candidate", Request: 1, State: "done", Active: 0, Limit: 1, Waiting: 0 },
  ] }, Candidates: [] }));
  show(mkRun({ State: "failed", TaskID: "timeout", Status: "NEEDS_HUMAN", RunDir: "/runs/timeout", Error: "repair timed out" }), { runs: { Load } });
  expect(await screen.findByText("Model request history")).toBeTruthy();
});

test("failed repair shows an unreadable report", async () => {
  const Load = vi.fn(async () => { throw new Error("corrupt report"); });
  show(mkRun({ State: "failed", TaskID: "timeout", Status: "NEEDS_HUMAN", RunDir: "/runs/timeout", Error: "repair timed out" }), { runs: { Load } });
  expect(await screen.findByText(/Cannot read the run: .*corrupt report/)).toBeTruthy();
});
