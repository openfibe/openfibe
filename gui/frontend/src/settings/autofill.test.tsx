// settings-autofill, спека app-settings: приложение спрашивает только то, чего не
// может узнать само.
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import { fakeBackend } from "../test/fakeBackend";
import { del, profiles, set, settings } from "../test/settingsFixture";
import { serverAddress } from "./profileFields";
import { SettingsScreen } from "./SettingsScreen";

function show(over: Record<string, unknown> = {}, s = settings()) {
  const save = vi.fn().mockResolvedValue(undefined);
  const saveApp = vi.fn().mockResolvedValue(undefined);
  const backend = fakeBackend({ settings: { Load: vi.fn().mockResolvedValue(s), Save: save, SaveApp: saveApp, ...over } });
  render(
    <BackendContext.Provider value={backend}>
      <SettingsScreen repo="/r" />
    </BackendContext.Provider>,
  );
  return { save, saveApp };
}
const open = async (button: string, title: string) => {
  await userEvent.click(await screen.findByRole("button", { name: button }));
  return within(screen.getByRole("form", { name: title }));
};
const local = () => open("Add local model", "New local model");
const claude = () => open("Add Claude model", "New Claude model");
const edit = async (name: string) => {
  await userEvent.click(within(await screen.findByRole("listitem", { name })).getByRole("button", { name: "Edit" }));
  return within(screen.getByRole("form", { name: `Edit ${name}` }));
};
const value = (form: ReturnType<typeof within>, label: string) => (form.getByLabelText(label) as HTMLInputElement).value;
const isDisabled = (form: ReturnType<typeof within>, name: string) => (form.getByRole("button", { name }) as HTMLButtonElement).disabled;
const model = (ID: string, Family: string, ContextWindow = 0) => ({ ID, Name: ID, Family, ContextWindow });
const q4 = model("qwen/qwen4-35b-a3b", "qwen", 1048576);
const glm = model("zai/glm-5", "glm", 131072);

test("a new local model: the address, then the model; the rest is filled in", async () => {
  const models = vi.fn().mockResolvedValue([q4, glm]);
  const { save } = show({ ServerModels: models });
  const form = await local();
  for (const l of ["Model", "Name", "Family", "Context window", "Parallel jobs", "Executor"]) expect(form.queryByLabelText(l)).toBeNull();
  expect(form.queryByRole("button", { name: "Save" })).toBeNull();
  expect(isDisabled(form, "Show models")).toBe(true);
  await userEvent.type(form.getByLabelText("Server address"), "lab:8000/v1/");
  await userEvent.click(form.getByRole("button", { name: "Show models" }));
  expect(models).toHaveBeenCalledWith("http://lab:8000");
  const select = await form.findByLabelText("Model");
  expect(isDisabled(form, "Save")).toBe(true);
  await userEvent.selectOptions(select, "qwen/qwen4-35b-a3b");
  expect((form.getByText("Advanced").closest("details") as HTMLDetailsElement).open).toBe(false);
  await userEvent.click(form.getByRole("button", { name: "Save" }));
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [
    set(["profiles", "qwen4-35b-a3b"], { kind: "local_stand", lane: "free", base_url: "http://lab:8000", model: "qwen/qwen4-35b-a3b", family: "qwen", context_window: 1048576 }),
  ]);
  await waitFor(() => expect(screen.queryByRole("form", { name: "New local model" })).toBeNull());
});

test("server addresses are brought to one form", () => {
  for (const a of ["lab:8000", " http://lab:8000/ ", "http://lab:8000/v1", "http://lab:8000/v1/"]) expect(serverAddress(a)).toBe("http://lab:8000");
  expect(serverAddress("https://lab/llm")).toBe("https://lab/llm");
  expect(serverAddress(" ")).toBe("");
});

