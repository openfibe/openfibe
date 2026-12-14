// desktop-app «Закрытие проекта»: вкладки проекта закрываются, диалоги остаются,
// работа не останавливается без вопроса, активным становится сосед.
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "./api/backend";
import { App, WORKSPACE } from "./App";
import { fakeBackend } from "./test/fakeBackend";
import { tstSession, tstState, tstTurn } from "./test/state";
import type { history } from "./api/models";

const p = { Root: "/p", Name: "p" };
const q = { Root: "/q", Name: "q" };
const r = { Root: "/r", Name: "r" };
const envReport = { Items: [], PATH: { Path: "", FromShell: true, Reason: "" } };

function run(state: string): history.Run {
  return { ID: 7, SessionID: "s2", State: state } as unknown as history.Run;
}

// Окно с проектами и вкладками: s1 и s2 — диалоги /q, s3 — /p.
async function mount(projects: { Root: string; Name: string }[], active: string, open: string[], work = false) {
  const swarm = { Slider: "balanced", Ceilings: null, Unavailable: "", Runs: [run(work ? "queued" : "finished")], Progress: null };
  const states: Record<string, unknown> = {
    s1: tstState("s1", { Session: tstSession("s1", "first", "/q"), Turns: [tstTurn(1, work ? "running" : "done")] }),
    s2: tstState("s2", { Session: tstSession("s2", "second", "/q"), Swarm: swarm as never }),
    s3: tstState("s3", { Session: tstSession("s3", "third", "/p") }),
  };
  const ui: Record<string, unknown> = { [WORKSPACE]: { projects, active }, tabs: { open, active: open[0] ?? "" } };
  const backend = fakeBackend({
    app: {
      UIState: vi.fn(async (k: string) => ui[k] ?? null),
      RecentProjects: vi.fn().mockResolvedValue([p, q, r]),
      CheckEnv: vi.fn().mockResolvedValue(envReport),
    },
    chat: {
      Open: vi.fn(async (id: string) => states[id]),
      ActionDiffs: vi.fn().mockResolvedValue([]),
      Models: vi.fn().mockResolvedValue([]),
    },
  });
  render(
    <BackendContext.Provider value={backend}>
      <App />
    </BackendContext.Provider>,
  );
  // Видны только вкладки активного проекта (desktop-app «Вкладки проекта»).
  const repoOf: Record<string, string> = { s1: "/q", s2: "/q", s3: "/p" };
  for (const id of open.filter((x) => repoOf[x] === active))
    await screen.findByRole("tab", { name: new RegExp({ s1: "first", s2: "second", s3: "third" }[id]!) });
  await screen.findByRole("button", { name: `Close project ${projects[0].Name}` });
  return backend;
}

const tabNames = () => screen.queryAllByRole("tab").map((t) => t.textContent ?? "");
const lastWorkspace = (b: ReturnType<typeof fakeBackend>) =>
  (b.app.SetUIState as ReturnType<typeof vi.fn>).mock.calls.filter((c) => c[0] === WORKSPACE).at(-1)?.[1];

test("a project without work closes with its tabs, chats stay", async () => {
  const b = await mount([p, q], "/q", ["s1", "s2", "s3"]);
  await userEvent.click(screen.getByRole("button", { name: "Close project q" }));
  await waitFor(() => expect(tabNames().join()).not.toMatch(/first|second/));
  expect(tabNames().join()).toMatch(/third/);
  expect(screen.queryByRole("button", { name: "q" })).toBeNull();
  const recent = await screen.findByRole("combobox", { name: "Recent projects" });
  expect(within(recent).getByRole("option", { name: "/q" })).toBeTruthy();
  expect(lastWorkspace(b)).toEqual({ projects: [p], active: "/p" });
  expect(b.chat.Stop).not.toHaveBeenCalled();
  expect(b.chat.Delete).not.toHaveBeenCalled();
});

