import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import type { chat } from "../api/models";
import { fromState, type SessionView } from "../chat/session";
import { fakeBackend, type FakeBackend } from "../test/fakeBackend";
import { tstSession, tstState, tstTurn, tstUsage } from "../test/state";
import { Composer } from "./Composer";

const MODELS: chat.ModelChoice[] = [
  { Name: "local", Paid: false, Claude: false, WebSearch: false, Unavailable: "" },
  { Name: "opus", Paid: true, Claude: true, WebSearch: true, Unavailable: "claude is not installed or not on PATH" },
  { Name: "payloc", Paid: true, Claude: false, WebSearch: false, Unavailable: "" },
  { Name: "haiku-api", Paid: true, Claude: false, WebSearch: true, Unavailable: "" },
];
const CEILINGS = { cheap: 1, balanced: 5, quality: 8 };

function view(over: Partial<chat.State> = {}, session: Partial<ReturnType<typeof tstSession>> = {}): SessionView {
  return fromState(
    tstState("s", {
      Session: { ...tstSession("s"), Model: "local", ...session },
      Swarm: { Slider: "balanced", Ceilings: CEILINGS, Unavailable: "", Runs: [], Proposals: null, Progress: null },
      ...over,
    }),
  );
}

function backend(chatOver: Record<string, unknown> = {}): FakeBackend {
  return fakeBackend({
    chat: {
      Models: vi.fn().mockResolvedValue(MODELS),
      Files: vi.fn().mockResolvedValue(["main.go", "cmd/fibe/main.go", "pkg/a b.go", "README.md"]),
      Skills: vi.fn().mockResolvedValue([
        { Name: "plain", Description: "does plain things" },
        { Name: "deploy", Description: "ships it" },
      ]),
      ...chatOver,
    },
  });
}

function show(v: SessionView, b = backend()) {
  const r = render(
    <BackendContext.Provider value={b}>
      <Composer view={v} />
    </BackendContext.Provider>,
  );
  const rerender = (next: SessionView) =>
    r.rerender(
      <BackendContext.Provider value={b}>
        <Composer view={next} />
      </BackendContext.Provider>,
    );
  return { b, ...r, rerender };
}