test("the only model of the server is chosen at once; Advanced is written when changed", async () => {
  const { save } = show({ ServerModels: vi.fn().mockResolvedValue([glm]) });
  const form = await local();
  await userEvent.type(form.getByLabelText("Server address"), "http://lab:1{Enter}");
  await waitFor(() => expect(value(form, "Model")).toBe("zai/glm-5"));
  await userEvent.type(form.getByLabelText("Parallel jobs"), "0");
  expect(form.getByText("Parallel jobs must be a positive whole number.")).toBeTruthy();
  await userEvent.clear(form.getByLabelText("Parallel jobs"));
  await userEvent.type(form.getByLabelText("Parallel jobs"), "2");
  await userEvent.clear(form.getByLabelText("Context window"));
  await userEvent.type(form.getByLabelText("Context window"), "0");
  expect(form.getByText("Context window must be a positive whole number.")).toBeTruthy();
  await userEvent.type(form.getByLabelText("Context window"), "{Backspace}64000");
  expect((form.getByLabelText("Executor") as HTMLSelectElement).selectedOptions[0]?.textContent).toBe("Default (Native loop)");
  await userEvent.selectOptions(form.getByLabelText("Executor"), "native");
  await userEvent.click(form.getByRole("button", { name: "Save" }));
  expect(save.mock.calls[0]?.[3][0].Value).toEqual({ kind: "local_stand", lane: "free", base_url: "http://lab:1", model: "zai/glm-5", family: "glm", context_window: 64000, optimal_jobs: 2, executor: "native" });
});

test("an unreachable server: the reason, then the model by hand", async () => {
  const family = vi.fn().mockResolvedValue("qwen");
  const { save } = show({ ServerModels: vi.fn().mockRejectedValue(new Error("connection refused")), ModelFamily: family });
  const form = await local();
  await userEvent.type(form.getByLabelText("Server address"), "http://lab:1");
  await userEvent.click(form.getByRole("button", { name: "Show models" }));
  expect(await form.findByText("connection refused")).toBeTruthy();
  await userEvent.click(form.getByRole("button", { name: "Enter the model by hand" }));
  await userEvent.type(form.getByLabelText("Model"), "qwen3");
  await userEvent.click(form.getByRole("button", { name: "Save" }));
  expect(family).toHaveBeenCalledWith("qwen3");
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [set(["profiles", "qwen3"], { kind: "local_stand", lane: "free", base_url: "http://lab:1", model: "qwen3", family: "qwen" })]);
});

test("a model without a family is not saved", async () => {
  const { save } = show({ ServerModels: vi.fn().mockResolvedValue([]), ModelFamily: vi.fn().mockResolvedValue("") });
  const form = await local();
  await userEvent.type(form.getByLabelText("Server address"), "http://lab:1{Enter}");
  expect(await form.findByText("The server names no models: enter the model by hand.")).toBeTruthy();
  await userEvent.type(form.getByLabelText("Model"), "x");
  await userEvent.click(form.getByRole("button", { name: "Save" }));
  expect(await form.findByText("The model family is unknown: enter it in Advanced.")).toBeTruthy();
  expect(save).not.toHaveBeenCalled();
});

test("another address drops the late answer and the chosen model", async () => {
  let late: (v: unknown) => void = () => undefined;
  const models = vi.fn().mockReturnValueOnce(new Promise((r) => (late = r))).mockResolvedValue([q4, glm]);
  show({ ServerModels: models });
  const form = await local();
  await userEvent.type(form.getByLabelText("Server address"), "http://lab:1{Enter}");
  await userEvent.type(form.getByLabelText("Server address"), "2");
  late([glm]);
  await new Promise((r) => setTimeout(r, 0));
  expect(form.queryByLabelText("Model")).toBeNull();
  await userEvent.click(form.getByRole("button", { name: "Show models" }));
  await userEvent.selectOptions(await form.findByLabelText("Model"), "zai/glm-5");
  await userEvent.type(form.getByLabelText("Server address"), "3");
  await userEvent.click(form.getByRole("button", { name: "Show models" }));
  expect(((await form.findByLabelText("Model")) as HTMLSelectElement).value).toBe("");
  expect(value(form, "Family")).toBe("");
  expect(value(form, "Name")).toBe("");
});

