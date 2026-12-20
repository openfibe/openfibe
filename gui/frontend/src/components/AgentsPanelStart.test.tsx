import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import type { history } from "../api/models";
import { fromState, type SessionView } from "../chat/session";
import { fakeBackend } from "../test/fakeBackend";
import { tstState } from "../test/state";
import { AgentsPanel } from "./AgentsPanel";

function show(v: SessionView, chatOver: Record<string, unknown> = {}) {
  const b = fakeBackend({ chat: chatOver });
  render(
    <BackendContext.Provider value={b}>
      <AgentsPanel view={v} />
    </BackendContext.Provider>,
  );
  return b;
}

const proposed = (id: number) =>
  ({ ID: id, SessionID: "s", Card: 3, State: "proposed", Task: `task ${id}`, Base: "abc1234" }) as unknown as history.Run;

const view = (runs: history.Run[], extra: Record<string, unknown> = {}) =>
  fromState(tstState("s", { Swarm: { Slider: "balanced", Ceilings: null, Unavailable: "", Proposals: null, Progress: null, Runs: runs, ...extra } }));

// Ждущий прогон запускается из панели, без поиска карточки в ленте.
test("a proposed run starts from the agents panel", async () => {
  const confirm = vi.fn(async () => {});
  show(view([proposed(4)]), { ConfirmSwarm: confirm });
  await userEvent.click(screen.getByRole("button", { name: "Start swarm" }));
  expect(confirm).toHaveBeenCalledWith("s", 4);
});

// Сменившийся HEAD: причина видна у кнопки, повторное нажатие снова подтверждает.
test("a moved base shows the reason next to the button and a second press confirms again", async () => {
  const confirm = vi
    .fn()
    .mockRejectedValueOnce(new Error("the project HEAD has changed since the swarm run was proposed; check the new base commit and confirm again"))
    .mockResolvedValueOnce(undefined);
  show(view([proposed(5)]), { ConfirmSwarm: confirm });
  await userEvent.click(screen.getByRole("button", { name: "Start swarm" }));
  expect((await screen.findByRole("alert")).textContent).toContain("HEAD has changed");
  await userEvent.click(screen.getByRole("button", { name: "Start swarm" }));
  expect(confirm).toHaveBeenCalledTimes(2);
  expect(screen.queryByRole("alert")).toBeNull();
});

// Предложенный набор правится и пробуется на карточке: из панели такой прогон не запускается.
test("a run with a proposed toolchain points to its card instead of starting", () => {
  show(view([proposed(6)], { Proposals: { "6": { Gate: "make ci" } } }));
  expect(screen.queryByRole("button", { name: "Start swarm" })).toBeNull();
  expect(screen.getByText(/proposed toolchain on the run card/)).toBeTruthy();
});

// Недоступный рой: кнопка выключена, причина — в подсказке.
test("the start button is disabled with the reason when the swarm is unavailable", () => {
  show(view([proposed(8)], { Unavailable: "the swarm needs git" }));
  const b = screen.getByRole("button", { name: "Start swarm" }) as HTMLButtonElement;
  expect(b.disabled).toBe(true);
  expect(b.title).toBe("the swarm needs git");
});

// Идущий прогон кнопки запуска не показывает.
test("a running run has no start button", () => {
  show(view([{ ID: 7, SessionID: "s", State: "running", Task: "t", StartedAt: "2026-12-17T10:00:00Z" } as unknown as history.Run]));
  expect(screen.queryByRole("button", { name: "Start swarm" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Decline" })).toBeNull();
});

// Ждущий прогон отклоняется из панели так же, как в карточке.
test("a proposed run is declined from the agents panel", async () => {
  const reject = vi.fn(async () => {});
  show(view([proposed(9)]), { RejectSwarm: reject });
  await userEvent.click(screen.getByRole("button", { name: "Decline" }));
  expect(reject).toHaveBeenCalledWith("s", 9, "");
});

// Прогон с предложенным набором тоже можно отклонить из панели; ошибка — под кнопками.
test("a run with a proposed toolchain can be declined and shows a decline error", async () => {
  const reject = vi.fn().mockRejectedValueOnce(new Error("run 6 is not proposed"));
  show(view([proposed(6)], { Proposals: { "6": { Gate: "make ci" } } }), { RejectSwarm: reject });
  await userEvent.click(screen.getByRole("button", { name: "Decline" }));
  expect((await screen.findByRole("alert")).textContent).toContain("not proposed");
});
