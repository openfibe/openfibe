import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { BackendContext } from "../api/backend";
import { fakeBackend } from "../test/fakeBackend";
import { JournalView } from "./JournalView";
import { RUNS_POLL, RunsPanel } from "./RunsPanel";
import { RunView } from "./RunView";

// add-gui 5.5, спека desktop-app «Прогоны».

const P1 = "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-a\n+b\n";
const P2 =
  "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-a\n+c\ndiff --git a/b.go b/b.go\nnew file mode 100644\n--- /dev/null\n+++ b/b.go\n@@ -0,0 +1 @@\n+only c2\n";

const item = (over: Record<string, unknown> = {}) => ({
  ID: "t1", Task: "fix the bug", Status: "READY_FOR_REVIEW", EntryMode: "", Slider: "cheap", StartedAt: "2026-12-12T10:00:00Z",
  WallSeconds: 75, PaidCalls: 1, MaxPaidCalls: 1, Candidates: 2, WinnerIndex: 1, Error: "", Broken: "", ...over,
});

const cand = (index: number, over: Record<string, unknown> = {}) => ({
  index, lens: "minimal", profile_name: "local", model: "qwen", family: "qwen", lane: "local", executor: "native",
  gate_passed: true, timed_out: false, exit_code: 0, duration: 42e9, diff_lines: 2, turns: 7, input_tokens: 1000, output_tokens: 200, ...over,
});

function detail(over: Record<string, unknown> = {}) {
  return {
    ID: "t1",
    Task: "fix the bug\n\nmore words",
    Plan: { class: "bugfix", workflow: "best_of_n", task: "fix the bug" },
    Report: {
      task_id: "t1", status: "READY_FOR_REVIEW", slider: "cheap", max_paid_calls: 1, paid_calls: 1, local_in_tokens: 1200, local_out_tokens: 300,
      wall_sec: 75, gate_mode: "red_green", gate_cmd: "go test ./...", gate_timeout_sec: 600, winner_index: 1, run_dir: "/p/.fibe/runs/t1",
      started_at: "2026-12-12T10:00:00Z",
      candidates: [cand(1), cand(2, { gate_passed: false, dq: "DQ_TEST_TAMPERED" })],
      probes: { results: { "p_test.go": { "1": "pass", "2": "fail" } }, exec_result: {} },
      judge: { verdict: "c1", winner: "c1", winner_index: 1, summary: "c1 handles the edge", candidates: [{ id: "c2", status: "rejected", defects: ["breaks b"] }] },
    },
    Candidates: [
      { Label: "c1", Result: cand(1), Patch: P1, GateLog: "ok\n", GateLogCut: false, Problem: "" },
      { Label: "c2", Result: cand(2, { gate_passed: false, dq: "DQ_TEST_TAMPERED" }), Patch: P2, GateLog: "FAIL x\n", GateLogCut: true, Problem: "" },
    ],
    ...over,
  };
}

function withBackend(runs: Record<string, unknown>, ui: React.ReactElement) {
  const backend = fakeBackend({ runs });
  render(<BackendContext.Provider value={backend}>{ui}</BackendContext.Provider>);
  return backend;
}

afterEach(() => vi.useRealTimers());

test("the list shows runs from the chat and the terminal, a broken one with its reason", async () => {
  const onOpen = vi.fn();
  const List = vi.fn(async () => [item(), item({ ID: "t2", Task: "from terminal", EntryMode: "do", Status: "NEEDS_HUMAN" }), item({ ID: "bad", Task: "", Status: "", Broken: "parse report.json: unexpected end" })]);
  withBackend({ List }, <RunsPanel repo="/p" selected={null} onOpen={onOpen} onJournal={() => {}} />);
  expect(await screen.findByText("fix the bug")).toBeTruthy();
  expect(List).toHaveBeenCalledWith("/p");
  expect(screen.getByText("from terminal")).toBeTruthy();
  expect(screen.getByText("NEEDS_HUMAN")).toBeTruthy();
  expect(screen.getByText("parse report.json: unexpected end")).toBeTruthy();
  fireEvent.click(screen.getByText("from terminal"));
  expect(onOpen).toHaveBeenCalledWith("t2");
  // Повреждённый тоже открывается: окно назовёт причину.
  fireEvent.click(screen.getByText("bad"));
  expect(onOpen).toHaveBeenLastCalledWith("bad");
});