test("a saved local profile stays as it is until another model is chosen", async () => {
  const models = vi.fn().mockResolvedValue([model("m", "other", 5), glm]);
  const { save } = show({ ServerModels: models });
  let form = await edit("stand");
  await waitFor(() => expect(form.getByLabelText("Model").tagName).toBe("SELECT"));
  await userEvent.click(form.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(screen.queryByRole("form", { name: "Edit stand" })).toBeNull());
  expect(save).not.toHaveBeenCalled();
  form = await edit("stand");
  await waitFor(() => expect(form.getByLabelText("Model").tagName).toBe("SELECT"));
  await userEvent.selectOptions(form.getByLabelText("Model"), "zai/glm-5");
  await userEvent.click(form.getByRole("button", { name: "Save" }));
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [
    set(["profiles", "stand", "model"], "zai/glm-5"),
    set(["profiles", "stand", "family"], "glm"),
    set(["profiles", "stand", "context_window"], 131072),
  ]);
});

test("a new Claude model: only the model is asked", async () => {
  const { save } = show({}, settings({ effective: { profiles: { stand: profiles.stand } } }));
  const form = await claude();
  expect(form.queryByLabelText("Family")).toBeNull();
  expect(isDisabled(form, "Save")).toBe(true);
  await userEvent.selectOptions(form.getByLabelText("Model"), "Opus");
  await userEvent.click(form.getByRole("button", { name: "Save" }));
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [set(["profiles", "opus"], { kind: "claude_sub", lane: "paid", family: "claude", model: "opus" })]);
});

test("a Claude model by its full name; a taken name is refused", async () => {
  const { save } = show();
  const form = await claude();
  await userEvent.selectOptions(form.getByLabelText("Model"), "Opus");
  expect(value(form, "Name")).toBe("opus-2");
  await userEvent.selectOptions(form.getByLabelText("Model"), "Other…");
  await userEvent.type(form.getByLabelText("Model name"), "claude-opus-5-5");
  expect(value(form, "Name")).toBe("claude-opus-5-5");
  await userEvent.clear(form.getByLabelText("Name"));
  await userEvent.type(form.getByLabelText("Name"), "opus{Enter}");
  expect(form.getByText("A profile named opus already exists.")).toBeTruthy();
  expect(save).not.toHaveBeenCalled();
  await userEvent.type(form.getByLabelText("Name"), "5{Enter}");
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [set(["profiles", "opus5"], { kind: "claude_sub", lane: "paid", family: "claude", model: "claude-opus-5-5" })]);
});

test("a program profile keeps its typed model and its family in Advanced", async () => {
  const s = settings({ effective: { profiles: { ...profiles, tool: { name: "tool", kind: "cli_template", family: "gpt", lane: "paid", program: "codex", model: "gpt-6" } } }, source: { "profiles.tool": "/h/.config/fibe/profiles.yaml" } });
  const { save } = show({ ModelFamily: vi.fn(async (m: string) => m.split("-")[0]) }, s);
  const form = await edit("tool");
  expect(value(form, "Family")).toBe("gpt");
  await userEvent.type(form.getByLabelText("Model name"), "-mini");
  await userEvent.click(form.getByRole("button", { name: "Save" }));
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [set(["profiles", "tool", "model"], "gpt-6-mini")]);
});

test("the first model of each kind becomes the default", async () => {
  const { save } = show({ ServerModels: vi.fn().mockResolvedValue([glm]) }, settings({ effective: { default_local: "", default_paid: "", profiles: {} } }));
  const form = await local();
  await userEvent.type(form.getByLabelText("Server address"), "http://lab:1{Enter}");
  await waitFor(() => expect(value(form, "Model")).toBe("zai/glm-5"));
  await userEvent.click(form.getByRole("button", { name: "Save" }));
  expect(save.mock.calls[0]?.[3][1]).toEqual(set(["default_local"], "glm-5"));
  const c = await claude();
  await userEvent.selectOptions(c.getByLabelText("Model"), "Sonnet");
  await userEvent.click(c.getByRole("button", { name: "Save" }));
  expect(save.mock.calls[1]?.[3][1]).toEqual(set(["default_paid"], "sonnet"));
});

