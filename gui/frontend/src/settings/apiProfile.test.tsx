// chat-any-model, спека app-settings «Модели» и «Ключи API»: форма модели по API.
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import { fakeBackend } from "../test/fakeBackend";
import { SettingsScreen } from "./SettingsScreen";
import { profiles, set, settings } from "../test/settingsFixture";

const services = [
  { id: "zai", name: "Z.ai (GLM)", base_url: "https://api.z.ai/api/anthropic", format: "anthropic", family: "glm" },
  { id: "openrouter", name: "OpenRouter", base_url: "https://openrouter.ai/api/v1", format: "openai" },
  { id: "opencode-go", name: "OpenCode Go", base_url: "https://opencode.ai/inference/go/anthropic", format: "anthropic" },
];

function show(over: Record<string, unknown> = {}, load = vi.fn().mockResolvedValue(settings())) {
  const backend = fakeBackend({
    settings: {
      Load: load,
      APIServices: vi.fn().mockResolvedValue(services),
      HasAPIKey: vi.fn().mockResolvedValue(false),
      SetAPIKey: vi.fn().mockResolvedValue(undefined),
      DeleteAPIKey: vi.fn().mockResolvedValue(undefined),
      ServiceModels: vi.fn().mockResolvedValue([]),
      Save: vi.fn().mockResolvedValue(undefined),
      ...over,
    },
  });
  render(
    <BackendContext.Provider value={backend}>
      <SettingsScreen repo="/r" />
    </BackendContext.Provider>,
  );
  return backend;
}

const open = async () => {
  await userEvent.click(await screen.findByRole("button", { name: "Add API model" }));
  return within(screen.getByRole("form", { name: "New API model" }));
};
const field = (form: ReturnType<typeof within>, label: string) => form.getByLabelText(label) as HTMLInputElement;
const model = (ID: string, over: Record<string, unknown> = {}) => ({ ID, Name: ID, Family: ID.split("-")[0], ContextWindow: 0, ...over });
const flash = model("deepseek-v4.1-flash", { Name: "DeepSeek V4.1 Flash 1214", ContextWindow: 1000000 });
const goURL = "https://opencode.ai/inference/go/anthropic";

test("first model of a service: the fields appear step by step and the rest is filled in", async () => {
  const setKeyCall = vi.fn().mockResolvedValue(undefined);
  const models = vi.fn().mockResolvedValue([flash, model("kimi-k3")]);
  const save = vi.fn().mockResolvedValue(undefined);
  show({ SetAPIKey: setKeyCall, ServiceModels: models, Save: save });
  const form = await open();
  for (const l of ["API key", "Model", "Family", "Context window", "Name"]) expect(form.queryByLabelText(l)).toBeNull();
  await userEvent.selectOptions(form.getByLabelText("Service"), "opencode-go");
  const key = await form.findByLabelText("API key");
  for (const l of ["Model", "Family", "Context window", "Name"]) expect(form.queryByLabelText(l)).toBeNull();
  expect(form.queryByRole("button", { name: "Save" })).toBeNull();
  const ask = form.getByRole("button", { name: "Show models" }) as HTMLButtonElement;
  expect(ask.disabled).toBe(true);
  await userEvent.type(key, "typed-key");
  await userEvent.click(ask);
  expect(setKeyCall).toHaveBeenCalledWith(goURL, "typed-key");
  expect(models).toHaveBeenCalledWith(goURL, "anthropic");
  await userEvent.selectOptions(await form.findByLabelText("Model"), "DeepSeek V4.1 Flash 1214");
  expect((form.getByText("Advanced").closest("details") as HTMLDetailsElement).open).toBe(false);
  await userEvent.click(form.getByRole("button", { name: "Save" }));
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [
    set(["profiles", "deepseek-v4.1-flash"], { kind: "api", lane: "paid", base_url: goURL, model: "deepseek-v4.1-flash", family: "deepseek", context_window: 1000000 }),
  ]);
  for (const call of save.mock.calls) expect(JSON.stringify(call)).not.toContain("typed-key");
  await waitFor(() => expect(screen.queryByRole("form", { name: "New API model" })).toBeNull());
});

