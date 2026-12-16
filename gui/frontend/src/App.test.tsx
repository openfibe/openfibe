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
async function withTabs(over: Record<string, unknown> = {}, first: Record<string, unknown> = {}, runs: Record<string, unknown> = {}, chat: Record<string, unknown> = {}) {
  const { tstState, tstTurn, tstSession } = await import("./test/state");
  const states: Record<string, unknown> = {
    s1: tstState("s1", { Session: { ...tstSession("s1", "first", "/p") }, Turns: [tstTurn(1, "running")], ...first }),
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
      ...chat,
    },
    runs,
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

// openEnv открывает экран окружения: вход в него — из настроек.
const openEnv = async () => {
  const { default: userEvent } = await import("@testing-library/user-event");
  if (!screen.queryByRole("button", { name: "Check environment" })) await userEvent.click(screen.getByRole("button", { name: "Settings" }));
  await userEvent.click(await screen.findByRole("button", { name: "Check environment" }));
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

// desktop-app «Панель скрыта»: число работающих — на кнопке; видимость сохраняется.
test("a hidden agents panel shows how many agents work and remembers its state", async () => {
  const { candStart, stage } = await import("./test/runs");
  const { backend } = await withTabs({ agents_panel: false });
  const { act } = await import("@testing-library/react");
  act(() =>
    backend.emit({
      SessionID: "s1",
      Seq: 1,
      Kind: "run",
      Run: { ID: 4, SessionID: "s1", State: "running" },
    } as never),
  );
  act(() => backend.emit({ SessionID: "s1", Seq: 2, Kind: "run_progress", RunID: 4, RunEvent: stage("swarm", 0) } as never));
  act(() => backend.emit({ SessionID: "s1", Seq: 3, Kind: "run_progress", RunID: 4, RunEvent: candStart(1, "surgical", 0) } as never));
  expect(screen.queryByRole("complementary", { name: "Agents" })).toBeNull();
  // Работает один кандидат: оркестратора в снимке теста нет.
  const button = await screen.findByRole("button", { name: "Agents (1 working)" });
  const { default: userEvent } = await import("@testing-library/user-event");
  await userEvent.click(button);
  expect(screen.getByRole("complementary", { name: "Agents" })).toBeTruthy();
  expect(backend.app.SetUIState).toHaveBeenCalledWith("agents_panel", true);
  await userEvent.click(screen.getByRole("button", { name: "Agents" }));
  expect(backend.app.SetUIState).toHaveBeenLastCalledWith("agents_panel", false);
});

// desktop-app «Просмотрщик файлов»: файл из дерева, из поиска и по ⌘P открывается рядом с диалогом.
test("files open beside the chat from the tree, the search and the keyboard", async () => {
  const { backend } = await withTabs();
  const read = vi.fn(async (_root: string, path: string) => ({ Path: path, Size: 3, Binary: false, Truncated: false, Text: `in ${path}\n`, Version: "1" }));
  Object.assign(backend.files, {
    List: vi.fn(async () => ({ Entries: [{ Name: "a.txt", Path: "a.txt", Kind: "file", Ignored: false, Size: 3, Target: "" }], Omitted: 0 })),
    Read: read,
    Grep: vi.fn(async () => ({ Matches: [{ Path: "b.txt", Line: 1, Text: "in b.txt" }], Truncated: false })),
  });
  Object.assign(backend.chat, { Files: vi.fn(async () => ["c.txt"]) });
  const { default: userEvent } = await import("@testing-library/user-event");

  await userEvent.click(screen.getByRole("button", { name: "Files" }));
  await userEvent.click(await screen.findByRole("button", { name: "a.txt" }));
  expect(await screen.findByRole("region", { name: "File a.txt" })).toBeTruthy();
  // Диалог остаётся на месте.
  expect(screen.getByRole("tab", { name: /first/ })).toBeTruthy();

  await userEvent.click(screen.getByRole("button", { name: "Search" }));
  await userEvent.type(screen.getByLabelText("Search in files"), "in{Enter}");
  await userEvent.click(await screen.findByRole("button", { name: /1 in b\.txt/ }));
  expect(await screen.findByRole("region", { name: "File b.txt" })).toBeTruthy();

  await press("p");
  await userEvent.type(screen.getByLabelText("Open file by name"), "c{Enter}");
  expect(await screen.findByRole("region", { name: "File c.txt" })).toBeTruthy();
  expect(screen.queryByRole("dialog", { name: "Open file" })).toBeNull();

  await userEvent.click(screen.getByRole("button", { name: "Close file" }));
  expect(screen.queryByRole("region", { name: /^File / })).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "History" }));
  expect(screen.queryByRole("region", { name: "Files" })).toBeNull();
});