const found = (over: Record<string, unknown> = {}) =>
  vi.fn().mockResolvedValue({ Runtimes: ["docker"], Runtime: "docker", Images: ["postgres:16", "golang:1.27"], Image: "golang:1.27", Pull: "docker pull golang:1", Problem: "", ...over });
const swarm = async () => within(await screen.findByRole("region", { name: "Swarm runs" }));
const SWITCH = "Run chat swarm runs in a sandbox";

test("turning the sandbox on picks the downloaded image", async () => {
  const { save, saveApp } = show({ SandboxOptions: found() });
  const box = await swarm();
  expect(await box.findByLabelText("Image")).toBeTruthy();
  expect(box.queryByLabelText("Container runtime")).toBeNull();
  await userEvent.click(box.getByLabelText(SWITCH));
  await waitFor(() => expect(saveApp).toHaveBeenCalledWith("", [set(["swarm_sandbox"], true)]));
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [set(["sandbox", "image"], "golang:1.27")]);
});

test("only Podman is installed: the runtime is written with the image", async () => {
  const { save, saveApp } = show({ SandboxOptions: found({ Runtimes: ["podman"], Runtime: "podman" }) });
  await userEvent.selectOptions(await screen.findByLabelText("New chats permission mode"), "Sandbox");
  await waitFor(() => expect(saveApp).toHaveBeenCalledWith("", [set(["new_chat_permissions"], "sandbox")]));
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [set(["sandbox", "image"], "golang:1.27"), set(["sandbox", "runtime"], "podman")]);
});

test("a refused image leaves the sandbox off", async () => {
  const { saveApp } = show({ SandboxOptions: found(), Save: vi.fn().mockRejectedValue(new Error("changed on disk")) });
  await userEvent.click((await swarm()).getByLabelText(SWITCH));
  expect(await screen.findByText("changed on disk")).toBeTruthy();
  expect(saveApp).not.toHaveBeenCalled();
});

test("the user's image is kept and can be changed or cleared", async () => {
  const s = settings({ global: { Values: { sandbox: { image: "mine:1" } } } });
  const { save, saveApp } = show({ SandboxOptions: found({ Runtimes: ["docker", "podman"] }) }, s);
  const box = await swarm();
  expect(await box.findByRole("option", { name: "mine:1 (not downloaded)" })).toBeTruthy();
  await userEvent.click(box.getByLabelText(SWITCH));
  await waitFor(() => expect(saveApp).toHaveBeenCalled());
  expect(save).not.toHaveBeenCalled();
  await userEvent.selectOptions(box.getByLabelText("Image"), "postgres:16");
  expect(save).toHaveBeenLastCalledWith("/r", false, "gv", [set(["sandbox", "image"], "postgres:16")]);
  await userEvent.selectOptions(box.getByLabelText("Image"), "");
  expect(save).toHaveBeenLastCalledWith("/r", false, "gv", [del(["sandbox", "image"])]);
  await userEvent.selectOptions(box.getByLabelText("Container runtime"), "Podman");
  expect(save).toHaveBeenLastCalledWith("/r", false, "gv", [set(["sandbox", "runtime"], "podman")]);
});

test("no suitable image: the command that downloads it", async () => {
  const { save, saveApp } = show({ SandboxOptions: found({ Images: ["postgres:16"], Image: "" }) }, settings({ app: { SwarmSandbox: true } }));
  const box = await swarm();
  expect(await box.findByText(/Swarm runs from chats cannot start: no container image is set/)).toBeTruthy();
  expect(box.getByText("docker pull golang:1")).toBeTruthy();
  await userEvent.click(box.getByLabelText(SWITCH));
  expect(saveApp).toHaveBeenCalledWith("", [del(["swarm_sandbox"])]);
  expect(save).not.toHaveBeenCalled();
});

test("no container program: the reason and no image", async () => {
  const { save } = show({ SandboxOptions: found({ Runtimes: null, Runtime: "", Images: null, Image: "", Pull: "", Problem: "Docker or Podman is not installed." }) }, settings({ app: { NewChatPermissions: "sandbox" } }));
  const perm = within(await screen.findByRole("region", { name: "Permissions" }));
  expect(await perm.findByText(/Docker or Podman is not installed\./)).toBeTruthy();
  expect((await swarm()).queryByLabelText("Image")).toBeNull();
  expect(save).not.toHaveBeenCalled();
});

