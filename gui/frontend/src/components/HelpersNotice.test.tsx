// warn-unavailable-helpers: предупреждение над полем ввода.
import { act, fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, vi } from "vitest";
import { BackendContext } from "../api/backend";
import type { chat } from "../api/models";
import { resetHidden } from "../chat/helpers";
import { fromState, type SessionView } from "../chat/session";
import { fakeBackend } from "../test/fakeBackend";
import { flush, tstSession, tstState, tstTurn } from "../test/state";
import { Composer } from "./Composer";

const MODELS = [
  { Name: "local", Paid: false },
  { Name: "opus", Paid: true },
  { Name: "sonnet", Paid: true },
] as chat.ModelChoice[];

const URL = "http://127.0.0.1:8004";
type Over = { DefaultLocal?: string; DefaultProblem?: string; Explore?: Partial<Record<keyof chat.Helper, string>>; Swarm?: Partial<Record<keyof chat.Helper, string>> };
const helpers = (o: Over = {}) => {
  const ok = { Profile: "stand", Address: URL, Problem: "", Detail: "" };
  return { DefaultLocal: o.DefaultLocal ?? "stand", DefaultProblem: o.DefaultProblem ?? "", Explore: { ...ok, ...o.Explore }, Swarm: { ...ok, ...o.Swarm } } as chat.Helpers;
};
const dead = { Problem: "unreachable", Detail: "connection refused" };
const DOWN = helpers({ Explore: dead, Swarm: dead });
const PROJECT = { Profile: "", Address: "", Problem: "project", Detail: "the swarm is not available: no toolchain" };

type Session = Partial<ReturnType<typeof tstSession>>;
const view = (session: Session = {}, turns: ReturnType<typeof tstTurn>[] = []): SessionView =>
  fromState(tstState(session.ID ?? "s", { Session: { ...tstSession(session.ID ?? "s"), Model: "opus", ...session }, Turns: turns }));

async function show(ask: ReturnType<typeof vi.fn>, v = view(), onOpenSettings = vi.fn()) {
  const b = fakeBackend({ chat: { Models: vi.fn().mockResolvedValue(MODELS), Helpers: ask } });
  const ui = (x: SessionView) => (
    <BackendContext.Provider value={b}>
      <Composer key={x.session.ID} view={x} onOpenSettings={onOpenSettings} />
    </BackendContext.Provider>
  );
  const r = render(ui(v));
  await act(flush);
  const to = async (x: SessionView) => {
    r.rerender(ui(x));
    await act(flush);
  };
  return { to, onOpenSettings, unmount: r.unmount };
}
const notice = () => screen.queryByRole("status", { name: "Helpers unavailable" });
const text = () => notice()?.querySelector("p")?.textContent ?? "";
const press = (name: string) =>
  act(async () => {
    fireEvent.click(screen.getByRole("button", { name }));
    await flush();
  });

beforeEach(resetHidden);

// Требование «Предупреждение о недоступных помощниках».
test.each<[string, chat.Helpers, string, boolean]>([
  ["стенд выключен", DOWN, `The local model server ${URL} does not answer. Start it, then check again. The paid model reads the project itself and the swarm cannot start.`, false],
  [
    "битый default_local, есть запасной",
    helpers({ DefaultLocal: "basalt", DefaultProblem: "missing", Swarm: { Profile: "basalt", Address: "", Problem: "missing" } }),
    "default_local names basalt, but there is no such profile. Project search uses stand instead. The swarm cannot start.",
    true,
  ],
  [
    "битый default_local, есть запасной, рой недоступен в проекте",
    helpers({ DefaultLocal: "basalt", DefaultProblem: "missing", Swarm: PROJECT }),
    "The swarm is not available: no toolchain. default_local names basalt, but there is no such profile. Project search uses stand instead. The swarm cannot start.",
    true,
  ],
  [
    "битый default_local, есть запасной, стенд роя не отвечает",
    helpers({ DefaultLocal: "basalt", DefaultProblem: "missing", Swarm: { ...dead, Profile: "other", Address: "http://dead" } }),
    "The local model server http://dead does not answer. Start it, then check again. default_local names basalt, but there is no such profile. Project search uses stand instead. The swarm cannot start.",
    true,
  ],
  [
    "негодный default_local, есть запасной, нет профиля роя",
    helpers({ DefaultLocal: "opus", DefaultProblem: "unusable", Swarm: { Profile: "gone", Address: "", Problem: "missing" } }),
    "The swarm needs the profile gone, but there is no such profile. default_local names opus, which is not a free local model server with an address. Project search uses stand instead. The swarm cannot start.",
    true,
  ],
  [
    "битый default_local, запасного нет",
    helpers({ DefaultLocal: "basalt", DefaultProblem: "missing", Explore: { Profile: "", Address: "", Problem: "not_chosen" }, Swarm: { Profile: "basalt", Address: "", Problem: "missing" } }),
    "default_local names basalt, but there is no such profile. There is no single local profile to use instead. The paid model reads the project itself and the swarm cannot start.",
    true,
  ],
  [
    "разные причины",
    helpers({ Explore: dead, Swarm: PROJECT }),
    `The local model server ${URL} does not answer. Start it, then check again. The swarm is not available: no toolchain. The paid model reads the project itself and the swarm cannot start.`,
    false,
  ],
  [
    "нет платного профиля роя",
    helpers({ Swarm: { Profile: "gone", Address: "", Problem: "missing" } }),
    "The swarm needs the profile gone, but there is no such profile. The swarm cannot start.",
    true,
  ],
  [
    "default_local пуст, годных несколько",
    helpers({ DefaultLocal: "", DefaultProblem: "unset", Explore: { Profile: "", Address: "", Problem: "not_chosen" } }),
    "default_local is not set. There is no single local profile to use instead. The paid model reads the project itself.",
    true,
  ],
])("%s", async (_, h, want, settings) => {
  const { onOpenSettings } = await show(vi.fn().mockResolvedValue(h));
  expect(text()).toBe(want);
  expect(!!screen.queryByRole("button", { name: "Open Settings" })).toBe(settings);
  if (settings) {
    await press("Open Settings");
    expect(onOpenSettings).toHaveBeenCalled();
  }
});

