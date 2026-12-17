// change codex-subscription, 5.2, спека «Форма модели ChatGPT»: список моделей
// берётся у codex без обращения к модели; имя подставляется сама и живёт в
// «Advanced»; при входе не выполнен — причина и повторная проверка.
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import { fakeBackend } from "../test/fakeBackend";
import { del, set, settings } from "../test/settingsFixture";
import { SettingsScreen } from "./SettingsScreen";

function show(over: Record<string, unknown> = {}, s = settings()) {
  const save = vi.fn().mockResolvedValue(undefined);
  const backend = fakeBackend({ settings: { Load: vi.fn().mockResolvedValue(s), Save: save, ...over } });
  render(
    <BackendContext.Provider value={backend}>
      <SettingsScreen repo="/r" />
    </BackendContext.Provider>,
  );
  return { save };
}
async function open() {
  await userEvent.click(await screen.findByRole("button", { name: "Add ChatGPT model" }));
  return within(screen.getByRole("form", { name: "New ChatGPT model" }));
}
const list = [
  { ID: "gpt-6", Name: "GPT-6", Default: true },
  { ID: "gpt-5", Name: "GPT-5" },
];

// Сценарий «Новая модель»: gpt-6 сохраняется профилем codex_sub; первая платная
// модель становится default_paid той же записью.
test("a new ChatGPT model", async () => {
  const models = vi.fn().mockResolvedValue(list);
  const { save } = show({ CodexModels: models }, settings({ effective: { default_paid: "" } }));
  const form = await open();
  expect(models).toHaveBeenCalledWith("/r", "");
  const select = form.getByLabelText("Model") as HTMLSelectElement;
  expect([...select.options].map((o) => o.value)).toEqual(["", "gpt-6", "gpt-5", "\n"]);
  await userEvent.selectOptions(select, "gpt-6");
  expect((form.getByLabelText("Name") as HTMLInputElement).value).toBe("gpt-6");
  expect(form.queryByLabelText("Family")).toBeNull();
  await userEvent.click(form.getByRole("button", { name: "Save" }));
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [
    set(["profiles", "gpt-6"], { kind: "codex_sub", lane: "paid", family: "gpt", model: "gpt-6" }),
    set(["default_paid"], "gpt-6"),
  ]);
});

test("new ChatGPT profile saves explicit native permissions", async () => {
  const { save } = show({ CodexModels: vi.fn().mockResolvedValue(list) });
  const form = await open();
  await userEvent.selectOptions(await form.findByLabelText("Model"), "gpt-6");
  await userEvent.selectOptions(form.getByLabelText("Native sandbox"), "read-only");
  await userEvent.selectOptions(form.getByLabelText("Native approval policy"), "on-request");
  expect(form.getByRole("alert").textContent).toContain("elevated access");
  await userEvent.click(form.getByRole("button", { name: "Save" }));
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [set(["profiles", "gpt-6"], {
    kind: "codex_sub", lane: "paid", family: "gpt", model: "gpt-6",
    codex_sandbox: "read-only", codex_approval_policy: "on-request",
  })]);
});

test("editing a ChatGPT profile can restore native defaults", async () => {
  const gpt = { name: "gpt", kind: "codex_sub", family: "gpt", lane: "paid", model: "gpt-6",
    codex_sandbox: "read-only", codex_approval_policy: "on-request" };
  const { save } = show({ CodexModels: vi.fn().mockResolvedValue(list) }, settings({ effective: { profiles: { gpt } } }));
  await userEvent.click(within(await screen.findByRole("listitem", { name: "gpt" })).getByRole("button", { name: "Edit" }));
  const form = within(screen.getByRole("form", { name: "Edit gpt" }));
  expect(form.getByRole("alert")).toBeTruthy();
  await userEvent.selectOptions(form.getByLabelText("Native sandbox"), "");
  await userEvent.selectOptions(form.getByLabelText("Native approval policy"), "");
  expect(form.queryByRole("alert")).toBeNull();
  await userEvent.click(form.getByRole("button", { name: "Save" }));
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [
    del(["profiles", "gpt", "codex_sandbox"]), del(["profiles", "gpt", "codex_approval_policy"]),
  ]);
});

// Сценарий «Скрытые модели»: их в списке нет, но имя можно вписать вручную.
test("a hidden model can be typed by name", async () => {
  const { save } = show({ CodexModels: vi.fn().mockResolvedValue(list) });
  const form = await open();
  await userEvent.selectOptions(await form.findByLabelText("Model"), "Other…");
  await userEvent.type(form.getByLabelText("Model name"), "gpt-6-deep");
  expect((form.getByLabelText("Name") as HTMLInputElement).value).toBe("gpt-6-deep");
  await userEvent.click(form.getByRole("button", { name: "Save" }));
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [set(["profiles", "gpt-6-deep"], { kind: "codex_sub", lane: "paid", family: "gpt", model: "gpt-6-deep" })]);
});

// Сценарий «Вход не выполнен»: форма показывает команду входа и кнопку повтора.
test("sign-in failure names the command and offers a retry", async () => {
  const models = vi
    .fn()
    .mockRejectedValueOnce(new Error("codex is not signed in, run codex login"))
    .mockResolvedValueOnce(list);
  show({ CodexModels: models });
  const form = await open();
  expect(await form.findByText("codex is not signed in, run codex login")).toBeTruthy();
  await userEvent.click(form.getByRole("button", { name: "Retry" }));
  await userEvent.selectOptions(await form.findByLabelText("Model"), "gpt-6");
  expect(models).toHaveBeenCalledTimes(2);
});
// Профиль без модели: codex берёт свою, и форма не выдаёт за неё первую из списка.
test("editing a profile without a model shows the default of codex", async () => {
  const gpt = { name: "gpt", kind: "codex_sub", family: "gpt", lane: "paid" };
  const models = vi.fn().mockResolvedValue(list);
  show({ CodexModels: models }, settings({ effective: { profiles: { gpt } } }));
  await userEvent.click(within(await screen.findByRole("listitem", { name: "gpt" })).getByRole("button", { name: "Edit" }));
  const form = within(screen.getByRole("form", { name: "Edit gpt" }));
  const select = form.getByLabelText("Model") as HTMLSelectElement;
  expect(select.selectedOptions[0].textContent).toBe("The default of codex");
  expect(models).toHaveBeenCalledWith("/r", "gpt"); // программу профиля находит сама fibe
});
