// advisory-reviewers, спека app-settings «Режимы»: выбор ревьюеров режима.
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import { fakeBackend } from "../test/fakeBackend";
import { del, profiles, set, settings } from "../test/settingsFixture";
import { SettingsScreen } from "./SettingsScreen";

const api = (name: string, family: string) => ({ name, kind: "api", family, lane: "paid", base_url: `https://${name}.test`, model: name });
const ALL = {
  ...profiles,
  glm: api("glm", "glm"), "glm-air": api("glm-air", "GLM"), gemini: api("gemini", "gemini"), kimi: api("kimi", "kimi"),
  qwenbox: api("qwenbox", "Qwen"), router: api("router", ""),
};

async function balanced(reviewers?: string[]) {
  const s = settings({ effective: { profiles: ALL } });
  s.Config.Modes = s.Config.Modes!.map((m) => (m.name === "balanced" && reviewers ? { ...m, reviewers } : m));
  const Save = vi.fn().mockResolvedValue(undefined);
  render(
    <BackendContext.Provider value={fakeBackend({ settings: { Load: vi.fn().mockResolvedValue(s), Save } })}>
      <SettingsScreen repo="/r" />
    </BackendContext.Provider>,
  );
  const card = await screen.findByRole("group", { name: "Balanced" });
  const list = within(card).getByRole("group", { name: "Reviewers" });
  return {
    Save, card, list,
    tick: (name: string) => userEvent.click(within(list).getByRole("checkbox", { name })),
    save: within(card).getByRole("button", { name: "Save Balanced" }) as HTMLButtonElement,
  };
}

test("ticked reviewers are saved in the order of ticking, the cost is said; Cheap has none", async () => {
  const { Save, list, tick, save } = await balanced();
  expect(within(list).getByText(/Paid reviewers spend this mode's paid calls last/)).toBeTruthy();
  expect(within(screen.getByRole("group", { name: "Cheap" })).queryByRole("group", { name: "Reviewers" })).toBeNull();
  expect(save.disabled).toBe(true);
  await tick("glm (paid)");
  await tick("gemini (paid)");
  expect(within(list).getByText("Order: glm, gemini")).toBeTruthy();
  await userEvent.click(save);
  expect(Save).toHaveBeenCalledWith("/r", false, "gv", [set(["modes", "balanced", "reviewers"], ["glm", "gemini"])]);
});

test("clearing the last reviewer removes the key; a missing profile can be unticked", async () => {
  const { Save, tick, save } = await balanced(["gone"]);
  await tick("gone (missing)");
  await userEvent.click(save);
  expect(Save).toHaveBeenCalledWith("/r", false, "gv", [del(["modes", "balanced", "reviewers"])]);
});

test.each([
  [["qwenbox (paid)"], "Reviewer qwenbox is of the candidates' family Qwen: choose another family."],
  [["router (paid)"], "Reviewer router has no family: open it in Models and press Save."],
  [["glm (paid)", "glm-air (paid)"], "Reviewers glm and glm-air are of the same family GLM: keep one."],
  [["glm (paid)", "gemini (paid)", "kimi (paid)", "opus (paid)"], "At most 3 reviewers."],
])("%j is refused with the reason", async (names, why) => {
  const { card, tick, save } = await balanced();
  for (const n of names) await tick(n);
  expect(within(card).getByText(why)).toBeTruthy();
  expect(save.disabled).toBe(true);
});
