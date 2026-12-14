import { vi } from "vitest";
import { TABS, TabsModel } from "./tabs";
import { fakeBackend } from "../test/fakeBackend";
import { flush, tstMessage, tstState, tstTurn } from "../test/state";

function setup(saved: unknown, states: Record<string, ReturnType<typeof tstState>> = {}) {
  const setUI = vi.fn();
  const backend = fakeBackend({
    app: { UIState: vi.fn().mockResolvedValue(saved), SetUIState: setUI },
    chat: {
      Open: vi.fn(async (id: string) => {
        if (!(id in states)) throw new Error(`chat session "${id}": not found`);
        return states[id];
      }),
      Stop: vi.fn(),
      Create: vi.fn(async () => ({ ID: "new" })),
    },
  });
  const model = new TabsModel(backend);
  return { backend, model, setUI };
}

// Перезапуск: те же четыре вкладки в том же порядке, с той же активной.
test("tabs come back after a restart in the same order with the same active one", async () => {
  const states = Object.fromEntries(["a", "b", "c", "d"].map((id) => [id, tstState(id)]));
  const first = setup({ open: [], active: "" }, states);
  await first.model.restore();
  for (const id of ["a", "b", "c", "d"]) first.model.open(id);
  first.model.move("d", 0);
  first.model.activate("b");
  const saved = first.setUI.mock.calls.at(-1)!;
  expect(saved[0]).toBe(TABS);
  expect(saved[1]).toEqual({ open: ["d", "a", "b", "c"], active: "b", last: {} });
  first.model.dispose();

  const second = setup(saved[1], states);
  await second.model.restore();
  await flush();
  const snap = second.model.snapshot();
  expect(snap.tabs.map((t) => t.id)).toEqual(["d", "a", "b", "c"]);
  expect(snap.active).toBe("b");
  expect(snap.tabs.every((t) => t.view !== null)).toBe(true);
});

test("a deleted chat drops out of the restored tabs", async () => {
  const { model } = setup({ open: ["a", "gone"], active: "gone" }, { a: tstState("a") });
  await model.restore();
  await flush();
  expect(model.snapshot().tabs.map((t) => t.id)).toEqual(["a"]);
  expect(model.snapshot().active).toBe("a");
});

// Вопрос в фоновой вкладке: вкладка показывает, что ждёт ответа.
test("a question in a background tab marks it as waiting", async () => {
  const { model, backend } = setup({ open: ["a", "b"], active: "a" }, { a: tstState("a"), b: tstState("b") });
  await model.restore();
  await flush();
  backend.emit({ SessionID: "b", Seq: 1, Kind: "turn", Turn: tstTurn(1, "running") });
  expect(model.snapshot().tabs[1].status).toBe("running");
  const card = { ID: 3, SessionID: "b", Turn: 1, Kind: "question", Payload: {}, CreatedAt: "" };
  backend.emit({ SessionID: "b", Seq: 2, Kind: "pending", Pending: card as never });
  expect(model.snapshot().tabs[1].status).toBe("waiting");
  expect(model.snapshot().tabs[0].status).toBe("idle");
});

test("a reply in a background tab is unread until the tab is opened; a failed turn is an error", async () => {
  const { model, backend } = setup({ open: ["a", "b"], active: "a" }, { a: tstState("a"), b: tstState("b") });
  await model.restore();
  await flush();
  backend.emit({ SessionID: "b", Seq: 1, Kind: "message", Message: tstMessage(7, "assistant", "done") });
  backend.emit({ SessionID: "a", Seq: 1, Kind: "message", Message: tstMessage(8, "assistant", "seen") });
  expect(model.snapshot().tabs.map((t) => t.status)).toEqual(["idle", "unread"]);
  model.activate("b");
  // Ответ, пришедший в активную вкладку, прочитан и после переключения.
  expect(model.snapshot().tabs[0].status).toBe("idle");
  model.activate("a");
  expect(model.snapshot().tabs[1].status).toBe("idle");
  backend.emit({ SessionID: "b", Seq: 2, Kind: "turn", Turn: tstTurn(1, "failed") });
  expect(model.snapshot().tabs[1].status).toBe("error");
});

