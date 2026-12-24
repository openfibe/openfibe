// desktop-app «Вкладки проекта»: полоса вкладок — только активного проекта,
// строкой под проектами; у каждого проекта своя активная вкладка.
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "./api/backend";
import { App, WORKSPACE } from "./App";
import { fakeBackend } from "./test/fakeBackend";
import { tstSession, tstState, tstTurn } from "./test/state";

const A = { Root: "/a", Name: "a" };
const B = { Root: "/b", Name: "b" };
const C = { Root: "/c", Name: "c" };
const titles: Record<string, string> = { a1: "alpha one", a2: "alpha two", b1: "beta one", b2: "beta two" };

async function mount(opts: {
  active: string;
  tabActive: string;
  last?: Record<string, string>;
  waitingB?: boolean;
  failedB2?: boolean;
  projects?: (typeof A)[];
  recent?: (typeof A)[];
}) {
  const pending = [{ ID: 3, SessionID: "b1", Turn: 1, Kind: "question", Payload: {}, CreatedAt: "" }];
  const states: Record<string, unknown> = {
    a1: tstState("a1", { Session: tstSession("a1", titles.a1, "/a") }),
    a2: tstState("a2", { Session: tstSession("a2", titles.a2, "/a") }),
    b1: tstState("b1", { Session: tstSession("b1", titles.b1, "/b"), ...(opts.waitingB ? { Pending: pending as never } : {}) }),
    b2: tstState("b2", { Session: tstSession("b2", titles.b2, "/b"), ...(opts.failedB2 ? { Turns: [tstTurn(1, "failed")] } : {}) }),
  };
  const ui: Record<string, unknown> = {
    [WORKSPACE]: { projects: opts.projects ?? [A, B], active: opts.active },
    tabs: { open: ["a1", "b1", "a2", "b2"], active: opts.tabActive, last: opts.last },
  };
  const backend = fakeBackend({
    app: {
      UIState: vi.fn(async (k: string) => ui[k] ?? null),
      RecentProjects: vi.fn().mockResolvedValue(opts.recent ?? []),
      OpenProject: vi.fn(async (dir: string) => (opts.recent ?? []).find((p) => p.Root === dir)),
    },
    chat: { Open: vi.fn(async (id: string) => states[id]), ActionDiffs: vi.fn().mockResolvedValue([]), Models: vi.fn().mockResolvedValue([]) },
  });
  render(
    <BackendContext.Provider value={backend}>
      <App />
    </BackendContext.Provider>,
  );
  if (opts.tabActive) await screen.findByRole("tab", { name: new RegExp(titles[opts.tabActive]) });
  else {
    await waitFor(() => expect(backend.chat.Open).toHaveBeenCalledTimes(4));
    await act(async () => {});
  }
  return backend;
}

const shown = () => screen.queryAllByRole("tab").map((t) => t.textContent ?? "");
const selected = () => screen.getAllByRole("tab").find((t) => t.getAttribute("aria-selected") === "true")?.textContent ?? "";

test("dragging reorders only the source strip and saves without activating", async () => {
  const backend = await mount({ active: "/a", tabActive: "a2", projects: [A, B, C] });
  const drag = (source: HTMLElement, target?: HTMLElement, buttons = 1) => {
    const pointer = { pointerId: 1, buttons, clientX: 10 };
    const hit = Object.getOwnPropertyDescriptor(document, "elementFromPoint");
    Object.defineProperty(document, "elementFromPoint", { configurable: true, value: () => target ?? null });
    fireEvent.pointerDown(source, pointer);
    fireEvent.pointerMove(source, { ...pointer, clientX: 100 });
    if (target) fireEvent.pointerUp(source, { ...pointer, clientX: 100 });
    else fireEvent.pointerCancel(source, pointer);
    if (hit) Object.defineProperty(document, "elementFromPoint", hit);
    else Reflect.deleteProperty(document, "elementFromPoint");
  };
  const project = (name: string) => screen.getByRole("button", { name });
  const order = () => Array.from(document.querySelectorAll(".project > button:first-child"), b => b.textContent);
  drag(project("a"), project("c"), 0);
  expect(order()).toEqual(["b", "c", "a"]);
  expect(backend.app.SetUIState).toHaveBeenCalledWith(WORKSPACE, { projects: [B, C, A], active: "/a" });
  drag(project("a"), project("b"));
  expect(order()).toEqual(["a", "b", "c"]);
  const [first] = screen.getAllByRole("tab");
  drag(first);
  drag(first, first);
  drag(first, project("c"));
  expect(shown()).toEqual(["alpha one", "alpha two"]);
  drag(first, screen.getByRole("button", { name: "Close alpha two" }));
  expect(shown()).toEqual(["alpha two", "alpha one"]);
  expect(selected()).toMatch(/alpha two/);
  expect(pressed("a")).toBe("true");
  await waitFor(() => expect(savedTabs(backend)).toMatchObject({
    open: ["a2", "b1", "a1", "b2"], active: "a2",
  }));
});