test("second model of a service: the saved key is used at once; an unknown window is not written", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  show({ HasAPIKey: vi.fn().mockResolvedValue(true), ServiceModels: vi.fn().mockResolvedValue([model("glm-5")]), Save: save });
  const form = await open();
  await userEvent.selectOptions(form.getByLabelText("Service"), "zai");
  await userEvent.selectOptions(await form.findByLabelText("Model"), "glm-5");
  expect(form.queryByLabelText("API key")).toBeNull();
  expect(form.getByText(/Key saved for https:\/\/api\.z\.ai/)).toBeTruthy();
  await userEvent.click(form.getByRole("button", { name: "Save" }));
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [
    set(["profiles", "glm-5"], { kind: "api", lane: "paid", base_url: "https://api.z.ai/api/anthropic", model: "glm-5", family: "glm" }),
  ]);
});

test("a rejected key: the reason, another key or the model by hand", async () => {
  const models = vi.fn().mockRejectedValueOnce(new Error("list models: the service https://opencode.ai rejected the API key")).mockResolvedValue([flash]);
  show({ HasAPIKey: vi.fn().mockResolvedValue(true), ServiceModels: models });
  const form = await open();
  await userEvent.selectOptions(form.getByLabelText("Service"), "opencode-go");
  expect(await form.findByText(/rejected the API key/)).toBeTruthy();
  expect(form.getByRole("button", { name: "Enter the model by hand" })).toBeTruthy();
  await userEvent.type(form.getByLabelText("API key"), "other-key");
  await userEvent.click(form.getByRole("button", { name: "Show models" }));
  expect(await form.findByLabelText("Model")).toBeTruthy();
  expect(form.queryByText(/rejected the API key/)).toBeNull();
});

test("own server without a list: the model is typed, the family comes from the core", async () => {
  const setKeyCall = vi.fn().mockResolvedValue(undefined);
  const save = vi.fn().mockResolvedValue(undefined);
  const family = vi.fn().mockResolvedValue("qwen");
  show({ SetAPIKey: setKeyCall, Save: save, ModelFamily: family });
  const form = await open();
  await userEvent.selectOptions(form.getByLabelText("Service"), "other");
  expect((form.getByRole("button", { name: "Show models" }) as HTMLButtonElement).disabled).toBe(true);
  await userEvent.type(form.getByLabelText("Service address"), "http://127.0.0.1:11434/v1");
  await userEvent.selectOptions(form.getByLabelText("Format"), "openai");
  await userEvent.click(form.getByLabelText("My own server (free)"));
  await userEvent.click(form.getByRole("button", { name: "Show models" }));
  await userEvent.type(await form.findByLabelText("Model"), "qwen/qwen3:8b");
  await userEvent.click(form.getByRole("button", { name: "Save" }));
  expect(setKeyCall).not.toHaveBeenCalled();
  expect(family).toHaveBeenCalledWith("qwen/qwen3:8b");
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [
    set(["profiles", "qwen3-8b"], { kind: "api", lane: "free", base_url: "http://127.0.0.1:11434/v1", format: "openai", model: "qwen/qwen3:8b", family: "qwen" }),
  ]);
});

test("a taken name gets a number; what the user changed in Advanced stays", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  const taken = settings({ effective: { profiles: { ...profiles, "kimi-k3": { name: "kimi-k3", kind: "api", family: "kimi", lane: "paid", base_url: goURL, model: "kimi-k3" } } } });
  show({ HasAPIKey: vi.fn().mockResolvedValue(true), ServiceModels: vi.fn().mockResolvedValue([model("kimi-k3"), flash]), Save: save }, vi.fn().mockResolvedValue(taken));
  const form = await open();
  await userEvent.selectOptions(form.getByLabelText("Service"), "opencode-go");
  await userEvent.selectOptions(await form.findByLabelText("Model"), "kimi-k3");
  expect(field(form, "Name").value).toBe("kimi-k3-2");
  await userEvent.selectOptions(form.getByLabelText("Model"), "deepseek-v4.1-flash");
  expect(field(form, "Name").value).toBe("deepseek-v4.1-flash");
  await userEvent.clear(field(form, "Family"));
  await userEvent.type(field(form, "Family"), "mine");
  await userEvent.click(form.getByRole("button", { name: "Save" }));
  expect(save.mock.calls[0]?.[3][0].Value).toMatchObject({ family: "mine", context_window: 1000000 });
});

