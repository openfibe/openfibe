import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import { fakeBackend } from "../test/fakeBackend";
import { del, set, settings } from "../test/settingsFixture";
import { SettingsScreen } from "./SettingsScreen";

async function show(effort = {}) {
  const data = settings();
  data.Config.Efforts = { opus: ["low", "high", "max"], sonnet: ["low", "high"] };
  data.Config.Modes![2].effort = effort;
  const Save = vi.fn().mockResolvedValue(undefined);
  const b = fakeBackend({ settings: { Load: vi.fn().mockResolvedValue(data), Save } });
  render(<BackendContext.Provider value={b}><SettingsScreen repo="/r" /></BackendContext.Provider>);
  const card = within(await screen.findByRole("group", { name: "Power" }));
  return { card, Save };
}

test("each role can use its own effort on the same model", async () => {
  const { card, Save } = await show();
  expect(within(screen.getByRole("group", { name: "Cheap" })).queryByLabelText("Judge effort")).toBeNull();
  expect(card.queryByLabelText("Candidates effort")).toBeNull();
  await userEvent.selectOptions(card.getByLabelText("Planner effort"), "low");
  await userEvent.selectOptions(card.getByLabelText("Judge effort"), "max");
  await userEvent.selectOptions(card.getByLabelText("Extra candidate effort"), "high");
  await userEvent.click(card.getByRole("button", { name: "Save Power" }));
  const key = ["modes", "quality", "effort"];
  expect(Save).toHaveBeenCalledWith("/r", false, "gv", [
    set([...key, "planner"], "low"), set([...key, "judge"], "max"), set([...key, "paid_candidate"], "high"),
  ]);
});

test("a model change removes incompatible effort and resetting a role keeps the others", async () => {
  const { card, Save } = await show({ judge: "max", planner: "low", probe_author: "high" });
  await userEvent.selectOptions(card.getByLabelText("Judge"), "sonnet");
  expect((card.getByLabelText("Judge effort") as HTMLSelectElement).value).toBe("");
  await userEvent.selectOptions(card.getByLabelText("Planner effort"), "");
  await userEvent.click(card.getByRole("button", { name: "Save Power" }));
  expect(Save).toHaveBeenCalledWith("/r", false, "gv", [
    set(["modes", "quality", "judge"], "sonnet"), del(["modes", "quality", "effort", "judge"]), del(["modes", "quality", "effort", "planner"]),
  ]);
});

test("a reviewer has a separate effort and removing it clears the saved level", async () => {
  const data = settings();
  data.Config.Efforts = { opus: ["low", "high", "max"] };
  Object.assign(data.Config.Modes![2], { reviewers: ["opus"], effort: { "reviewer/opus": "max", judge: "low" } });
  const Save = vi.fn().mockResolvedValue(undefined);
  const b = fakeBackend({ settings: { Load: vi.fn().mockResolvedValue(data), Save } });
  render(<BackendContext.Provider value={b}><SettingsScreen repo="/r" /></BackendContext.Provider>);
  const card = within(await screen.findByRole("group", { name: "Power" }));
  expect((card.getByLabelText("Reviewer · opus effort") as HTMLSelectElement).value).toBe("max");
  await userEvent.click(card.getByRole("checkbox", { name: "opus (paid)" }));
  expect(card.queryByLabelText("Reviewer · opus effort")).toBeNull();
  await userEvent.click(card.getByRole("button", { name: "Save Power" }));
  expect(Save).toHaveBeenCalledWith("/r", false, "gv", [
    del(["modes", "quality", "reviewers"]), del(["modes", "quality", "effort", "reviewer/opus"]),
  ]);
});