test("switching projects shows their own tabs and brings back the active one", async () => {
  await mount({ active: "/a", tabActive: "a2", last: { "/a": "a2", "/b": "b1" } });
  expect(shown().join()).toMatch(/alpha one.*alpha two/);
  expect(shown().join()).not.toMatch(/beta/);
  await userEvent.click(screen.getByRole("button", { name: "b" }));
  await waitFor(() => expect(shown().join()).toMatch(/beta one.*beta two/));
  expect(shown().join()).not.toMatch(/alpha/);
  expect(selected()).toMatch(/beta one/);
  await userEvent.click(screen.getByRole("button", { name: "a" }));
  await waitFor(() => expect(selected()).toMatch(/alpha two/));
});

test("a project without tabs shows an empty strip with the new chat button", async () => {
  await mount({ active: "/a", tabActive: "a1", projects: [A, B, C] });
  await userEvent.click(screen.getByRole("button", { name: "c" }));
  await waitFor(() => expect(screen.queryAllByRole("tab")).toEqual([]));
  expect(screen.getByRole("button", { name: "New chat" })).toBeTruthy();
});

test("a hidden project shows that its tab waits for you, above an error, until answered", async () => {
  const backend = await mount({ active: "/a", tabActive: "a1", waitingB: true, failedB2: true });
  const mark = await screen.findByRole("img", { name: "waiting for you" });
  expect(mark.closest(".project")?.textContent).toContain("b");
  expect(screen.getAllByRole("img", { name: /waiting|working|error|new reply/ })).toHaveLength(1);
  act(() => backend.emit({ SessionID: "b1", Seq: 1, Kind: "resolved", Resolved: 3 } as never));
  expect(await screen.findByRole("img", { name: "error" })).toBeTruthy();
  expect(screen.queryByRole("img", { name: "waiting for you" })).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "b" }));
  await waitFor(() => expect(screen.queryByRole("img", { name: "error" })).toBeNull());
});

test("a notification about another project's chat switches the project", async () => {
  const backend = await mount({ active: "/a", tabActive: "a1" });
  act(() => backend.openChat("b2"));
  await waitFor(() => expect(screen.getByRole("button", { name: "b" }).getAttribute("aria-pressed")).toBe("true"));
  expect(selected()).toMatch(/beta two/);
});

test("tab keys walk the active project's tabs", async () => {
  const backend = await mount({ active: "/b", tabActive: "b2", last: { "/b": "b2" } });
  const mac = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);
  const press = (key: string, ctrl = false) =>
    act(() => {
      window.dispatchEvent(new KeyboardEvent("keydown", { key, metaKey: !ctrl && mac, ctrlKey: ctrl || !mac }));
    });
  press("1");
  await waitFor(() => expect(selected()).toMatch(/beta one/));
  press("9");
  await waitFor(() => expect(selected()).toMatch(/beta two/));
  press("Tab", true);
  await waitFor(() => expect(selected()).toMatch(/beta one/));
  press("w");
  await waitFor(() => expect(shown().join()).not.toMatch(/beta one/));
  expect(selected()).toMatch(/beta two/);
  expect(shown().join()).not.toMatch(/alpha/);
  expect(backend.chat.Stop).not.toHaveBeenCalled();
});

