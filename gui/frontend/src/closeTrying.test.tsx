// swarm-unknown-toolchain 4.2: закрытие проекта во время пробы набора — как при идущем прогоне.
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "./api/backend";
import { App, WORKSPACE } from "./App";
import { fakeBackend } from "./test/fakeBackend";
import { tstSession, tstState } from "./test/state";
import type { history } from "./api/models";

const q = { Root: "/q", Name: "q" };

async function mount(state: string) {
  const run = { ID: 7, SessionID: "s2", State: state } as unknown as history.Run;
  const swarm = { Slider: "balanced", Ceilings: null, Unavailable: "no toolchain", Runs: [run], Proposals: null, Progress: null };
  const st = tstState("s2", { Session: tstSession("s2", "second", "/q"), Swarm: swarm as never });
  const ui: Record<string, unknown> = { [WORKSPACE]: { projects: [q], active: "/q" }, tabs: { open: ["s2"], active: "s2" } };
  const backend = fakeBackend({
    app: {
      UIState: vi.fn(async (k: string) => ui[k] ?? null),
      RecentProjects: vi.fn().mockResolvedValue([q]),
      CheckEnv: vi.fn().mockResolvedValue({ Items: [], PATH: { Path: "", FromShell: true, Reason: "" } }),
    },
    chat: { Open: vi.fn(async () => st), ActionDiffs: vi.fn().mockResolvedValue([]), Models: vi.fn().mockResolvedValue([]) },
  });
  render(
    <BackendContext.Provider value={backend}>
      <App />
    </BackendContext.Provider>,
  );
  await screen.findByRole("tab", { name: /second/ });
  return backend;
}

test("a project whose run is trying its toolchain is asked about, and stop and close stops that run", async () => {
  const b = await mount("trying");
  await userEvent.click(screen.getByRole("button", { name: "Close project q" }));
  const ask = await screen.findByRole("alertdialog", { name: "Close a working project" });
  expect(ask.textContent).toContain("1 chat");
  await userEvent.click(within(ask).getByRole("button", { name: "Stop and close" }));
  await waitFor(() => expect(screen.queryByRole("button", { name: "q" })).toBeNull());
  expect(b.chat.StopSwarm).toHaveBeenCalledWith("s2", 7);
});

test("a run that is only waiting for confirmation does not make the project working", async () => {
  const b = await mount("proposed");
  await userEvent.click(screen.getByRole("button", { name: "Close project q" }));
  await waitFor(() => expect(screen.queryByRole("button", { name: "q" })).toBeNull());
  expect(b.chat.StopSwarm).not.toHaveBeenCalled();
});

test("a run that finished its trial while the question was open does not block closing", async () => {
  const b = await mount("trying");
  await userEvent.click(screen.getByRole("button", { name: "Close project q" }));
  const ask = await screen.findByRole("alertdialog", { name: "Close a working project" });
  // Проба кончилась: прогон снова ждёт подтверждения, остановить его нечем.
  const back = tstState("s2", {
    Session: tstSession("s2", "second", "/q"),
    Swarm: { Slider: "balanced", Ceilings: null, Unavailable: "", Runs: [{ ID: 7, SessionID: "s2", State: "proposed" }], Proposals: null, Progress: null } as never,
  });
  (b.chat.Open as ReturnType<typeof vi.fn>).mockResolvedValue(back);
  (b.chat.StopSwarm as ReturnType<typeof vi.fn>).mockRejectedValue(new Error("swarm run 7 is proposed, there is nothing to stop"));
  await userEvent.click(within(ask).getByRole("button", { name: "Stop and close" }));
  await waitFor(() => expect(screen.queryByRole("button", { name: "q" })).toBeNull());
  expect(screen.queryByRole("alert")).toBeNull();
});