test("closing the active project makes a neighbour active, the last one leaves no project", async () => {
  const b = await mount([p, q, r], "/q", []);
  await userEvent.click(screen.getByRole("button", { name: "Close project q" }));
  await waitFor(() => expect(screen.getByRole("button", { name: "r" }).getAttribute("aria-pressed")).toBe("true"));
  await userEvent.click(screen.getByRole("button", { name: "Close project r" }));
  await waitFor(() => expect(screen.getByRole("button", { name: "p" }).getAttribute("aria-pressed")).toBe("true"));
  await userEvent.click(screen.getByRole("button", { name: "Close project p" }));
  expect(await screen.findByRole("region", { name: "Environment" })).toBeTruthy();
  expect(lastWorkspace(b)).toEqual({ projects: [], active: "" });
});

test("work in the project is asked about; keep leaves it running", async () => {
  const b = await mount([p, q], "/q", ["s1", "s2", "s3"], true);
  await userEvent.click(screen.getByRole("button", { name: "Close project q" }));
  const ask = await screen.findByRole("alertdialog", { name: "Close a working project" });
  expect(ask.textContent).toContain("2 chats");
  await userEvent.click(within(ask).getByRole("button", { name: "Keep them running" }));
  await waitFor(() => expect(tabNames().join()).not.toMatch(/first|second/));
  expect(screen.queryByRole("button", { name: "q" })).toBeNull();
  expect(b.chat.Stop).not.toHaveBeenCalled();
  expect(b.chat.StopSwarm).not.toHaveBeenCalled();
});

test("stop and close stops the turn and cancels the queued run", async () => {
  const b = await mount([p, q], "/q", ["s1", "s2", "s3"], true);
  await userEvent.click(screen.getByRole("button", { name: "Close project q" }));
  const ask = await screen.findByRole("alertdialog", { name: "Close a working project" });
  await userEvent.click(within(ask).getByRole("button", { name: "Stop and close" }));
  await waitFor(() => expect(tabNames().join()).not.toMatch(/first|second/));
  expect(b.chat.Stop).toHaveBeenCalledWith("s1");
  expect(b.chat.StopSwarm).toHaveBeenCalledWith("s2", 7);
  expect(screen.queryByRole("button", { name: "q" })).toBeNull();
});

test("cancel keeps the project and its tabs", async () => {
  const b = await mount([p, q], "/q", ["s1", "s2", "s3"], true);
  await userEvent.click(screen.getByRole("button", { name: "Close project q" }));
  const ask = await screen.findByRole("alertdialog", { name: "Close a working project" });
  await userEvent.click(within(ask).getByRole("button", { name: "Cancel" }));
  expect(screen.queryByRole("alertdialog")).toBeNull();
  expect(tabNames().join()).toMatch(/first.*second/);
  expect(screen.getByRole("button", { name: "q" })).toBeTruthy();
  expect(b.chat.Stop).not.toHaveBeenCalled();
  expect(b.chat.StopSwarm).not.toHaveBeenCalled();
});

test("closing an inactive project keeps the active project and tab", async () => {
  const b = await mount([p, q], "/p", ["s3", "s1"]);
  await userEvent.click(screen.getByRole("button", { name: "Close project q" }));
  await waitFor(() => expect(screen.queryByRole("button", { name: "q" })).toBeNull());
  expect(screen.getByRole("button", { name: "p" }).getAttribute("aria-pressed")).toBe("true");
  expect(screen.getAllByRole("tab").find((t) => t.getAttribute("aria-selected") === "true")?.textContent).toMatch(/third/);
  expect(lastWorkspace(b)).toEqual({ projects: [p], active: "/p" });
});

test("a failed stop closes nothing and shows the reason", async () => {
  const b = await mount([p, q], "/q", ["s1", "s2", "s3"], true);
  (b.chat.Stop as ReturnType<typeof vi.fn>).mockRejectedValue(new Error("stop turn: boom"));
  await userEvent.click(screen.getByRole("button", { name: "Close project q" }));
  const ask = await screen.findByRole("alertdialog", { name: "Close a working project" });
  await userEvent.click(within(ask).getByRole("button", { name: "Stop and close" }));
  expect((await screen.findByRole("alert")).textContent).toContain("stop turn: boom");
  expect(tabNames().join()).toMatch(/first.*second/);
  expect(screen.getByRole("button", { name: "q" })).toBeTruthy();
});

