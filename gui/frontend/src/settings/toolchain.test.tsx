// swarm-any-language 5.2: раздел «Toolchain» в настройках проекта.
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import { fakeBackend } from "../test/fakeBackend";
import { R, del, set, settings } from "../test/settingsFixture";
import { SettingsScreen } from "./SettingsScreen";

function show(s: ReturnType<typeof settings>, save = vi.fn().mockResolvedValue(undefined), repo = "/r") {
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
      <SettingsScreen repo={repo} />
    </BackendContext.Provider>,
  );
  return save;
}

test("the detected toolchain and its source are shown", async () => {
  const s = settings();
  s.Toolchain = "node (manifest package.json)";
  show(s);
  const sec = await screen.findByRole("region", { name: "Toolchain" });
  expect(within(sec).getByText("node (manifest package.json)")).toBeTruthy();
  expect((within(sec).getByRole("button", { name: "Save toolchain" }) as HTMLButtonElement).disabled).toBe(true);
});

test("the reason is shown when there is no toolchain", async () => {
  const s = settings();
  s.ToolchainError = "no toolchain: several manifests are tracked in the project root (go.mod, package.json)";
  show(s);
  const sec = await screen.findByRole("region", { name: "Toolchain" });
  expect(within(sec).getByText(/several manifests/)).toBeTruthy();
});

test("an explicit custom toolchain is written to the project file", async () => {
  const s = settings({ repo: { File: { Path: R, Data: null, Version: "rv" } } });
  const save = show(s);
  const sec = await screen.findByRole("region", { name: "Toolchain" });
  await userEvent.selectOptions(within(sec).getByLabelText("Toolchain"), "custom");
  const btn = within(sec).getByRole("button", { name: "Save toolchain" }) as HTMLButtonElement;
  expect(btn.disabled).toBe(true);
  expect(within(sec).getByText("A custom toolchain needs a check command and test file patterns.")).toBeTruthy();
  await userEvent.type(within(sec).getByLabelText("Check command"), "make test");
  await userEvent.type(within(sec).getByLabelText("Test file patterns"), "services/**/*_test.go{Enter}web/**/*.test.ts");
  await userEvent.click(btn);
  expect(save).toHaveBeenCalledWith("/r", true, "rv", [
    set(["toolchain"], { name: "custom", check: "make test", tests: ["services/**/*_test.go", "web/**/*.test.ts"] }),
  ]);
});

test("back to the manifest removes the key", async () => {
  const s = settings({ repo: { File: { Path: R, Data: null, Version: "rv" }, Values: { toolchain: { name: "node", check: "npm run t" } } } });
  const save = show(s);
  const sec = await screen.findByRole("region", { name: "Toolchain" });
  expect((within(sec).getByLabelText("Check command") as HTMLInputElement).value).toBe("npm run t");
  await userEvent.selectOptions(within(sec).getByLabelText("Toolchain"), "");
  await userEvent.click(within(sec).getByRole("button", { name: "Save toolchain" }));
  expect(save).toHaveBeenCalledWith("/r", true, "rv", [del(["toolchain"])]);
});

test("without a project there is no toolchain section", async () => {
  show(settings(), undefined, "");
  await screen.findByRole("region", { name: "Permissions" });
  expect(screen.queryByRole("region", { name: "Toolchain" })).toBeNull();
});
