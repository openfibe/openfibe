import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import type { chat, history } from "../api/models";
import { fromState, type SessionView } from "../chat/session";
import { fakeBackend } from "../test/fakeBackend";
import { at } from "../test/runs";
import { tstState } from "../test/state";
import { SwarmCard } from "./SwarmCard";

// swarm-unknown-toolchain 4.2, спека chat-swarm: «Набор на карточке», «Предупреждения
// о наборе», «Неудачная проба», «Пробная проверка набора».

const LONG_CHECK = "docker compose -f ci/docker-compose.yml run --rm tests sh -c 'mvn -B -ntp verify -Dsurefire.failIfNoSpecifiedTests=false && ./ci/collect-reports.sh target/surefire-reports'";

function mkRun(over: Record<string, unknown> = {}): history.Run {
  return {
    ID: 4, SessionID: "s", Card: 0, Task: "fix the bug", Reason: "", Slider: "balanced",
    Base: "0123456789abcdef0123456789abcdef01234567", Dirty: [], State: "proposed", TaskID: "", Status: "",
    RunDir: "", Error: "", PaidCalls: 0, Noted: false, CreatedAt: at(0), QueuedAt: "", StartedAt: "", EndedAt: "", ...over,
  } as unknown as history.Run;
}

function mkProposal(over: Record<string, unknown> = {}): chat.SwarmProposal {
  return {
    Toolchain: { name: "custom", check: LONG_CHECK, tests: ["src/test/**", "e2e/**/*Test.java"], setup: "mvn -q dependency:go-offline", deps: [".m2"], commands: [LONG_CHECK, "mvn spotless:apply"], env: ["MAVEN_OPTS=-o"], test_hint: "JUnit 5", serial: true, gate_timeout_min: 20 },
    Gate: LONG_CHECK, GateFromConfig: false,
    Tests: [{ Pattern: "src/test/**", Files: 12 }, { Pattern: "e2e/**/*Test.java", Files: 1 }], TestFiles: 13,
    Unprotected: 0, UnprotectedSample: null, OpenNetwork: false, Trial: null, CanAccept: false, Error: "", ...over,
  } as unknown as chat.SwarmProposal;
}

function mkView(r: history.Run, p: chat.SwarmProposal | null, unavailable = ""): SessionView {
  return fromState(
    tstState("s", {
      Swarm: {
        Slider: "balanced", Ceilings: { cheap: 1, balanced: 5, quality: 8 }, Unavailable: unavailable, Runs: [r],
        Proposals: p ? { [String(r.ID)]: p } : null, Progress: null,
      } as unknown as chat.SwarmState,
    }),
  );
}

function show(r: history.Run, p: chat.SwarmProposal | null, opts: { chat?: Record<string, unknown>; unavailable?: string } = {}) {
  const backend = fakeBackend({ chat: opts.chat });
  const ui = (x: history.Run, q: chat.SwarmProposal | null) => (
    <BackendContext.Provider value={backend}>
      <SwarmCard run={x} view={mkView(x, q, opts.unavailable)} />
    </BackendContext.Provider>
  );
  const out = render(ui(r, p));
  return { backend, rerender: (x: history.Run, q: chat.SwarmProposal | null) => out.rerender(ui(x, q)) };
}