test("swarm controls remain available without an active turn", async () => {
  const v = view();
  const run = (State: string) => ({ ID: 50, State }) as NonNullable<typeof v.swarm.Runs>[number];
  v.swarm.Runs = [run("queued"), { ...run("finished"), ID: 49 }];
  const { b, rerender } = show(v);
  expect(screen.queryByText(/run #49/)).toBeNull();
  await userEvent.click(screen.getByText("Cancel run #50"));
  for (const state of ["trying", "running"]) {
    rerender({ ...v, swarm: { ...v.swarm, Runs: [run(state)] } });
    await userEvent.click(screen.getByText("Stop run #50"));
  }
  expect(b.chat.StopSwarm).toHaveBeenCalledTimes(3);
  expect(b.chat.StopSwarm).toHaveBeenCalledWith("s", 50);
  expect(b.chat.Stop).not.toHaveBeenCalled();
  rerender(view());
  expect(screen.queryByText(/run #50/)).toBeNull();
});

const box = () => screen.getByRole("combobox", { name: "Message" }) as HTMLTextAreaElement;

test("local route is explicit, independent of price and applies once", async () => {
  const SendRouted = vi.fn().mockResolvedValue(undefined);
  show(view(), backend({SendRouted}));
  const route = screen.getByLabelText("Execution") as HTMLSelectElement;
  expect(route.value).toBe("auto");
  await userEvent.selectOptions(route, "local");
  fireEvent.change(box(), { target: { value: "fix title" } });
  await userEvent.click(screen.getByRole("button", {name: "Send"}));
  await waitFor(() => expect(SendRouted).toHaveBeenCalledWith("s","local","fix title",[]));
  expect(route.value).toBe("auto");
});

// desktop-app «Переключение в один щелчок» и chat-swarm «Потолки».
test("the price switch moves at once and shows the ceilings", async () => {
  let done!: () => void;
  const set = vi.fn(() => new Promise<void>((r) => (done = r)));
  show(view(), backend({ SetSlider: set }));
  const group = screen.getByRole("radiogroup", { name: "Swarm price" });
  expect(group.textContent).toContain("Cheap ≤1 paid");
  expect(group.textContent).toContain("Balanced ≤5 paid");
  expect(group.textContent).toContain("Power ≤8 paid");
  expect(within(group).getByText("Cheap").closest("label")?.title).toBe("At most 1 paid call per swarm run");
  expect(within(group).getByText("Power").closest("label")?.title).toBe("At most 8 paid calls per swarm run");
  await userEvent.click(within(group).getByRole("radio", { name: /Cheap/ }));
  expect((within(group).getByRole("radio", { name: /Cheap/ }) as HTMLInputElement).checked).toBe(true);
  expect(set).toHaveBeenCalledWith("s", "cheap");
  act(() => done());
});

// Снимок роя приходит только при открытии диалога: после смены цены он держит прежнюю.
test("the price switch stays where the core confirmed it", async () => {
  const { rerender } = show(view(), backend({ SetSlider: vi.fn().mockResolvedValue(undefined) }));
  await userEvent.click(screen.getByRole("radio", { name: /Cheap/ }));
  rerender(view({}, { Slider: "cheap" }));
  expect((screen.getByRole("radio", { name: /Cheap/ }) as HTMLInputElement).checked).toBe(true);
});

test("a refused switch returns to the old position with the reason", async () => {
  show(view(), backend({ SetSlider: vi.fn().mockRejectedValue(new Error("set swarm slider: mode is broken")) }));
  await userEvent.click(screen.getByRole("radio", { name: /Power/ }));
  expect((await screen.findByRole("alert")).textContent).toContain("mode is broken");
  expect((screen.getByRole("radio", { name: /Balanced/ }) as HTMLInputElement).checked).toBe(true);
});

// desktop-app «Платная модель».
test("a paid model is marked paid near the field", async () => {
  const { rerender } = show(view());
  await screen.findByRole("option", { name: /payloc \(paid\)/ });
  expect(screen.queryByText("paid")).toBeNull();
  rerender(view({}, { Model: "payloc" }));
  expect(screen.getByText("paid")).toBeTruthy();
});

// desktop-app «Модель с поиском» (chat-web).
test("a model with web search is marked search in the list and near the field", async () => {
  const { rerender } = show(view());
  await screen.findByRole("option", { name: /haiku-api \(paid, search\)/ });
  expect(screen.getByRole("option", { name: /^local$/ })).toBeTruthy();
  expect(screen.queryByText("search")).toBeNull();
  rerender(view({}, { Model: "haiku-api" }));
  expect(screen.getByText("search")).toBeTruthy();
});

// chat-sessions «Число поисков» (chat-web): число поисков рядом с токенами модели.
test("context details show web searches by model", async () => {
  show(view({
    Usage: tstUsage({ PaidTurns: 1, Models: [
      { Model: "haiku-api", Paid: true, Turns: 1, InputTokens: 900, OutputTokens: 30, Searches: 3 },
      { Model: "opus", Paid: true, Turns: 1, InputTokens: 10, OutputTokens: 5, Searches: 1 },
      { Model: "local", Paid: false, Turns: 1, InputTokens: 10, OutputTokens: 5, Searches: 0 },
    ] }),
  }));
  await userEvent.click(screen.getByRole("button", { name: "Context: unknown" }));
  const rows = within(screen.getByRole("list", { name: "Tokens by model" })).getAllByRole("listitem").map((li) => li.textContent);
  expect(rows).toEqual([
    "haiku-api paid: 900 in / 30 out, 3 web searches",
    "opus paid: 10 in / 5 out, 1 web search",
    "local: 10 in / 5 out",
  ]);
});

test("the model list marks unavailable models and switches the model", async () => {
  const { b } = show(view());
  const opus = (await screen.findByRole("option", { name: /opus/ })) as HTMLOptionElement;
  expect(opus.disabled).toBe(true);
  expect(opus.textContent).toContain("claude is not installed or not on PATH");
  await userEvent.selectOptions(screen.getByRole("combobox", { name: "Model" }), "payloc");
  expect(b.chat.SetModel).toHaveBeenCalledWith("s", "payloc");
});

test("the composer has no Build or Plan switch", async () => {
  show(view());
  await screen.findByRole("option", { name: /^local$/ });
  expect(screen.queryByRole("radiogroup", { name: "Mode" })).toBeNull();
  expect(screen.queryByText(/^(Build|Plan)$/)).toBeNull();
  expect(screen.getByLabelText("Execution")).toBeTruthy();
});

// desktop-app «Поле ввода», «Разрешить всё» (chat-permissions).
test("the permission mode switches in the composer and Allow all is marked red", async () => {
  const { b, rerender } = show(view());
  const select = screen.getByRole("combobox", { name: "Permissions" }) as HTMLSelectElement;
  expect(select.value).toBe("ask");
  expect([...select.options].map((o) => o.textContent)).toEqual(["Ask", "Allow all", "Deny", "Sandbox"]);
  expect(screen.queryByText("allow all")).toBeNull();
  await userEvent.selectOptions(select, "allow");
  expect(b.chat.SetPermissions).toHaveBeenCalledWith("s", "allow");
  rerender(view({}, { Permissions: "allow" }));
  const mark = screen.getByText("allow all");
  expect(mark.className).toContain("danger");
  rerender(view({}, { Permissions: "deny" }));
  expect(screen.queryByText("allow all")).toBeNull();
  expect(screen.getByText("deny").className).not.toContain("danger");
});

test("Sandbox is unavailable without the sandbox section", () => {
  show(view());
  const sandbox = screen.getByRole("option", { name: "Sandbox" }) as HTMLOptionElement;
  expect(sandbox.disabled).toBe(true);
  expect(sandbox.title).toContain("sandbox section");
});

test("Sandbox is available when the sandbox is set up", () => {
  show(view({ SandboxReady: true }));
  expect((screen.getByRole("option", { name: "Sandbox" }) as HTMLOptionElement).disabled).toBe(false);
});

test("a refused permission mode shows the reason", async () => {
  show(view(), backend({ SetPermissions: vi.fn().mockRejectedValue(new Error("set permission mode: no")) }));
  await userEvent.selectOptions(screen.getByRole("combobox", { name: "Permissions" }), "deny");
  expect((await screen.findByRole("alert")).textContent).toContain("set permission mode: no");
});

// desktop-app «Черновик»: после возврата на вкладку и после перезапуска.
test("the draft is saved while typing and on leaving the tab", async () => {
  const { b, unmount } = show(view());
  await userEvent.type(box(), "half a th");
  await waitFor(() => expect(b.chat.SetDraft).toHaveBeenLastCalledWith("s", "half a th"));
  await userEvent.type(box(), "ought");
  unmount(); // переход на другую вкладку — раньше паузы
  expect(b.chat.SetDraft).toHaveBeenLastCalledWith("s", "half a thought");
});

test("a saved draft is back in the field", () => {
  show(view({}, { Draft: "half a thought" }));
  expect(box().value).toBe("half a thought");
});

test("a draft set by the core replaces the text; the echo of typing does not", async () => {
  const { b, rerender } = show(view());
  await userEvent.type(box(), "abc");
  await waitFor(() => expect(b.chat.SetDraft).toHaveBeenCalledWith("s", "abc"));
  await userEvent.type(box(), "d");
  rerender(view({}, { Draft: "abc" })); // эхо раннего черновика не откатывает набор
  expect(box().value).toBe("abcd");
  rerender(view({}, { Draft: "reverted message" })); // откат вернул сообщение в поле
  expect(box().value).toBe("reverted message");
});

test("Enter sends, Shift+Enter breaks the line, the field and the draft are cleared", async () => {
  const { b } = show(view());
  await userEvent.type(box(), "first{Shift>}{Enter}{/Shift}second");
  expect(b.chat.Send).not.toHaveBeenCalled();
  await waitFor(() => expect(b.chat.SetDraft).toHaveBeenLastCalledWith("s", "first\nsecond"));
  await userEvent.keyboard("{Enter}");
  expect(b.chat.Send).toHaveBeenCalledWith("s", "first\nsecond", []);
  await waitFor(() => expect(box().value).toBe(""));
  expect(b.chat.SetDraft).toHaveBeenLastCalledWith("s", "");
});

test("a refused message stays in the field with the reason", async () => {
  show(view(), backend({ Send: vi.fn().mockRejectedValue(new Error("send message: attach @.env: secret")) }));
  await userEvent.type(box(), "read @.env{Escape}{Enter}");
  expect((await screen.findByRole("alert")).textContent).toContain("secret");
  expect(box().value).toBe("read @.env");
});

// chat-sessions «Сообщения во время хода»: очередь видна, её можно убрать.
test("during a turn messages queue, can be removed, and the turn can be stopped", async () => {
  const v = view({ Turns: [tstTurn(1, "running")], Queue: [{ id: 3, text: "and the tests" }] });
  const { b } = show(v);
  await userEvent.type(box(), "also docs");
  await userEvent.click(screen.getByRole("button", { name: "Queue" }));
  expect(b.chat.Send).toHaveBeenCalledWith("s", "also docs", []);
  const list = screen.getByRole("list", { name: "Queued messages" });
  expect(list.textContent).toContain("and the tests");
  await userEvent.click(within(list).getByRole("button", { name: "Remove queued message: and the tests" }));
  expect(b.chat.Unqueue).toHaveBeenCalledWith("s", 3);
  await userEvent.click(screen.getByRole("button", { name: "Stop" }));
  expect(b.chat.Stop).toHaveBeenCalledWith("s");
});

test("between turns the button sends and there is no stop", () => {
  show(view({ Turns: [tstTurn(1, "done")] }));
  expect(screen.getByRole("button", { name: "Send" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Stop" })).toBeNull();
});

// desktop-app «Поле ввода»: файлы после «@».
test("an @ suggests files and the keyboard picks one", async () => {
  const { b } = show(view());
  await userEvent.type(box(), "look at @main");
  const list = await screen.findByRole("listbox", { name: "Files" });
  expect(within(list).getAllByRole("option").map((o) => o.textContent)).toEqual(["main.go", "cmd/fibe/main.go"]);
  expect(box().getAttribute("aria-activedescendant")).toBe(within(list).getAllByRole("option")[0].id);
  await userEvent.keyboard("{ArrowDown}{Enter}");
  expect(box().value).toBe("look at @cmd/fibe/main.go ");
  expect(screen.queryByRole("listbox")).toBeNull();
  expect(b.chat.Send).not.toHaveBeenCalled();
  await userEvent.type(box(), "and @mai");
  expect(screen.getByRole("listbox")).toBeTruthy();
  await userEvent.keyboard("{Escape}");
  expect(screen.queryByRole("listbox")).toBeNull();
  expect(b.chat.Files).toHaveBeenCalledTimes(1);
});

test("a picked path with a space is quoted", async () => {
  show(view());
  await userEvent.type(box(), "@a b");
  await userEvent.clear(box());
  await userEvent.type(box(), "@a");
  await userEvent.click(await screen.findByRole("option", { name: "pkg/a b.go" }));
  expect(box().value).toBe('@"pkg/a b.go" ');
});

// …и скиллы после «/».
test("a slash at the start suggests skills, Tab picks one", async () => {
  show(view());
  await userEvent.type(box(), "/");
  const list = await screen.findByRole("listbox", { name: "Skills" });
  expect(list.textContent).toContain("does plain things");
  await userEvent.type(box(), "pl");
  await userEvent.keyboard("{Tab}");
  expect(box().value).toBe("/plain ");
  await userEvent.type(box(), "now /de");
  expect(screen.queryByRole("listbox")).toBeNull();
});

// Индикатор контекста: подробности и ручное сжатие.
test("the context indicator warns before compaction and compacts on request", async () => {
  const v = view({
    Context: { Used: 130000, Window: 200000, Threshold: 140000, Compacting: false },
    Compactions: [
      { ID: 1, RevertedBy: 0 } as never,
      { ID: 2, RevertedBy: 5 } as never,
    ],
  });
  const { b } = show(v);
  expect(screen.getByText("Compacting soon")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Context: 130,000 of 200,000 · 65%" }));
  const details = screen.getByRole("dialog", { name: "Context details" });
  expect(details.textContent).toContain("Compacts at140,000");
  expect(details.textContent).toContain("Compactions1");
  await userEvent.click(within(details).getByRole("button", { name: "Compact now" }));
  expect(b.chat.Compact).toHaveBeenCalledWith("s");
});

test("far from the threshold there is no warning, and compaction waits for the turn", async () => {
  show(view({ Turns: [tstTurn(1, "running")], Context: { Used: 1000, Window: 200000, Threshold: 140000, Compacting: false } }));
  expect(screen.queryByText("Compacting soon")).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: /Context:/ }));
  expect((screen.getByRole("button", { name: "Compact now" }) as HTMLButtonElement).disabled).toBe(true);
});

// Сценарий «Счёт платных ходов»: подробности контекста — платные ходы и токены каждой модели.
test("context details show paid turns and tokens by model", async () => {
  show(view({
    Agents: [{ ID: 0, Model: "opus", Paid: true } as never],
    Usage: tstUsage({ PaidTurns: 2, Models: [
      { Model: "local", Paid: false, Turns: 3, InputTokens: 51000, OutputTokens: 2100, Searches: 0 },
      { Model: "opus", Paid: true, Turns: 2, InputTokens: 246, OutputTokens: 18, Searches: 0 },
    ] }),
  }));
  await userEvent.click(screen.getByRole("button", { name: "Context: unknown" }));
  const details = screen.getByRole("dialog", { name: "Context details" });
  expect(details.textContent).toContain("Paid turns2");
  const rows = within(screen.getByRole("list", { name: "Tokens by model" })).getAllByRole("listitem").map((li) => li.textContent);
  expect(rows).toEqual(["local: 51,000 in / 2,100 out", "opus paid: 246 in / 18 out"]);
  expect(details.textContent).toContain("Compacting with a paid model counts as a paid turn.");
});

test("a free model has no paid note under Compact now", async () => {
  show(view());
  await userEvent.click(screen.getByRole("button", { name: "Context: unknown" }));
  expect(screen.getByRole("dialog", { name: "Context details" }).textContent).toContain("Paid turns0");
  expect(screen.queryByText(/counts as a paid turn/)).toBeNull();
  expect(screen.queryByRole("list", { name: "Tokens by model" })).toBeNull();
});

test("an unknown context is not shown as zero", () => {
  show(view());
  expect(screen.getByRole("button", { name: "Context: unknown" })).toBeTruthy();
});

test("ArrowUp from the first suggestion goes to the last", async () => {
  show(view());
  await userEvent.type(box(), "@m");
  expect(within(await screen.findByRole("listbox")).getAllByRole("option")).toHaveLength(3);
  await userEvent.keyboard("{ArrowUp}{Enter}");
  expect(box().value).toBe("@README.md ");
});

test("Enter while an input method composes and Enter on blank text send nothing", async () => {
  const { b } = show(view());
  await userEvent.type(box(), "ni");
  fireEvent.keyDown(box(), { key: "Enter", isComposing: true });
  await userEvent.clear(box());
  await userEvent.type(box(), "   {Enter}");
  expect(b.chat.Send).not.toHaveBeenCalled();
});

test("an untouched draft is not written again", () => {
  const { b, unmount } = show(view({}, { Draft: "kept" }));
  unmount();
  expect(b.chat.SetDraft).not.toHaveBeenCalled();
});

// add-gui 5.6, chat-swarm «Запуск роя с подтверждением»: кнопка пользователя.
test("the swarm button proposes the typed task and clears the field; without a swarm it says why", async () => {
  const { b, rerender } = show(view());
  await userEvent.click(screen.getByLabelText("More actions"));
  const swarm = () => screen.getByRole("button", { name: "Propose swarm run" }) as HTMLButtonElement;
  expect(swarm().disabled).toBe(true);
  await userEvent.type(box(), "fix the parser");
  await act(async () => fireEvent.click(swarm()));
  expect(b.chat.ProposeSwarm).toHaveBeenCalledWith("s", "fix the parser");
  expect(b.chat.Send).not.toHaveBeenCalled();
  await waitFor(() => expect(box().value).toBe(""));
  rerender(view({ Swarm: { Slider: "balanced", Ceilings: CEILINGS, Unavailable: "the project has no tracked go.mod", Runs: [], Proposals: null, Progress: null } }));
  await userEvent.type(box(), "x");
  expect(swarm().disabled).toBe(true);
  expect(swarm().title).toBe("the project has no tracked go.mod");
});

test("a refused swarm proposal keeps the text with the reason", async () => {
  show(view(), backend({ ProposeSwarm: vi.fn().mockRejectedValue(new Error("propose swarm run: the project HEAD is unborn")) }));
  await userEvent.type(box(), "fix it");
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Propose swarm run" })));
  expect((await screen.findByRole("alert")).textContent).toContain("unborn");
  expect(box().value).toBe("fix it");
});

// add-gui 5.9, спека app-settings «Поведение, вид и данные»: клавиша отправки.
test("with the Cmd/Ctrl+Enter setting, Enter breaks the line and Cmd/Ctrl+Enter sends", async () => {
  const b = backend();
  (b.app as unknown as Record<string, unknown>).UIState = vi.fn(async (k: string) => (k === "send_key" ? "mod-enter" : null));
  show(view(), b);
  await waitFor(() => expect(b.app.UIState).toHaveBeenCalledWith("send_key"));
  await userEvent.type(box(), "first{Enter}second");
  expect(b.chat.Send).not.toHaveBeenCalled();
  expect(box().value).toBe("first\nsecond");
  await userEvent.keyboard("{Control>}{Enter}{/Control}");
  expect(b.chat.Send).toHaveBeenCalledWith("s", "first\nsecond", []);
});

test("chat effort shows the mode default and only changes the current chat", async () => {
  const b = backend({ Models: vi.fn().mockResolvedValue([
    ...MODELS, { Name: "gpt", CodexModel: "gpt-6", Efforts: ["low", "high", "max"], ModeEffort: { balanced: "high" } },
  ]) });
  vi.mocked(b.settings.CodexModels).mockResolvedValue([{ ID: "gpt-6", Name: "GPT", Default: true, Efforts: ["low", "high"] }]);
  const { rerender } = show(view({}, { Model: "gpt" }), b);
  const pick = await screen.findByLabelText("Reasoning effort");
  expect(pick.textContent).toContain("Mode · High");
  await waitFor(() => expect(pick.textContent).not.toContain("Max"));
  await userEvent.selectOptions(pick, "low");
  expect(b.chat.SetEffort).toHaveBeenCalledWith("s", "gpt", "low");
  rerender(view({}, { Model: "gpt", Effort: "low" }));
  expect((pick as HTMLSelectElement).value).toBe("low");
  await userEvent.selectOptions(pick, "");
  expect(b.chat.SetEffort).toHaveBeenCalledWith("s", "gpt", "");
  rerender(view());
  expect(screen.queryByLabelText("Reasoning effort")).toBeNull();
});