test("the list refreshes while the window is visible; the summary opens", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  let list = [item()];
  const List = vi.fn(async () => list);
  const onJournal = vi.fn();
  withBackend({ List }, <RunsPanel repo="/p" selected={null} onOpen={() => {}} onJournal={onJournal} />);
  await screen.findByText("fix the bug");
  list = [item(), item({ ID: "t9", Task: "new one" })];
  await act(async () => {
    await vi.advanceTimersByTimeAsync(RUNS_POLL + 100);
  });
  expect(screen.getByText("new one")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Journal summary" }));
  expect(onJournal).toHaveBeenCalled();
});

test("no runs and an error are said", async () => {
  let fail = false;
  const List = vi.fn(async () => {
    if (fail) throw new Error("permission denied");
    return null;
  });
  withBackend({ List }, <RunsPanel repo="/p" selected={null} onOpen={() => {}} onJournal={() => {}} />);
  await screen.findByText("No runs in .fibe/runs");
  fail = true;
  fireEvent.click(screen.getByRole("button", { name: "Refresh runs" }));
  expect((await screen.findByRole("alert")).textContent).toContain("permission denied");
});

test("a run shows its task, plan, candidates, gate, probes, verdict, tokens and paid calls", async () => {
  const Load = vi.fn(async () => detail());
  withBackend({ Load }, <RunView repo="/p" id="t1" onClose={() => {}} />);
  const view = await screen.findByRole("region", { name: "Run t1" });
  expect(Load).toHaveBeenCalledWith("/p", "t1");
  const text = view.textContent ?? "";
  for (const s of ["READY_FOR_REVIEW", "cheap", "Paid calls: 1 of 1", "Local tokens: 1200 in, 300 out", "1 min 15 s", "go test ./..."]) expect(text).toContain(s);
  expect(screen.getByText(/more words/)).toBeTruthy();
  expect(text).toContain('"class": "bugfix"');
  // Кандидаты: гейт, дисквалификация, победитель.
  const rows = within(screen.getByRole("table", { name: "Candidates" })).getAllByRole("row");
  expect(rows[1].textContent).toContain("passed");
  expect(rows[1].textContent).toContain("winner");
  expect(rows[2].textContent).toContain("DQ_TEST_TAMPERED");
  // Матрица зондов.
  const probes = within(screen.getByRole("table", { name: "Probes" })).getAllByRole("row");
  expect(probes[1].textContent).toBe("p_test.gopassfail");
  // Вердикт судьи.
  expect(text).toContain("c1 handles the edge");
  expect(text).toContain("breaks b");
});

test("a candidate shows its diff and the end of its gate log", async () => {
  withBackend({ Load: vi.fn(async () => detail()) }, <RunView repo="/p" id="t1" onClose={() => {}} />);
  fireEvent.click(await screen.findByRole("button", { name: "c2" }));
  const c = screen.getByRole("region", { name: "Candidate c2" });
  expect(within(c).getByText("+only c2")).toBeTruthy();
  expect(c.textContent).toContain("FAIL x");
  expect(c.textContent).toContain("Showing the end of the gate log");
});

// Сценарий «Сравнение кандидатов»: дифы двух кандидатов рядом по файлам.
test("two chosen candidates are compared file by file", async () => {
  withBackend({ Load: vi.fn(async () => detail()) }, <RunView repo="/p" id="t1" onClose={() => {}} />);
  fireEvent.click(await screen.findByRole("checkbox", { name: "Compare c1" }));
  fireEvent.click(screen.getByRole("checkbox", { name: "Compare c2" }));
  const cmp = screen.getByRole("region", { name: "Compare c1 and c2" });
  const files = [...cmp.querySelectorAll(".compare-file")];
  expect(files.map((f) => f.querySelector(".compare-path")?.textContent)).toEqual(["a.go", "b.go"]);
  const [left, right] = [...files[0].querySelectorAll(".compare-side")];
  expect(left.textContent).toContain("+b");
  expect(right.textContent).toContain("+c");
  expect(files[1].querySelectorAll(".compare-side")[0].textContent).toContain("No change in this file");
});

test("a candidate without a trustworthy patch says why", async () => {
  const d = detail();
  d.Candidates[1] = { ...d.Candidates[1], Patch: "", Problem: "the patch file does not match report.json: it is from another run" };
  withBackend({ Load: vi.fn(async () => d) }, <RunView repo="/p" id="t1" onClose={() => {}} />);
  fireEvent.click(await screen.findByRole("button", { name: "c2" }));
  expect(screen.getByRole("region", { name: "Candidate c2" }).textContent).toContain("does not match report.json");
});