test("a late answer of the previous service is dropped, its model is cleared", async () => {
  let late: (v: unknown) => void = () => undefined;
  const models = vi.fn((url: string) => (url === goURL ? new Promise((r) => (late = r)) : Promise.resolve([model("glm-5")])));
  show({ HasAPIKey: vi.fn().mockResolvedValue(true), ServiceModels: models });
  const form = await open();
  await userEvent.selectOptions(form.getByLabelText("Service"), "opencode-go");
  await waitFor(() => expect(models).toHaveBeenCalledTimes(1));
  await userEvent.selectOptions(form.getByLabelText("Service"), "zai");
  await userEvent.selectOptions(await form.findByLabelText("Model"), "glm-5");
  late([flash]);
  await new Promise((r) => setTimeout(r, 0));
  expect([...(form.getByLabelText("Model") as unknown as HTMLSelectElement).options].map((o) => o.value)).not.toContain("deepseek-v4.1-flash");
  await userEvent.selectOptions(form.getByLabelText("Service"), "openrouter");
  expect((await form.findByLabelText("Model") as HTMLSelectElement).value).toBe("");
  expect(field(form, "Family").value).toBe("");
});

test("a refused key keeps the form open and saves nothing", async () => {
  const models = vi.fn();
  show({ SetAPIKey: vi.fn().mockRejectedValue(new Error("save API key: the API key has a space")), ServiceModels: models });
  const form = await open();
  await userEvent.selectOptions(form.getByLabelText("Service"), "zai");
  await userEvent.type(await form.findByLabelText("API key"), "bad");
  await userEvent.click(form.getByRole("button", { name: "Show models" }));
  expect(await form.findByText("save API key: the API key has a space")).toBeTruthy();
  expect(models).not.toHaveBeenCalled();
});

const withGLM = () =>
  settings({
    effective: { profiles: { ...profiles, glm: { name: "glm", kind: "api", family: "glm", lane: "paid", base_url: "https://api.z.ai/api/anthropic", model: "glm-5", format: "anthropic" } } },
    source: { "profiles.glm": "/h/.config/fibe/profiles.yaml" },
  });

test("an API profile with a saved key: the key is not shown, it can be removed", async () => {
  const has = vi.fn().mockResolvedValue(true);
  const del = vi.fn().mockResolvedValue(undefined);
  const save = vi.fn().mockResolvedValue(undefined);
  show({ HasAPIKey: has, DeleteAPIKey: del, Save: save }, vi.fn().mockResolvedValue(withGLM()));
  const item = await screen.findByRole("listitem", { name: "glm" });
  expect(within(item).getByText(/API · glm · glm-5/)).toBeTruthy();
  await userEvent.click(within(item).getByRole("button", { name: "Edit" }));
  const form = screen.getByRole("form", { name: "Edit glm" });
  expect(await within(form).findByText("Key saved for https://api.z.ai")).toBeTruthy();
  expect(has).toHaveBeenCalledWith("https://api.z.ai/api/anthropic");
  expect(within(form).queryByLabelText("API key")).toBeNull();
  await userEvent.click(within(form).getByRole("button", { name: "Remove key" }));
  expect(del).toHaveBeenCalledWith("https://api.z.ai/api/anthropic");
  expect(await within(form).findByText("No key saved for https://api.z.ai")).toBeTruthy();
  await userEvent.clear(within(form).getByLabelText("Model"));
  await userEvent.type(within(form).getByLabelText("Model"), "glm-5-air");
  await userEvent.click(within(form).getByRole("button", { name: "Save" }));
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [set(["profiles", "glm", "model"], "glm-5-air")]);
});

test("API profiles are offered as the orchestrator but not as swarm roles", async () => {
  show({}, vi.fn().mockResolvedValue(withGLM()));
  const paid = (await screen.findByLabelText("Default paid model")) as HTMLSelectElement;
  expect([...paid.options].map((o) => o.value)).not.toContain("glm");
  const orch = screen.getByLabelText("Orchestrator for new chats") as HTMLSelectElement;
  expect([...orch.options].map((o) => o.value)).toContain("glm");
});

test("editing: another model typed by hand changes the detected family, but not the user's own", async () => {
  const family = vi.fn(async (m: string) => m.split("-")[0]);
  for (const [own, want] of [["glm", "kimi"], ["mine", "mine"]]) {
    const save = vi.fn().mockResolvedValue(undefined);
    const s = settings({
      effective: { profiles: { ...profiles, x: { name: "x", kind: "api", family: own, lane: "paid", base_url: goURL, model: "glm-5" } } },
      source: { "profiles.x": "/h/.config/fibe/profiles.yaml" },
    });
    show({ Save: save, ModelFamily: family }, vi.fn().mockResolvedValue(s));
    await userEvent.click(within(await screen.findByRole("listitem", { name: "x" })).getByRole("button", { name: "Edit" }));
    const form = within(screen.getByRole("form", { name: "Edit x" }));
    await userEvent.clear(form.getByLabelText("Model"));
    await userEvent.type(form.getByLabelText("Model"), "kimi-k3");
    await userEvent.click(form.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(save).toHaveBeenCalled());
    const edits = save.mock.calls[0]?.[3] as { Key: string[]; Value: unknown }[];
    expect(edits.find((e) => e.Key[2] === "family")?.Value ?? own).toBe(want);
    cleanup();
  }
});