const card = () => screen.getByRole("region", { name: /Swarm run #4/ });
const field = (name: string) => within(card()).getByRole("textbox", { name }) as HTMLTextAreaElement;

test("the card shows every command of the toolchain in full, the patterns with their file counts and the main button is Try and run", () => {
  show(mkRun(), mkProposal());
  const c = card();
  expect(field("Check command").value).toBe(LONG_CHECK);
  expect(field("Setup command").value).toBe("mvn -q dependency:go-offline");
  expect(field("Test file patterns").value).toBe("src/test/**\ne2e/**/*Test.java");
  expect(field("Dependency directories").value).toBe(".m2");
  expect(field("Candidate commands").value).toBe(`${LONG_CHECK}\nmvn spotless:apply`);
  expect(field("Candidate command environment").value).toBe("MAVEN_OPTS=-o");
  expect(field("Test hint for models").value).toBe("JUnit 5");
  expect((within(c).getByRole("spinbutton", { name: "Time limit, minutes" }) as HTMLInputElement).value).toBe("20");
  expect((within(c).getByRole("checkbox", { name: "Project commands run one at a time" }) as HTMLInputElement).checked).toBe(true);
  const counts = within(c).getByRole("list", { name: "Test files by pattern" });
  expect(within(counts).getAllByRole("listitem").map((x) => x.textContent)).toEqual(["src/test/** · 12 files", "e2e/**/*Test.java · 1 file"]);
  expect(within(c).getByRole("button", { name: "Try and run" })).toBeTruthy();
  expect(within(c).queryByRole("button", { name: "Start swarm" })).toBeNull();
});

test("a project without a proposal keeps the usual card: Start swarm, no toolchain", () => {
  show(mkRun(), null);
  expect(screen.getByRole("button", { name: "Start swarm" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Try and run" })).toBeNull();
  expect(screen.queryByRole("textbox", { name: "Check command" })).toBeNull();
});

test("a check taken from gate_cmd is shown as the one that runs, with the note", () => {
  show(mkRun(), mkProposal({ Toolchain: { name: "custom", check: "make check", tests: ["src/test/**"] }, Gate: "make ci", GateFromConfig: true }));
  const c = card();
  const gate = within(c).getByText("make ci");
  expect(gate.tagName).toBe("CODE");
  expect(within(c).getByText(/from gate_cmd in the config/)).toBeTruthy();
  expect(field("Check command").value).toBe("make check");
});

test("list fields take one value per line, so a comma inside a pattern stays in it", async () => {
  const EditSwarmToolchain = vi.fn(async () => {});
  const ConfirmSwarm = vi.fn(async () => {});
  show(mkRun(), mkProposal({ Toolchain: { name: "custom", check: "make check", tests: ["src/{a,b}/**"] } }), { chat: { EditSwarmToolchain, ConfirmSwarm } });
  expect(field("Test file patterns").value).toBe("src/{a,b}/**");
  fireEvent.change(field("Test file patterns"), { target: { value: "src/{a,b}/**\n\n lib/**/*_test.go \n" } });
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Try and run" })));
  expect(EditSwarmToolchain).toHaveBeenCalledWith("s", 4, { check: "make check", tests: ["src/{a,b}/**", "lib/**/*_test.go"] });
});

test("edited fields go through EditSwarmToolchain as one value, then ConfirmSwarm confirms exactly what is on the screen", async () => {
  const calls: string[] = [];
  const EditSwarm = vi.fn(async () => void calls.push("edit task"));
  const EditSwarmToolchain = vi.fn(async () => void calls.push("edit toolchain"));
  const ConfirmSwarm = vi.fn(async () => void calls.push("confirm"));
  show(mkRun(), mkProposal(), { chat: { EditSwarm, EditSwarmToolchain, ConfirmSwarm } });
  fireEvent.change(field("Check command"), { target: { value: "make verify" } });
  fireEvent.change(field("Setup command"), { target: { value: "" } });
  fireEvent.change(field("Dependency directories"), { target: { value: "" } });
  fireEvent.change(field("Candidate command environment"), { target: { value: "A=1\nB=2" } });
  fireEvent.click(screen.getByRole("checkbox", { name: "Project commands run one at a time" }));
  fireEvent.change(screen.getByRole("spinbutton", { name: "Time limit, minutes" }), { target: { value: "" } });
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Try and run" })));
  expect(EditSwarmToolchain).toHaveBeenCalledTimes(1);
  expect(EditSwarmToolchain).toHaveBeenCalledWith("s", 4, {
    check: "make verify", tests: ["src/test/**", "e2e/**/*Test.java"], commands: [LONG_CHECK, "mvn spotless:apply"],
    env: ["A=1", "B=2"], test_hint: "JUnit 5",
  });
  expect(ConfirmSwarm).toHaveBeenCalledWith("s", 4);
  expect(calls).toEqual(["edit toolchain", "confirm"]);
});

test("a toolchain nobody edited is only confirmed", async () => {
  const EditSwarmToolchain = vi.fn(async () => {});
  const ConfirmSwarm = vi.fn(async () => {});
  show(mkRun(), mkProposal(), { chat: { EditSwarmToolchain, ConfirmSwarm } });
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Try and run" })));
  expect(EditSwarmToolchain).not.toHaveBeenCalled();
  expect(ConfirmSwarm).toHaveBeenCalledWith("s", 4);
});

test("a toolchain the core changed replaces the shown one until the user edits a field", () => {
  const r = mkRun();
  const { rerender } = show(r, mkProposal());
  rerender(r, mkProposal({ Toolchain: { name: "custom", check: "make new", tests: ["t/**"] } }));
  expect(field("Check command").value).toBe("make new");
  fireEvent.change(field("Check command"), { target: { value: "mine" } });
  rerender(r, mkProposal({ Toolchain: { name: "custom", check: "make newer", tests: ["t/**"] } }));
  expect(field("Check command").value).toBe("mine");
});

test("the project's Unavailable reason does not block a card with a toolchain", () => {
  show(mkRun(), mkProposal(), { unavailable: "no toolchain: the project has no known manifest; set the toolchain key" });
  expect((screen.getByRole("button", { name: "Try and run" }) as HTMLButtonElement).disabled).toBe(false);
  expect(screen.queryByText(/The swarm is unavailable/)).toBeNull();
});

test("a rejection of the toolchain is shown and the card cannot start until a field changes", async () => {
  const ConfirmSwarm = vi.fn(async () => {});
  show(mkRun(), mkProposal({ Error: "toolchain.tests: pattern \"test/**\" matches no file of the base commit" }), { chat: { ConfirmSwarm } });
  expect(screen.getByRole("alert").textContent).toMatch(/pattern "test\/\*\*" matches no file/);
  expect((screen.getByRole("button", { name: "Try and run" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.change(field("Test file patterns"), { target: { value: "src/test/**" } });
  expect((screen.getByRole("button", { name: "Try and run" }) as HTMLButtonElement).disabled).toBe(false);
});

test("an error of the confirmation stays on the card", async () => {
  const ConfirmSwarm = vi.fn().mockRejectedValueOnce(new Error("toolchain.check must not contain a line break"));
  show(mkRun(), mkProposal(), { chat: { ConfirmSwarm } });
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Try and run" })));
  expect(screen.getByRole("alert").textContent).toMatch(/must not contain a line break/);
});

// «Предупреждения о наборе».
test("unprotected test files are counted and named, and an open network is warned about", () => {
  show(mkRun(), mkProposal({ Unprotected: 7, UnprotectedSample: ["e2e/src/test/java/PayTest.java", "web/spec/a.spec.js"], OpenNetwork: true }));
  const c = card();
  expect(within(c).getByText(/7 files look like tests but match no pattern/)).toBeTruthy();
  const list = within(c).getByRole("list", { name: "Unprotected files" });
  expect(within(list).getAllByRole("listitem").map((x) => x.textContent)).toEqual(["e2e/src/test/java/PayTest.java", "web/spec/a.spec.js"]);
  expect(within(c).getByText(/Candidates' commands can reach the network/)).toBeTruthy();
});

test("one unprotected file is named in the singular; with a sandbox and no such files there are no warnings", () => {
  const r = mkRun();
  const { rerender } = show(r, mkProposal({ Unprotected: 1, UnprotectedSample: ["e2e/src/test/java/PayTest.java"] }));
  expect(within(card()).getByText(/1 file looks like a test but matches no pattern/)).toBeTruthy();
  rerender(r, mkProposal());
  expect(within(card()).queryByRole("list", { name: "Unprotected files" })).toBeNull();
  expect(within(card()).queryByText(/look like tests|looks like a test/)).toBeNull();
  expect(within(card()).queryByText(/reach the network/)).toBeNull();
});

// «Неудачная проба».
test("a failed check shows the step, the code and the end of the output in a scrolling monospace block", () => {
  const trial = { step: "check", command: "make check", exit_code: 127, output: "make: mvn: command not found\n" };
  show(mkRun(), mkProposal({ Trial: trial, CanAccept: false }));
  const t = within(card()).getByRole("region", { name: "Trial of the toolchain" });
  expect(within(t).getByText(/The check failed with code 127/)).toBeTruthy();
  expect(within(t).getByText("make check").tagName).toBe("CODE");
  const out = within(t).getByLabelText("End of the output");
  expect(out.tagName).toBe("PRE");
  expect(out.className).toMatch(/trial-output/);
  expect(out.textContent).toBe("make: mvn: command not found\n");
  expect(within(card()).queryByRole("button", { name: "Use anyway" })).toBeNull();
});

test("a timed-out setup and a refused dependency directory are named", () => {
  const r = mkRun();
  const { rerender } = show(r, mkProposal({ Trial: { step: "setup", command: "mvn -q dependency:go-offline", timed_out: true, output: "downloading" } }));
  expect(within(card()).getByText(/The setup timed out/)).toBeTruthy();
  rerender(r, mkProposal({ Trial: { step: "deps", output: "lib is not in .gitignore" } }));
  expect(within(card()).getByText(/The dependency directories were refused/)).toBeTruthy();
  expect(within(card()).getByLabelText("End of the output").textContent).toBe("lib is not in .gitignore");
  rerender(r, mkProposal({ Trial: { error: "create the work copy: no space left" } }));
  expect(within(card()).getByText(/The trial could not be done: create the work copy: no space left/)).toBeTruthy();
  expect(within(card()).queryByLabelText("End of the output")).toBeNull();
});

test("Use anyway appears for a check that ended by itself, accepts the toolchain and goes away once a field is edited", async () => {
  const AcceptSwarmToolchain = vi.fn(async () => {});
  show(mkRun(), mkProposal({ Trial: { step: "check", command: "make check", exit_code: 1, output: "FAIL" }, CanAccept: true }), { chat: { AcceptSwarmToolchain } });
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Use anyway" })));
  expect(AcceptSwarmToolchain).toHaveBeenCalledWith("s", 4);
  fireEvent.change(field("Check command"), { target: { value: "make check2" } });
  expect(screen.queryByRole("button", { name: "Use anyway" })).toBeNull();
});

test("a failed Use anyway shows its reason", async () => {
  const AcceptSwarmToolchain = vi.fn().mockRejectedValueOnce(new Error("save the toolchain: the config file changed on disk"));
  show(mkRun(), mkProposal({ Trial: { step: "check", command: "make check", exit_code: 1, output: "" }, CanAccept: true }), { chat: { AcceptSwarmToolchain } });
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Use anyway" })));
  expect(screen.getByRole("alert").textContent).toMatch(/the config file changed on disk/);
});

// «Пробная проверка набора».
test("while the toolchain is tried the card says so and the run can be stopped", async () => {
  const StopSwarm = vi.fn(async () => {});
  show(mkRun({ State: "trying" }), mkProposal(), { chat: { StopSwarm } });
  const c = card();
  expect(within(c).getByText("Trying the toolchain…")).toBeTruthy();
  expect(within(c).getByText("trying the toolchain")).toBeTruthy();
  expect(within(c).queryByRole("button", { name: "Try and run" })).toBeNull();
  await act(async () => fireEvent.click(within(c).getByRole("button", { name: "Stop run" })));
  expect(StopSwarm).toHaveBeenCalledWith("s", 4);
});

test("Use anyway keeps the task and the price edited on the card and needs a task", async () => {
  const order: string[] = [];
  const EditSwarm = vi.fn(async () => void order.push("edit"));
  const AcceptSwarmToolchain = vi.fn(async () => void order.push("accept"));
  show(mkRun(), mkProposal({ Trial: { step: "check", command: "make check", exit_code: 1, output: "FAIL" }, CanAccept: true }), { chat: { EditSwarm, AcceptSwarmToolchain } });
  await act(async () => fireEvent.click(screen.getByRole("radio", { name: /Cheap/ })));
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Use anyway" })));
  expect(EditSwarm).toHaveBeenCalledWith("s", 4, mkRun().Task, "cheap");
  expect(order).toEqual(["edit", "accept"]);
  fireEvent.change(within(card()).getByRole("textbox", { name: /task/i }), { target: { value: " " } });
  expect((screen.getByRole("button", { name: "Use anyway" }) as HTMLButtonElement).disabled).toBe(true);
});

// «Набор появился, пока карточка ждала»: предложение стёрто, причина — на карточке.
test("a run that came back to the card says why", () => {
  show(mkRun({ Error: "the project has toolchain go (config) now; the proposed toolchain was dropped" }), null);
  expect(within(card()).getByText(/the proposed toolchain was dropped/)).toBeTruthy();
});