// Закрытие вкладки диалог не удаляет; остановка — только по выбору.
test("closing a tab keeps the chat and stops the turn only when asked", async () => {
  const { model, backend } = setup({ open: ["a", "b", "c"], active: "b" }, { a: tstState("a"), b: tstState("b", { Turns: [tstTurn(1, "running")] }), c: tstState("c") });
  await model.restore();
  await flush();
  expect(model.running("b")).toBe(true);
  await model.close("b", false);
  expect(backend.chat.Stop).not.toHaveBeenCalled();
  expect(backend.chat.Delete).not.toHaveBeenCalled();
  expect(model.snapshot().tabs.map((t) => t.id)).toEqual(["a", "c"]);
  expect(model.snapshot().active).toBe("c");
  await model.close("c", true);
  expect(backend.chat.Stop).toHaveBeenCalledWith("c");
  expect(model.snapshot().active).toBe("a");
});

test("a deleted event closes the tab", async () => {
  const { model, backend } = setup({ open: ["a"], active: "a" }, { a: tstState("a") });
  await model.restore();
  await flush();
  backend.emit({ SessionID: "a", Seq: 1, Kind: "deleted" });
  expect(model.snapshot().tabs).toEqual([]);
});

// desktop-app «Вкладки проекта»: у каждого проекта своя активная вкладка.
function inRepo(id: string, repo: string) {
  return tstState(id, { Session: { ...tstState(id).Session, Repo: repo } });
}
const projectStates = { a1: inRepo("a1", "/a"), a2: inRepo("a2", "/a"), b1: inRepo("b1", "/b") };

test("a project shows its remembered tab, else its first, else none", async () => {
  const { model } = setup({ open: [], active: "" }, projectStates);
  await model.restore();
  for (const id of ["a1", "b1", "a2"]) model.open(id);
  await flush();
  model.activate("a2");
  model.showProject("/b");
  expect(model.snapshot().active).toBe("b1");
  model.showProject("/a");
  expect(model.snapshot().active).toBe("a2");
  model.showProject("/c");
  expect(model.snapshot().active).toBe("");
  expect(model.inProject("/a")).toEqual(["a1", "a2"]);
});

test("closing the active tab picks a neighbour of the same project, else none", async () => {
  const { model } = setup({ open: [], active: "" }, projectStates);
  await model.restore();
  for (const id of ["a1", "b1", "a2"]) model.open(id);
  await flush();
  model.activate("a2");
  await model.close("a2");
  expect(model.snapshot().active).toBe("a1");
  await model.close("a1");
  expect(model.snapshot().active).toBe("");
  expect(model.snapshot().tabs.map((t) => t.id)).toEqual(["b1"]);
});

test("remembered tabs of projects survive a restart", async () => {
  const { model } = setup({ open: ["a1", "a2", "b1"], active: "b1", last: { "/a": "a2", "/b": "b1" } }, projectStates);
  await model.restore();
  await flush();
  expect(model.snapshot().active).toBe("b1");
  model.showProject("/a");
  expect(model.snapshot().active).toBe("a2");
});

test("the neighbour that replaced a closed tab is what the project remembers", async () => {
  const states = { ...projectStates, a3: inRepo("a3", "/a") };
  const { model } = setup({ open: [], active: "" }, states);
  await model.restore();
  for (const id of ["a1", "a2", "a3", "b1"]) model.open(id);
  await flush();
  model.activate("a2");
  await model.close("a2");
  expect(model.snapshot().active).toBe("a3");
  model.showProject("/b");
  model.showProject("/a");
  expect(model.snapshot().active).toBe("a3");
});

test("a restart keeps no active tab when none was active", async () => {
  const { model } = setup({ open: ["a1", "b1"], active: "", last: {} }, projectStates);
  await model.restore();
  await flush();
  expect(model.snapshot().active).toBe("");
});
