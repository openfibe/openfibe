import { render, screen, waitFor } from "@testing-library/react";
import { vi } from "vitest";
import { BackendContext } from "./api/backend";
import { App, WORKSPACE } from "./App";
import { fakeBackend } from "./test/fakeBackend";

const envReport = { Items: [], PATH: { Path: "", FromShell: true, Reason: "" } };

test("first start without projects shows the environment", async () => {
  const backend = fakeBackend({
    app: { UIState: vi.fn().mockResolvedValue(null), CheckEnv: vi.fn().mockResolvedValue(envReport), RecentProjects: vi.fn().mockResolvedValue([]) },
  });
  render(
    <BackendContext.Provider value={backend}>
      <App />
    </BackendContext.Provider>,
  );
  expect(await screen.findByRole("region", { name: "Environment" })).toBeTruthy();
});

test("open projects come back after a restart", async () => {
  const ws = { projects: [{ Root: "/a", Name: "a" }, { Root: "/b", Name: "b" }], active: "/b" };
  const uiState = vi.fn().mockResolvedValue(ws);
  const backend = fakeBackend({ app: { UIState: uiState, RecentProjects: vi.fn().mockResolvedValue([]) } });
  render(
    <BackendContext.Provider value={backend}>
      <App />
    </BackendContext.Provider>,
  );
  await waitFor(() => expect(screen.getByRole("button", { name: "b" }).getAttribute("aria-pressed")).toBe("true"));
  expect(uiState).toHaveBeenCalledWith(WORKSPACE);
  expect(screen.queryByRole("region", { name: "Environment" })).toBeNull();
});

// Окно с двумя вкладками проекта /p: s1 работает, s2 нет.
async function withTabs(over: Record<string, unknown> = {}) {
  const { tstState, tstTurn, tstSession } = await import("./test/state");
  const states: Record<string, unknown> = {
    s1: tstState("s1", { Session: { ...tstSession("s1", "first", "/p") }, Turns: [tstTurn(1, "running")] }),
    s2: tstState("s2", { Session: { ...tstSession("s2", "second", "/p") } }),
    s3: tstState("s3", { Session: { ...tstSession("s3", "third", "/p") } }),
  };
  const ui: Record<string, unknown> = {
    [WORKSPACE]: { projects: [{ Root: "/p", Name: "p" }], active: "/p" },
    tabs: { open: ["s1", "s2"], active: "s1" },
    ...over,
  };
  const backend = fakeBackend({
    app: { UIState: vi.fn(async (k: string) => ui[k] ?? null), RecentProjects: vi.fn().mockResolvedValue([]) },
    chat: {
      Open: vi.fn(async (id: string) => states[id]),
      Create: vi.fn().mockResolvedValue({ ID: "s3" }),
      ActionDiffs: vi.fn().mockResolvedValue([]),
      Models: vi.fn().mockResolvedValue([]),
    },
  });
  render(
    <BackendContext.Provider value={backend}>
      <App />
    </BackendContext.Provider>,
  );
  await screen.findByRole("tab", { name: /second/ });
  const selected = () => screen.getAllByRole("tab").find((t) => t.getAttribute("aria-selected") === "true")?.textContent;
  return { backend, selected };
}

const press = async (k: string, mods: { shift?: boolean; ctrl?: boolean } = {}) => {
  const { act } = await import("@testing-library/react");
  const mac = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);
  act(() => {
    window.dispatchEvent(
      new KeyboardEvent("keydown", { key: k, metaKey: !mods.ctrl && mac, ctrlKey: !!mods.ctrl || !mac, shiftKey: !!mods.shift }),
    );
  });
};

// desktop-app «Оформление и клавиатура»: вкладки, остановка, создание — с клавиатуры.
test("tabs switch, stop and open from the keyboard", async () => {
  const { backend, selected } = await withTabs();
  expect(selected()).toContain("first");
  await press("2");
  expect(selected()).toContain("second");
  await press("Tab", { ctrl: true });
  expect(selected()).toContain("first");
  await press("Tab", { ctrl: true, shift: true });
  expect(selected()).toContain("second");
  await press("9");
  expect(selected()).toContain("second");
  await press("1");
  await press(".");
  expect(backend.chat.Stop).toHaveBeenCalledWith("s1");
  await press("t");
  await waitFor(() => expect(backend.chat.Create).toHaveBeenCalledWith("/p"));
  await waitFor(() => expect(selected()).toContain("third"));
});

test("closing a working tab from the keyboard asks first", async () => {
  await withTabs();
  await press("w");
  expect(screen.getByRole("alertdialog", { name: "Close a working chat" })).toBeTruthy();
});

test("stop from the keyboard leaves an idle chat alone", async () => {
  const { backend } = await withTabs({ tabs: { open: ["s1", "s2"], active: "s2" } });
  await press(".");
  expect(backend.chat.Stop).not.toHaveBeenCalled();
});

// desktop-app «Уведомления»: щелчок по уведомлению открывает вкладку диалога.
test("a clicked notification opens its chat", async () => {
  const { backend, selected } = await withTabs();
  const { act } = await import("@testing-library/react");
  act(() => backend.openChat("s3"));
  await waitFor(() => expect(selected()).toContain("third"));
});

test("the saved theme is applied", async () => {
  await withTabs({ theme: "dark" });
  await waitFor(() => expect(document.documentElement.dataset.theme).toBe("dark"));
});

test("the previous tab of the first is the last", async () => {
  const { selected } = await withTabs({ tabs: { open: ["s1", "s2", "s3"], active: "s1" } });
  await screen.findByRole("tab", { name: /third/ });
  await press("[", { shift: true });
  expect(selected()).toContain("third");
  await press("]", { shift: true });
  expect(selected()).toContain("first");
});
