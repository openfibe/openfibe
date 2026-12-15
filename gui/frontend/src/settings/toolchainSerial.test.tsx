// swarm-unknown-toolchain 4.3: поле serial в разделе «Toolchain» настроек.
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import { fakeBackend } from "../test/fakeBackend";
import { R, set, settings } from "../test/settingsFixture";
import { SettingsScreen } from "./SettingsScreen";
import { toolchainOf } from "./ToolchainSection";

function show(s: ReturnType<typeof settings>, save = vi.fn().mockResolvedValue(undefined)) {
  const backend = fakeBackend({
    settings: {
      Load: vi.fn().mockResolvedValue(s),
      Save: save,
      Skills: vi.fn().mockResolvedValue({ skills: [], shadowed: [], problems: [], unknown_allow_shell: [] }),
      Data: vi.fn().mockResolvedValue(null),
    },
    app: { UIState: vi.fn().mockResolvedValue(null), SetUIState: vi.fn().mockResolvedValue(undefined) },
  });
  render(
    <BackendContext.Provider value={backend}>
      <SettingsScreen repo="/r" />
    </BackendContext.Provider>,
  );
  return save;
}

test("the serial flag is written with the toolchain and shown for a saved one", async () => {
  const s = settings({ repo: { File: { Path: R, Data: null, Version: "rv" } } });
  const save = show(s);
  const sec = await screen.findByRole("region", { name: "Toolchain" });
  await userEvent.selectOptions(within(sec).getByLabelText("Toolchain"), "custom");
  await userEvent.type(within(sec).getByLabelText("Check command"), "make check");
  await userEvent.type(within(sec).getByLabelText("Test file patterns"), "src/test/**");
  const box = within(sec).getByRole("checkbox", { name: "Project commands run one at a time" }) as HTMLInputElement;
  expect(box.checked).toBe(false);
  await userEvent.click(box);
  await userEvent.click(within(sec).getByRole("button", { name: "Save toolchain" }));
  expect(save).toHaveBeenCalledWith("/r", true, "rv", [set(["toolchain"], { name: "custom", check: "make check", tests: ["src/test/**"], serial: true })]);
});

test("a saved serial toolchain shows the flag checked; without it the key has no serial", async () => {
  show(settings({ repo: { File: { Path: R, Data: null, Version: "rv" }, Values: { toolchain: { name: "go", serial: true } } } }));
  const sec = await screen.findByRole("region", { name: "Toolchain" });
  expect((within(sec).getByRole("checkbox", { name: "Project commands run one at a time" }) as HTMLInputElement).checked).toBe(true);
  expect(toolchainOf({ name: "go", check: "", setup: "", test_hint: "", tests: "", deps: "", commands: "", env: "", serial: "" })).toEqual({ name: "go" });
});

// Запятая — часть команды и шаблона: правка другого поля не разбивает сохранённые списки.
test("a saved value with a comma survives an edit of another field", async () => {
  const toolchain = { name: "custom", check: "make check", tests: ["src/{a,b}/**", "e2e/**"], commands: ["mvn -pl a,b test"] };
  const save = show(settings({ repo: { File: { Path: R, Data: null, Version: "rv" }, Values: { toolchain } } }));
  const sec = await screen.findByRole("region", { name: "Toolchain" });
  await userEvent.type(within(sec).getByLabelText("Check command"), " -s");
  await userEvent.click(within(sec).getByRole("button", { name: "Save toolchain" }));
  expect(save).toHaveBeenCalledWith("/r", true, "rv", [set(["toolchain"], { ...toolchain, check: "make check -s" })]);
});