// desktop-app «Просмотр изменений»: рабочая копия и диалог активной вкладки, диф рядом с диалогом.
test("changes of the working copy and of the open chat show their diff beside the chat", async () => {
  const { backend } = await withTabs();
  const fd = (Path: string) => ({ Path, Added: 1, Removed: 0, Binary: false, Large: false, Patch: `diff --git a/${Path} b/${Path}\n@@ -0,0 +1 @@\n+x\n` });
  Object.assign(backend.chat, {
    WorkingChanges: vi.fn(async () => ({ Files: [fd("a.go"), fd("mine.go")], Omitted: 0, Unavailable: "" })),
    SessionChanges: vi.fn(async () => ({ Files: [fd("a.go")], Omitted: 0, Unavailable: "" })),
  });
  Object.assign(backend.files, {
    Read: vi.fn(async (_root: string, path: string) => ({ Path: path, Size: 2, Binary: false, Truncated: false, Text: "x\n", Version: "1" })),
  });
  const { default: userEvent } = await import("@testing-library/user-event");

  await userEvent.click(screen.getByRole("button", { name: "Changes" }));
  await userEvent.click(await screen.findByRole("button", { name: /mine\.go/ }));
  expect(await screen.findByRole("region", { name: "Diff of mine.go" })).toBeTruthy();
  expect(screen.getByRole("tab", { name: /first/ })).toBeTruthy();

  await userEvent.click(screen.getByRole("button", { name: "This chat" }));
  await waitFor(() => expect(backend.chat.SessionChanges).toHaveBeenCalledWith("s1"));
  // mine.go диалог не менял — его диф закрылся.
  await waitFor(() => expect(screen.queryByRole("region", { name: /^Diff of/ })).toBeNull());
  await userEvent.click(await screen.findByRole("button", { name: /a\.go/ }));
  await userEvent.click(await screen.findByRole("button", { name: "Open file" }));
  expect(await screen.findByRole("region", { name: "File a.go" })).toBeTruthy();
  expect(screen.queryByRole("region", { name: /^Diff of/ })).toBeNull();
});

// desktop-app «Прогоны»: прогон и сводка журнала открываются рядом с диалогом.
test("runs and the journal summary open beside the chat", async () => {
  const { backend } = await withTabs();
  Object.assign(backend.runs, {
    List: vi.fn(async () => [{ ID: "t1", Task: "fix it", Status: "READY_FOR_REVIEW", EntryMode: "", Slider: "cheap", StartedAt: "", WallSeconds: 1, PaidCalls: 0, MaxPaidCalls: 1, Candidates: 0, WinnerIndex: 0, Error: "", Broken: "" }]),
    Load: vi.fn(async () => ({ ID: "t1", Task: "fix it", Plan: null, Candidates: [], Report: { task_id: "t1", status: "READY_FOR_REVIEW", slider: "cheap", candidates: [], paid_calls: 0, max_paid_calls: 1, local_in_tokens: 0, local_out_tokens: 0, wall_sec: 1, gate_cmd: "", gate_mode: "", gate_timeout_sec: 0, run_dir: "" } })),
    Summary: vi.fn(async () => ({ Cells: [], MinN: 5, Columns: ["class"], Rows: [["bugfix"]] })),
  });
  const { default: userEvent } = await import("@testing-library/user-event");
  await userEvent.click(screen.getByRole("button", { name: "Runs" }));
  await userEvent.click(await screen.findByRole("button", { name: /fix it/ }));
  expect(await screen.findByRole("region", { name: "Run t1" })).toBeTruthy();
  expect(screen.getByRole("tab", { name: /first/ })).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Journal summary" }));
  expect(await screen.findByRole("table", { name: "Journal summary" })).toBeTruthy();
  expect(screen.queryByRole("region", { name: "Run t1" })).toBeNull();
});

