// codex-subscription 5.3: судья и планировщик режима, роли платной модели.
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import { fakeBackend } from "../test/fakeBackend";
import { del, profiles, set, settings } from "../test/settingsFixture";
import { SettingsScreen } from "./SettingsScreen";

const gpt = { name: "gpt", kind: "codex_sub", family: "gpt", lane: "paid", model: "gpt-5" };
const apiGpt = { name: "gptx", kind: "api", family: "gpt", lane: "paid", base_url: "https://gptx.test", model: "gpt-5" };
const qwenair = { name: "qwenair", kind: "claude_sub", family: "qwen", lane: "paid", model: "qwen-air" };
const ALL = { ...profiles, gpt, gptx: apiGpt, qwenair };

// show один экран; card — карточка режима по заголовку, modesName — имя в конфиге.
async function show(edit?: (name: string) => boolean, judge?: string, planner?: string, test_author?: string) {
  const s = settings({ effective: { profiles: ALL } });
  if (judge !== undefined || planner !== undefined || test_author !== undefined) {
    s.Config.Modes = s.Config.Modes!.map((m) => (edit?.(m.name) ? { ...m, judge, planner, test_author } : m));
  }
  const Save = vi.fn().mockResolvedValue(undefined);
  render(
    <BackendContext.Provider value={fakeBackend({ settings: { Load: vi.fn().mockResolvedValue(s), Save } })}>
      <SettingsScreen repo="/r" />
    </BackendContext.Provider>,
  );
  return { card: async (title: string) => within(await screen.findByRole("group", { name: title })), Save };
}

test("every mode picks a planner, only Balanced and Power pick a judge, and api profiles are not offered", async () => {
  const { card } = await show();
  for (const title of ["Cheap", "Balanced", "Power"]) {
    const planner = (await card(title)).getByLabelText("Planner") as HTMLSelectElement;
    expect([...planner.options].map((o) => o.value)).toEqual(["", "gpt", "opus", "qwenair", "sonnet"]);
    expect(planner.options[0].textContent).toBe("Same as paid model");
  }
  expect((await card("Cheap")).queryByLabelText("Judge")).toBeNull();
  const judge = (await card("Balanced")).getByLabelText("Judge") as HTMLSelectElement;
  expect([...judge.options].map((o) => o.value)).toEqual(["", "gpt", "opus", "qwenair", "sonnet"]);
});

test("a chosen judge and planner are saved", async () => {
  const { card, Save } = await show();
  const power = await card("Power");
  await userEvent.selectOptions(power.getByLabelText("Judge"), "gpt");
  await userEvent.selectOptions(power.getByLabelText("Planner"), "gpt");
  await userEvent.click(power.getByRole("button", { name: "Save Power" }));
  expect(Save).toHaveBeenCalledWith("/r", false, "gv", [set(["modes", "quality", "judge"], "gpt"), set(["modes", "quality", "planner"], "gpt")]);
});

test("returning the judge to the paid model removes the key", async () => {
  const { card, Save } = await show((n) => n === "quality", "gpt");
  const power = await card("Power");
  await userEvent.selectOptions(power.getByLabelText("Judge"), "");
  await userEvent.click(power.getByRole("button", { name: "Save Power" }));
  expect(Save).toHaveBeenCalledWith("/r", false, "gv", [del(["modes", "quality", "judge"])]);
});

test("a judge of the candidates' family is refused with the reason", async () => {
  const { card } = await show();
  const balanced = await card("Balanced");
  await userEvent.selectOptions(balanced.getByLabelText("Judge"), "qwenair");
  expect(balanced.getByText("The candidates (stand) and the judge (qwenair) are both of family qwen: choose another family.")).toBeTruthy();
  expect((balanced.getByRole("button", { name: "Save Balanced" }) as HTMLButtonElement).disabled).toBe(true);
});

test("the paid model caption names the roles it runs, with the judge and planner in mind", async () => {
  const { card } = await show();
  const balanced = await card("Balanced");
  expect(balanced.getByText("Paid model runs: planner, judge, test author, probes and escalation.")).toBeTruthy();
  await userEvent.selectOptions(balanced.getByLabelText("Judge"), "gpt");
  expect(balanced.getByText("Paid model runs: planner, test author, probes and escalation.")).toBeTruthy();
  expect((await card("Power")).getByText("Paid model runs: planner, judge, test author, extra candidate, probes and escalation.")).toBeTruthy();
  expect((await card("Cheap")).getByText("Paid model runs: planner.")).toBeTruthy();
});

test("cheap with its own planner leaves the paid model no role and no caption", async () => {
  const cheapPlanner = await show((n) => n === "cheap", undefined, "gpt");
  expect((await cheapPlanner.card("Cheap")).queryByText(/Paid model runs/)).toBeNull();
});
test("an explicit Test author is saved even when equal to Paid model", async () => {
  const { card, Save } = await show();
  expect((await card("Cheap")).queryByLabelText("Test author")).toBeNull();
  const b = await card("Balanced");
  const choice = b.getByLabelText("Test author") as HTMLSelectElement;
  expect([...choice.options].map((o) => o.value)).toEqual(["", "gpt", "opus", "qwenair", "sonnet"]);
  await userEvent.selectOptions(choice, "opus");
  expect(b.getByText(/CLI fallback unavailable/)).toBeTruthy();
  expect(b.getByText(/Paid model runs.*test author/)).toBeTruthy();
  await userEvent.selectOptions(choice, "gpt");
  expect(b.queryByText(/Paid model runs.*test author/)).toBeNull();
  await userEvent.selectOptions(choice, "opus");
  await userEvent.click(b.getByRole("button", { name: "Save Balanced" }));
  expect(Save).toHaveBeenCalledWith("/r", false, "gv", [set(["modes", "balanced", "test_author"], "opus")]);
});

test("an existing author can be reset without changing the paid model", async () => {
  const { card, Save } = await show((n) => n === "balanced", undefined, undefined, "opus");
  const b = await card("Balanced");
  const choice = b.getByLabelText("Test author") as HTMLSelectElement;
  expect(choice.value).toEqual("opus");
  await userEvent.selectOptions(b.getByLabelText("Orchestrator"), "gpt");
  expect(b.getByText(/Up to 2 of 5 paid calls/)).toBeTruthy();
  await userEvent.selectOptions(b.getByLabelText("Orchestrator"), "");
  await userEvent.selectOptions(choice, "");
  expect(b.getByText(/Local first/)).toBeTruthy();
  await userEvent.click(b.getByRole("button", { name: "Save Balanced" }));
  expect(Save).toHaveBeenCalledWith("/r", false, "gv", [del(["modes", "balanced", "test_author"])]);
});