// Ревью opencode-go: ключ, введённый для одного сервиса, другому не достаётся.
test("editing: a key typed for one service never goes to another", async () => {
  const setKeyCall = vi.fn().mockResolvedValue(undefined);
  show({ HasAPIKey: vi.fn(async (a: string) => a.startsWith("https://openrouter.ai")), SetAPIKey: setKeyCall, Save: vi.fn() }, vi.fn().mockResolvedValue(withGLM()));
  await userEvent.click(within(await screen.findByRole("listitem", { name: "glm" })).getByRole("button", { name: "Edit" }));
  const form = within(screen.getByRole("form", { name: "Edit glm" }));
  await userEvent.type(await form.findByLabelText("API key"), "typed-key");
  const address = form.getByLabelText("Service address");
  await userEvent.clear(address);
  await userEvent.type(address, "https://openrouter.ai/api/v1");
  expect(await form.findByText(/Key saved for https:\/\/openrouter\.ai/)).toBeTruthy();
  await userEvent.click(form.getByRole("button", { name: "Save" }));
  expect(setKeyCall).not.toHaveBeenCalled();
});

test("a model typed by hand does not keep the family and window of the one chosen before", async () => {
  const models = vi.fn().mockResolvedValueOnce([flash]).mockRejectedValue(new Error("rejected the API key"));
  const save = vi.fn().mockResolvedValue(undefined);
  show({ HasAPIKey: vi.fn().mockResolvedValue(true), ServiceModels: models, ModelFamily: vi.fn().mockResolvedValue("kimi"), Save: save });
  const form = await open();
  await userEvent.selectOptions(form.getByLabelText("Service"), "opencode-go");
  await userEvent.selectOptions(await form.findByLabelText("Model"), "deepseek-v4.1-flash");
  await userEvent.click(form.getByRole("button", { name: "Remove key" }));
  await userEvent.type(await form.findByLabelText("API key"), "other-key");
  await userEvent.click(form.getByRole("button", { name: "Show models" }));
  await userEvent.click(await form.findByRole("button", { name: "Enter the model by hand" }));
  await userEvent.type(form.getByLabelText("Model"), "kimi-k3");
  await userEvent.click(form.getByRole("button", { name: "Save" }));
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [set(["profiles", "kimi-k3"], { kind: "api", lane: "paid", base_url: goURL, model: "kimi-k3", family: "kimi" })]);
});

test("a key stored after the service was changed does not mark the new one as saved", async () => {
  let stored: () => void = () => undefined;
  const models = vi.fn().mockResolvedValue([flash]);
  show({ SetAPIKey: vi.fn(() => new Promise<void>((r) => (stored = r))), ServiceModels: models });
  const form = await open();
  await userEvent.selectOptions(form.getByLabelText("Service"), "zai");
  await userEvent.type(await form.findByLabelText("API key"), "typed-key");
  await userEvent.click(form.getByRole("button", { name: "Show models" }));
  await userEvent.selectOptions(form.getByLabelText("Service"), "opencode-go");
  await form.findByLabelText("API key");
  stored();
  await new Promise((r) => setTimeout(r, 0));
  expect(form.queryByText(/Key saved/)).toBeNull();
  expect(models).not.toHaveBeenCalled();
});

test("a key removed after the service was changed does not touch the new one", async () => {
  let removed: () => void = () => undefined;
  show({ HasAPIKey: vi.fn().mockResolvedValue(true), DeleteAPIKey: vi.fn(() => new Promise<void>((r) => (removed = r))), ServiceModels: vi.fn().mockResolvedValue([flash]) });
  const form = await open();
  await userEvent.selectOptions(form.getByLabelText("Service"), "zai");
  await userEvent.click(await form.findByRole("button", { name: "Remove key" }));
  await userEvent.selectOptions(form.getByLabelText("Service"), "opencode-go");
  await form.findByLabelText("Model");
  removed();
  await new Promise((r) => setTimeout(r, 0));
  expect(form.getByText(/Key saved for https:\/\/opencode\.ai/)).toBeTruthy();
  expect(form.getByLabelText("Model")).toBeTruthy();
});