test("a notification about a closed project's chat opens the project again", async () => {
  const backend = await mount({ active: "/a", tabActive: "a1", projects: [A] });
  expect(screen.queryByRole("button", { name: "b" })).toBeNull();
  act(() => backend.openChat("b1"));
  await waitFor(() => expect(screen.getByRole("button", { name: "b" }).getAttribute("aria-pressed")).toBe("true"));
  expect(selected()).toMatch(/beta one/);
});

test("the tab strip is its own row under the projects", async () => {
  await mount({ active: "/a", tabActive: "a1" });
  const header = document.querySelector("header.titlebar")!;
  const strip = screen.getByRole("tablist", { name: "Chats" });
  expect(header.contains(strip)).toBe(false);
  expect(header.compareDocumentPosition(strip) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(header.contains(screen.getByRole("navigation", { name: "Projects" }))).toBe(true);
});

const pressed = (name: string) => screen.getByRole("button", { name }).getAttribute("aria-pressed");
const savedTabs = (b: ReturnType<typeof fakeBackend>) =>
  (b.app.SetUIState as ReturnType<typeof vi.fn>).mock.calls.filter((c) => c[0] === "tabs").at(-1)?.[1];

test("opening a new project shows its empty strip, not the previous project's chat", async () => {
  const backend = await mount({ active: "/a", tabActive: "a1", recent: [C] });
  const recent = await screen.findByRole("combobox", { name: "Recent projects" });
  await userEvent.selectOptions(recent, "/c");
  await waitFor(() => expect(pressed("c")).toBe("true"));
  await waitFor(() => expect(screen.queryAllByRole("tab")).toEqual([]));
  expect(screen.queryByRole("textbox", { name: "Message" })).toBeNull();
  const before = savedTabs(backend);
  const mac = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);
  act(() => {
    window.dispatchEvent(new KeyboardEvent("keydown", { key: "w", metaKey: mac, ctrlKey: !mac }));
  });
  await act(async () => {});
  expect(savedTabs(backend)).toEqual(before);
  expect(screen.queryByRole("button", { name: "c" })).toBeTruthy();
});

test("a restart in a project without tabs stays in it", async () => {
  await mount({ active: "/c", tabActive: "", projects: [A, B, C] });
  expect(pressed("c")).toBe("true");
  expect(screen.queryAllByRole("tab")).toEqual([]);
});

test("a pending new chat cannot be duplicated by click or shortcut, and a failure allows retry", async () => {
  const backend = await mount({ active: "/a", tabActive: "a1" });
  const create = vi.mocked(backend.chat.Create);
  let reject!: (error: Error) => void;
  create.mockImplementationOnce(() => new Promise((_, fail) => { reject = fail; }));
  const button = screen.getByRole("button", { name: "New chat" }) as HTMLButtonElement;
  await userEvent.click(button);
  expect(button.disabled).toBe(true);
  expect(button.getAttribute("aria-busy")).toBe("true");
  await userEvent.click(button);
  const mac = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);
  act(() => {
    window.dispatchEvent(new KeyboardEvent("keydown", { key: "t", metaKey: mac, ctrlKey: !mac }));
  });
  expect(create).toHaveBeenCalledTimes(1);
  await act(async () => reject(new Error("cannot create chat")));
  expect(button.disabled).toBe(false);
  expect(await screen.findByText(/cannot create chat/)).toBeTruthy();

  const session = tstSession("new", "newly opened", "/a");
  create.mockResolvedValueOnce(session);
  vi.mocked(backend.chat.Open).mockResolvedValueOnce(tstState("new", { Session: session }));
  await userEvent.click(button);
  await waitFor(() => expect(selected()).toContain("newly opened"));
  expect(screen.queryByText(/cannot create chat/)).toBeNull();
});