// Сценарий «Повреждённый отчёт»: открывается с причиной.
test("a broken run shows the reason", async () => {
  withBackend({ Load: vi.fn(async () => Promise.reject(new Error("open run \"bad\": parse report.json: unexpected end"))) }, <RunView repo="/p" id="bad" onClose={() => {}} />);
  expect((await screen.findByRole("alert")).textContent).toContain("parse report.json");
});

test("the journal summary shows the table of fibe report", async () => {
  const Columns = ["class", "workflow", "N", "avg time", "data"];
  const Rows = [["bugfix", "best_of_n", "4", "42.2 s", "not enough data"]];
  const Summary = vi.fn(async () => ({ Cells: [{}], MinN: 5, Columns, Rows }));
  withBackend({ Summary }, <JournalView repo="/p" onClose={() => {}} />);
  const table = await screen.findByRole("table", { name: "Journal summary" });
  expect(Summary).toHaveBeenCalledWith("/p");
  const rows = within(table).getAllByRole("row");
  expect([...rows[0].querySelectorAll("th")].map((c) => c.textContent)).toEqual(Columns);
  expect([...rows[1].querySelectorAll("td")].map((c) => c.textContent)).toEqual(Rows[0]);
  expect(screen.getByText(/N ≥ 5/)).toBeTruthy();
});

test("an empty journal is said", async () => {
  withBackend({ Summary: vi.fn(async () => ({ Cells: null, MinN: 5, Columns: [], Rows: null })) }, <JournalView repo="/p" onClose={() => {}} />);
  expect(await screen.findByText("The journal has no runs of this project yet")).toBeTruthy();
});

test("the winner is marked by its number, repair included; a third candidate waits", async () => {
  const d = detail();
  d.Report.winner_index = 12;
  d.Report.judge = { ...d.Report.judge, winner: "R", winner_index: 12 };
  d.Candidates.push({ Label: "repair", Result: cand(12), Patch: P1, GateLog: "", GateLogCut: false, Problem: "" });
  d.Report.candidates = [cand(1), cand(2)];
  withBackend({ Load: vi.fn(async () => d) }, <RunView repo="/p" id="t1" onClose={() => {}} />);
  const rows = within(await screen.findByRole("table", { name: "Candidates" })).getAllByRole("row");
  expect(rows.map((r) => r.textContent?.includes("winner"))).toEqual([false, false, false, true]);
  fireEvent.click(screen.getByRole("checkbox", { name: "Compare c1" }));
  fireEvent.click(screen.getByRole("checkbox", { name: "Compare c2" }));
  expect((screen.getByRole("checkbox", { name: "Compare repair" }) as HTMLInputElement).disabled).toBe(true);
  fireEvent.click(screen.getByRole("checkbox", { name: "Compare c1" }));
  fireEvent.click(screen.getByRole("checkbox", { name: "Compare repair" }));
  expect(screen.getByRole("region", { name: "Compare c2 and repair" })).toBeTruthy();
});

test("a compared candidate without a patch says why on its side", async () => {
  const d = detail();
  d.Candidates[1] = { ...d.Candidates[1], Patch: "", Problem: "the patch file is missing" };
  withBackend({ Load: vi.fn(async () => d) }, <RunView repo="/p" id="t1" onClose={() => {}} />);
  fireEvent.click(await screen.findByRole("checkbox", { name: "Compare c1" }));
  fireEvent.click(screen.getByRole("checkbox", { name: "Compare c2" }));
  const side = screen.getByRole("region", { name: "Compare c1 and c2" }).querySelectorAll(".compare-side")[1];
  expect(side.textContent).toBe("the patch file is missing");
});

test("probe columns follow candidate numbers", async () => {
  const d = detail();
  (d.Report as Record<string, unknown>).probes = { results: { "a_test.go": { "2": "pass" }, "b_test.go": { "1": "fail", "2": "pass" } }, exec_result: {} };
  withBackend({ Load: vi.fn(async () => d) }, <RunView repo="/p" id="t1" onClose={() => {}} />);
  const rows = within(await screen.findByRole("table", { name: "Probes" })).getAllByRole("row");
  expect(rows.map((r) => r.textContent)).toEqual(["Probec1c2", "a_test.gopass", "b_test.gofailpass"]);
});