// chat-swarm «Итог прогона»: диф победителя открывается из карточки в ленте.
test("the winner's diff opens beside the chat from the run card", async () => {
  const run = {
    ID: 4, SessionID: "s1", Card: 0, Task: "fix it", Reason: "", Slider: "cheap", Base: "abc", Dirty: [], State: "finished",
    TaskID: "t1", Status: "READY_FOR_REVIEW", RunDir: "", Error: "", PaidCalls: 1, Noted: true, CreatedAt: "", QueuedAt: "", StartedAt: "", EndedAt: "",
  };
  const patch = "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-a\n+won\n";
  const cand = { index: 1, lens: "minimal", gate_passed: true, timed_out: false, duration: 1e9 };
  const runs = {
    Load: vi.fn(async () => ({
      ID: "t1", Task: "fix it", Plan: null,
      Candidates: [{ Label: "c1", Result: cand, Patch: patch, GateLog: "", GateLogCut: false, Problem: "" }],
      Report: { task_id: "t1", status: "READY_FOR_REVIEW", slider: "cheap", winner_index: 1, candidates: [cand], paid_calls: 1, max_paid_calls: 1, local_in_tokens: 0, local_out_tokens: 0, wall_sec: 1, gate_cmd: "", gate_mode: "", gate_timeout_sec: 0, run_dir: "" },
    })),
  };
  await withTabs({}, { Swarm: { Slider: "cheap", Ceilings: null, Unavailable: "", Runs: [run], Progress: null } }, runs);
  const { default: userEvent } = await import("@testing-library/user-event");
  await userEvent.click(await screen.findByRole("button", { name: "Show winner diff" }));
  const c = await screen.findByRole("region", { name: "Candidate c1" });
  expect(c.textContent).toContain("+won");
  expect(screen.getByRole("region", { name: "Run t1" })).toBeTruthy();
});

// add-gui 5.8: экран настроек открывается из шапки для активного проекта и
// сменяет экран окружения.
test("the settings screen opens from the header for the active project", async () => {
  const { backend } = await withTabs();
  const { default: userEvent } = await import("@testing-library/user-event");
  await userEvent.click(screen.getByRole("button", { name: "Settings" }));
  expect(await screen.findByRole("region", { name: "Settings" })).toBeTruthy();
  expect(backend.settings.Load).toHaveBeenCalledWith("/p");
  expect(screen.queryByRole("region", { name: "Environment" })).toBeNull();
  await openEnv();
  expect(await screen.findByRole("region", { name: "Environment" })).toBeTruthy();
  expect(screen.queryByRole("region", { name: "Settings" })).toBeNull();
  expect(screen.getByRole("button", { name: "Settings" }).getAttribute("aria-pressed")).toBe("false");
  await userEvent.click(screen.getByRole("button", { name: "Settings" }));
  await userEvent.click(screen.getByRole("button", { name: "Settings" }));
  expect(screen.queryByRole("region", { name: "Settings" })).toBeNull();
  expect(screen.getByRole("tab", { name: /first/ })).toBeTruthy();
});

// warn-unavailable-helpers «Настройки исправлены»: из предупреждения — в настройки, после них проверка заново.
test("the helpers warning opens the settings and is gone once they are fixed", async () => {
  const ok = { Profile: "stand", Address: "http://s", Problem: "", Detail: "" };
  let helpers = { DefaultLocal: "basalt", DefaultProblem: "missing", Explore: ok, Swarm: { Profile: "basalt", Address: "", Problem: "missing", Detail: "" } };
  const { tstSession } = await import("./test/state");
  await withTabs({}, { Session: { ...tstSession("s1", "first", "/p"), Model: "opus" }, Turns: [] }, {}, {
    Models: vi.fn().mockResolvedValue([{ Name: "opus", Paid: true }]),
    Helpers: vi.fn(async () => helpers),
  });
  const { default: userEvent } = await import("@testing-library/user-event");
  await userEvent.click(await screen.findByRole("button", { name: "Open Settings" }));
  expect(await screen.findByRole("region", { name: "Settings" })).toBeTruthy();
  helpers = { DefaultLocal: "stand", DefaultProblem: "", Explore: ok, Swarm: ok };
  await userEvent.click(screen.getByRole("button", { name: "← Back to chats" }));
  await screen.findByRole("combobox", { name: "Message" });
  await waitFor(() => expect(screen.queryByRole("status", { name: "Helpers unavailable" })).toBeNull());
});