// Ревью ef0d9ec: выбран один проект, а вкладка открыта у другого — после закрытия
// активным становится сосед по полосе, и чужая вкладка не показывается.
test("closing the shown project makes the strip neighbour active, not another project's tab", async () => {
  const b = await mount([p, q, r], "/p", ["s3", "s1"]);
  await userEvent.click(screen.getByRole("button", { name: "q" }));
  expect((await screen.findByRole("tab", { name: /first/ })).getAttribute("aria-selected")).toBe("true");
  await userEvent.click(screen.getByRole("button", { name: "Close project q" }));
  await waitFor(() => expect(screen.getByRole("button", { name: "r" }).getAttribute("aria-pressed")).toBe("true"));
  expect(tabNames()).toEqual([]);
  expect(lastWorkspace(b)).toEqual({ projects: [p, r], active: "/r" });
  await userEvent.click(screen.getByRole("button", { name: "p" }));
  expect((await screen.findByRole("tab", { name: /third/ })).getAttribute("aria-selected")).toBe("true");
});

test("the neighbour that becomes active brings back its remembered tab", async () => {
  await mount([p, q], "/p", ["s3", "s1", "s2"]);
  await userEvent.click(screen.getByRole("button", { name: "q" }));
  await userEvent.click(await screen.findByRole("tab", { name: /second/ }));
  await userEvent.click(screen.getByRole("button", { name: "p" }));
  await waitFor(() => expect(tabNames().join()).toMatch(/third/));
  await userEvent.click(screen.getByRole("button", { name: "Close project p" }));
  await waitFor(() => expect(screen.getByRole("button", { name: "q" }).getAttribute("aria-pressed")).toBe("true"));
  const tab = await screen.findByRole("tab", { name: /second/ });
  await waitFor(() => expect(tab.getAttribute("aria-selected")).toBe("true"));
});

// Прогон кончился, пока открыт вопрос: отказ остановить его — не ошибка.
test("a run that ended while the question was open does not block closing", async () => {
  const b = await mount([p, q], "/q", ["s1", "s2", "s3"], true);
  await userEvent.click(screen.getByRole("button", { name: "Close project q" }));
  const ask = await screen.findByRole("alertdialog", { name: "Close a working project" });
  const ended = tstState("s2", {
    Session: tstSession("s2", "second", "/q"),
    Swarm: { Slider: "balanced", Ceilings: null, Unavailable: "", Runs: [run("finished")], Progress: null } as never,
  });
  const open = b.chat.Open as ReturnType<typeof vi.fn>;
  const before = open.getMockImplementation() as (id: string) => Promise<unknown>;
  open.mockImplementation(async (id: string) => (id === "s2" ? ended : before(id)));
  (b.chat.StopSwarm as ReturnType<typeof vi.fn>).mockRejectedValue(new Error("swarm run 7 is finished, there is nothing to stop"));
  await userEvent.click(within(ask).getByRole("button", { name: "Stop and close" }));
  await waitFor(() => expect(screen.queryByRole("button", { name: "q" })).toBeNull());
  expect(screen.queryByRole("alert")).toBeNull();
  expect(b.chat.Stop).toHaveBeenCalledWith("s1");
});

test("a run still going whose stop fails keeps the project open", async () => {
  const b = await mount([p, q], "/q", ["s1", "s2", "s3"], true);
  (b.chat.StopSwarm as ReturnType<typeof vi.fn>).mockRejectedValue(new Error("stop run: boom"));
  await userEvent.click(screen.getByRole("button", { name: "Close project q" }));
  const ask = await screen.findByRole("alertdialog", { name: "Close a working project" });
  await userEvent.click(within(ask).getByRole("button", { name: "Stop and close" }));
  expect((await screen.findByRole("alert")).textContent).toContain("stop run: boom");
  expect(screen.getByRole("button", { name: "q" })).toBeTruthy();
});