test("another run starts clean; a late failure of the previous one is dropped; a refresh clears an error", async () => {
  let rejectOld: (e: Error) => void = () => {};
  let failNext = false;
  const Load = vi.fn((_repo: string, id: string) => {
    if (id === "old") return new Promise((_, r) => (rejectOld = r));
    if (failNext) {
      failNext = false;
      return Promise.reject(new Error("disk error"));
    }
    return Promise.resolve(detail({ ID: id }));
  });
  const backend = fakeBackend({ runs: { Load } });
  const ui = (id: string) => (
    <BackendContext.Provider value={backend}>
      <RunView repo="/p" id={id} onClose={() => {}} />
    </BackendContext.Provider>
  );
  const view = render(ui("old"));
  view.rerender(ui("t1"));
  fireEvent.click(await screen.findByRole("button", { name: "c2" }));
  fireEvent.click(screen.getByRole("checkbox", { name: "Compare c1" }));
  await act(async () => rejectOld(new Error("old failure")));
  expect(screen.queryByRole("alert")).toBeNull();
  view.rerender(ui("t2"));
  await screen.findByRole("region", { name: "Run t2" });
  await screen.findByRole("table", { name: "Candidates" });
  expect(screen.queryByRole("region", { name: /^Candidate / })).toBeNull();
  expect((screen.getByRole("checkbox", { name: "Compare c1" }) as HTMLInputElement).checked).toBe(false);
  failNext = true;
  fireEvent.click(screen.getByRole("button", { name: "Refresh run" }));
  expect((await screen.findByRole("alert")).textContent).toContain("disk error");
  fireEvent.click(screen.getByRole("button", { name: "Refresh run" }));
  await act(async () => {});
  expect(screen.queryByRole("alert")).toBeNull();
});

test("a late answer for the previous run does not replace the current one", async () => {
  let resolveOld: (d: unknown) => void = () => {};
  const Load = vi.fn((_repo: string, id: string) => (id === "old" ? new Promise((r) => (resolveOld = r)) : Promise.resolve(detail({ ID: id, Task: "current task" }))));
  const backend = fakeBackend({ runs: { Load } });
  const ui = (id: string) => (
    <BackendContext.Provider value={backend}>
      <RunView repo="/p" id={id} onClose={() => {}} />
    </BackendContext.Provider>
  );
  const view = render(ui("old"));
  view.rerender(ui("t1"));
  await screen.findByText("current task");
  await act(async () => resolveOld(detail({ ID: "old", Task: "old task" })));
  expect(screen.queryByText("old task")).toBeNull();
});

// add-gui 5.6: диф победителя открывается из карточки прогона.
test("a run opened for one candidate shows that candidate's diff", async () => {
  withBackend({ Load: vi.fn(async () => detail()) }, <RunView repo="/p" id="t1" show="c2" onClose={() => {}} />);
  const c = await screen.findByRole("region", { name: "Candidate c2" });
  expect(within(c).getByText("+only c2")).toBeTruthy();
  expect(screen.getByRole("button", { name: "c2" }).getAttribute("aria-pressed")).toBe("true");
});

// desktop-app «Ревью в прогоне» и «Прогон прежней версии».
test("a run shows each reviewer's model, verdict, summary and findings; without reviews there is no section", async () => {
  const d = detail();
  (d.Report as Record<string, unknown>).reviews = [
    { profile: "glm", family: "glm", model: "glm-5", lane: "paid", state: "done", verdict: "concerns", summary: "check the overflow", findings: [{ severity: "high", file: "calc.go", line: 12, text: "may overflow" }, { severity: "low", text: "naming" }] },
    { profile: "gemini", family: "gemini", lane: "paid", state: "skipped", reason: "paid call budget exhausted" },
  ];
  withBackend({ Load: vi.fn(async () => d) }, <RunView repo="/p" id="t1" onClose={() => {}} />);
  const s = await screen.findByRole("region", { name: "Advisory reviews" });
  expect(within(s).getByText("glm (glm-5): concerns: 1 high, 1 low")).toBeTruthy();
  expect(within(s).getByText("check the overflow")).toBeTruthy();
  expect(within(s).getAllByRole("listitem").map((x) => x.textContent)).toEqual(["high · calc.go:12 · may overflow", "low · naming"]);
  expect(within(s).getByText("gemini: skipped: paid call budget exhausted")).toBeTruthy();
});

test("a run of an older version opens without the reviews section", async () => {
  withBackend({ Load: vi.fn(async () => detail()) }, <RunView repo="/p" id="t1" onClose={() => {}} />);
  expect(await screen.findByRole("region", { name: "Judge verdict" })).toBeTruthy();
  expect(screen.queryByRole("region", { name: "Advisory reviews" })).toBeNull();
});