// add-gui 5.10: из настроек и окружения в диалог возвращает «Back to chats» и
// щелчок по вкладке; поиск файла открывается с клавиатуры, кнопки в заголовке нет.
test("back to chats, a tab click and find file from the keyboard", async () => {
  await withTabs();
  const { default: userEvent } = await import("@testing-library/user-event");
  expect(screen.queryByRole("button", { name: "← Back to chats" })).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "Settings" }));
  expect(await screen.findByRole("region", { name: "Settings" })).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "← Back to chats" }));
  expect(screen.queryByRole("region", { name: "Settings" })).toBeNull();
  expect(screen.queryByRole("button", { name: "← Back to chats" })).toBeNull();

  await openEnv();
  expect(await screen.findByRole("region", { name: "Environment" })).toBeTruthy();
  await userEvent.click(screen.getByRole("tab", { name: /second/ }));
  expect(screen.queryByRole("region", { name: "Environment" })).toBeNull();
  expect(screen.getByRole("tab", { name: /second/ }).getAttribute("aria-selected")).toBe("true");

  expect(screen.queryByRole("button", { name: /^Find file/ })).toBeNull();
  await press("p");
  expect(screen.getByRole("dialog", { name: "Open file" })).toBeTruthy();
});

// Ревью 5.10: переход к вкладке с клавиатуры и открытие из истории тоже возвращают к диалогу.
test("a keyboard tab switch and a history pick leave the settings and environment screens", async () => {
  const { tstSession } = await import("./test/state");
  await withTabs({}, {}, {}, { List: vi.fn().mockResolvedValue([tstSession("s1", "first", "/p")]) });
  const { default: userEvent } = await import("@testing-library/user-event");
  await openEnv();
  expect(await screen.findByRole("region", { name: "Environment" })).toBeTruthy();
  await press("2");
  expect(screen.queryByRole("region", { name: "Environment" })).toBeNull();
  expect(screen.getByRole("tab", { name: /second/ }).getAttribute("aria-selected")).toBe("true");

  await openEnv();
  expect(await screen.findByRole("region", { name: "Environment" })).toBeTruthy();
  const history = screen.getByRole("region", { name: "History" });
  const { within } = await import("@testing-library/react");
  await userEvent.click(await within(history).findByRole("button", { name: "first" }));
  expect(screen.queryByRole("region", { name: "Environment" })).toBeNull();
});

// add-gui 5.9: размер шрифта из ui_state и смена темы из настроек — без перезапуска.
test("the font size is applied and a theme change applies at once", async () => {
  const { backend } = await withTabs({ font_size: 17, theme: "light" });
  await waitFor(() => expect(document.documentElement.style.fontSize).toBe("17px"));
  await waitFor(() => expect(document.documentElement.dataset.theme).toBe("light"));
  const { savePref } = await import("./prefs");
  const { act } = await import("@testing-library/react");
  await act(() => savePref(backend, "theme", "dark"));
  expect(document.documentElement.dataset.theme).toBe("dark");
});

// Сценарий 7.3: название, которое диалог получает после первого ответа, сразу видно в истории.
test("a chat renamed by its first reply shows the new title in the history", async () => {
  const { tstSession } = await import("./test/state");
  let title = "";
  const list = vi.fn(async () => [{ ...tstSession("s1", title, "/p") }]);
  const { backend } = await withTabs({}, {}, {}, { List: list });
  await waitFor(() => expect(list).toHaveBeenCalled());
  expect(screen.queryByRole("button", { name: "Clamp question" })).toBeNull();
  title = "Clamp question";
  const { act } = await import("@testing-library/react");
  act(() => backend.emit({ SessionID: "s1", Seq: 1, Kind: "session", Session: { ...tstSession("s1", title, "/p") } } as never));
  expect(await screen.findByRole("button", { name: "Clamp question" })).toBeTruthy();
});