test("empty gate fields show what applies", async () => {
  const s = settings({ global: { Values: {} }, repo: { Values: { gate_cmd: "make check" } }, effective: { gate_cmd: "make check" } });
  Object.assign(s, { GateCheck: "npm test", GateTimeoutMin: 5 });
  show({}, s);
  expect(((await screen.findByLabelText("Gate command")) as HTMLInputElement).placeholder).toBe("npm test");
  expect((screen.getByLabelText("Gate time limit, minutes") as HTMLInputElement).placeholder).toBe("5");
});

test("the toolchain is chosen by hand only when it is not found or already set", async () => {
  const details = async () => (await screen.findByText("Set by hand")).closest("details") as HTMLDetailsElement;
  const first = settings();
  first.Toolchain = "go (manifest go.mod)";
  show({}, first);
  expect((await details()).open).toBe(false);
  document.body.innerHTML = "";
  const second = settings();
  second.ToolchainError = "no manifest";
  show({}, second);
  expect((await details()).open).toBe(true);
});

test("only Podman is installed: an image chosen from the list brings the runtime", async () => {
  const { save } = show({ SandboxOptions: found({ Runtimes: ["podman"], Runtime: "podman", Image: "" }) });
  await userEvent.selectOptions(await (await swarm()).findByLabelText("Image"), "postgres:16");
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [set(["sandbox", "image"], "postgres:16"), set(["sandbox", "runtime"], "podman")]);
});

test("only Podman is installed: turning the sandbox on adds the runtime to the user's image", async () => {
  const { save, saveApp } = show({ SandboxOptions: found({ Runtimes: ["podman"], Runtime: "podman" }) }, settings({ global: { Values: { sandbox: { image: "mine:1" } } } }));
  await userEvent.click((await swarm()).getByLabelText(SWITCH));
  await waitFor(() => expect(saveApp).toHaveBeenCalledWith("", [set(["swarm_sandbox"], true)]));
  expect(save.mock.calls).toEqual([["/r", false, "gv", [set(["sandbox", "runtime"], "podman")]]]);
});

test("editing: a window changed by hand does not keep the family of another model", async () => {
  const models = vi.fn().mockResolvedValueOnce([q4, glm]).mockRejectedValue(new Error("down"));
  const { save } = show({ ServerModels: models, ModelFamily: vi.fn(async (m: string) => (m === "m" ? "qwen" : m.split("-")[0])) });
  const form = await edit("stand");
  await waitFor(() => expect(form.getByLabelText("Model").tagName).toBe("SELECT"));
  await userEvent.selectOptions(form.getByLabelText("Model"), "zai/glm-5");
  await userEvent.clear(form.getByLabelText("Context window"));
  await userEvent.type(form.getByLabelText("Context window"), "64000");
  await userEvent.type(form.getByLabelText("Server address"), "5");
  await userEvent.clear(form.getByLabelText("Model"));
  await userEvent.type(form.getByLabelText("Model"), "kimi-k3");
  await userEvent.click(form.getByRole("button", { name: "Save" }));
  const edits = save.mock.calls[0]?.[3] as { Key: string[]; Value: unknown }[];
  expect(Object.fromEntries(edits.map((e) => [e.Key[2], e.Value]))).toEqual({ base_url: "http://s:80045", model: "kimi-k3", family: "kimi", context_window: 64000 });
});

test("a local profile with its own program keeps Claude Code as the default executor", async () => {
  show({}, settings({ effective: { profiles: { ...profiles, tool: { name: "tool", kind: "local_stand", family: "qwen", lane: "free", base_url: "http://lab:1", program: "/opt/agent", model: "qwen3" } } }, source: { "profiles.tool": "/h/.config/fibe/profiles.yaml" } }));
  const form = await edit("tool");
  expect((form.getByLabelText("Executor") as HTMLSelectElement).options[0]?.textContent).toBe("Default (Claude Code)");
});