test.each<[string, chat.Helpers]>([
  ["всё готово", helpers()],
  ["локальные модели не настроены", helpers({ DefaultLocal: "", DefaultProblem: "unset", Explore: { Problem: "unset" }, Swarm: { Problem: "unset" } })],
  ["Plan с запасным профилем", helpers({ DefaultLocal: "basalt", DefaultProblem: "missing" })],
])("%s: предупреждения нет", async (_, h) => {
  const ask = vi.fn().mockResolvedValue(h);
  await show(ask);
  expect(ask).toHaveBeenCalledWith("s");
  expect(notice()).toBeNull();
});

test("a free model asks nothing and shows nothing", async () => {
  const ask = vi.fn().mockResolvedValue(DOWN);
  const { to } = await show(ask, view({ Model: "local" }));
  expect(ask).not.toHaveBeenCalled();
  await to(view({ Model: "opus" }));
  expect(notice()).not.toBeNull();
  await to(view({ Model: "local" }));
  expect(notice()).toBeNull();
});

test("a failed check shows no warning and leaves the input usable", async () => {
  await show(vi.fn().mockRejectedValue(new Error("no such chat")));
  expect(notice()).toBeNull();
  expect(screen.queryByRole("alert")).toBeNull();
  expect((screen.getByRole("combobox", { name: "Message" }) as HTMLTextAreaElement).disabled).toBe(false);
});

// Требование «Когда предупреждение обновляется».
test("readiness is asked on open, on the turn start and end, and after the model, mode or price changes", async () => {
  const ask = vi.fn().mockResolvedValue(helpers());
  const { to } = await show(ask);
  let n = ask.mock.calls.length;
  const asks = async (v: SessionView) => {
    await to(v);
    expect(ask.mock.calls.length).toBe(++n);
  };
  expect(n).toBe(1);
  await asks(view({}, [tstTurn(1, "running")]));
  await asks(view({}, [tstTurn(1, "done")]));
  await asks(view({ Model: "sonnet" }, [tstTurn(1, "done")]));
  await asks(view({ Model: "sonnet", Mode: "plan" }, [tstTurn(1, "done")]));
  await asks(view({ Model: "sonnet", Mode: "plan", Slider: "cheap" }, [tstTurn(1, "done")]));
});

test("Check again removes the warning once the server answers", async () => {
  await show(vi.fn().mockResolvedValueOnce(DOWN).mockResolvedValue(helpers()));
  expect(notice()).not.toBeNull();
  await press("Check again");
  expect(notice()).toBeNull();
});

test("a late answer to an earlier check is ignored", async () => {
  let first: (h: chat.Helpers) => void = () => {};
  const ask = vi.fn().mockReturnValueOnce(new Promise((r) => (first = r))).mockResolvedValue(helpers());
  const { to } = await show(ask);
  await to(view({}, [tstTurn(1, "running")]));
  await act(async () => {
    first(DOWN);
    await flush();
  });
  expect(notice()).toBeNull();
});

// Требование «Скрытие предупреждения».
test("a hidden warning stays hidden in the project while the cause is the same", async () => {
  const { to } = await show(vi.fn().mockResolvedValue(DOWN));
  await press("Hide");
  expect(notice()).toBeNull();
  await to(view({}, [tstTurn(1, "running")]));
  expect(notice()).toBeNull();
  await to(view({ ID: "s2" }));
  expect(notice()).toBeNull();
  await to(view({ ID: "s3", Repo: "/src/other" }));
  expect(notice()).not.toBeNull();
});

test("chats in Plan and Build do not bring a hidden warning back", async () => {
  const both = helpers({ Explore: dead, Swarm: PROJECT });
  const ask = vi.fn(async (id: string) => (id === "plan" ? helpers({ Explore: dead }) : both));
  const { to } = await show(ask);
  await press("Hide");
  await to(view({ ID: "plan", Mode: "plan" }));
  expect(notice()).toBeNull();
  await to(view());
  expect(notice()).toBeNull();
});

test("a new cause shows the warning again", async () => {
  const { to } = await show(vi.fn().mockResolvedValueOnce(DOWN).mockResolvedValue(helpers({ Explore: dead, Swarm: PROJECT })));
  await press("Hide");
  await to(view({}, [tstTurn(1, "running")]));
  expect(text()).toMatch(/no toolchain/);
});

test("a cause that was fixed and came back shows the warning again", async () => {
  const { to } = await show(vi.fn().mockResolvedValueOnce(DOWN).mockResolvedValueOnce(helpers()).mockResolvedValue(DOWN));
  await press("Hide");
  await to(view({}, [tstTurn(1, "running")]));
  expect(notice()).toBeNull();
  await to(view({}, [tstTurn(1, "done")]));
  expect(notice()).not.toBeNull();
});
