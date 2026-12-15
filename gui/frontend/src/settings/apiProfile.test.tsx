// chat-any-model, спека app-settings «Модели» и «Ключи API»: форма модели по API.
import { render, screen, waitFor, within } from "@testing-library/react";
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

test("a model from the list of services: the key goes to the key store, not to the config", async () => {
  const setKey = vi.fn().mockResolvedValue(undefined);
  const models = vi.fn().mockResolvedValue(["glm-5", "glm-5-air"]);
  const save = vi.fn().mockResolvedValue(undefined);
  show({ SetAPIKey: setKey, ServiceModels: models, Save: save });
  await userEvent.click(await screen.findByRole("button", { name: "Add API model" }));
  const form = screen.getByRole("form", { name: "New API model" });
  await userEvent.type(within(form).getByLabelText("Name"), "glm");
  await userEvent.selectOptions(within(form).getByLabelText("Service"), "zai");
  expect((within(form).getByLabelText("Family") as HTMLInputElement).value).toBe("glm");
  await userEvent.type(within(form).getByLabelText("API key"), "sk-typed");
  await userEvent.click(within(form).getByRole("button", { name: "Ask the service" }));
  expect(setKey).toHaveBeenCalledWith("https://api.z.ai/api/anthropic", "sk-typed");
  expect(models).toHaveBeenCalledWith("https://api.z.ai/api/anthropic", "anthropic");
  expect(await within(form).findByText("The service names 2 models.")).toBeTruthy();
  expect(within(form).getByText("Key saved for https://api.z.ai")).toBeTruthy();
  expect((within(form).getByLabelText("API key") as HTMLInputElement).value).toBe("");
  await userEvent.selectOptions(within(form).getByLabelText("Model"), "glm-5");
  await userEvent.click(within(form).getByRole("button", { name: "Save" }));
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [
    set(["profiles", "glm"], { kind: "api", lane: "paid", base_url: "https://api.z.ai/api/anthropic", model: "glm-5", family: "glm" }),
  ]);
  for (const call of save.mock.calls) expect(JSON.stringify(call)).not.toContain("sk-typed");
  await waitFor(() => expect(screen.queryByRole("form", { name: "New API model" })).toBeNull());
});

test("other service: own address, format and a free own server; the key is saved with the profile", async () => {
  const setKey = vi.fn().mockResolvedValue(undefined);
  const save = vi.fn().mockResolvedValue(undefined);
  show({ SetAPIKey: setKey, Save: save });
  await userEvent.click(await screen.findByRole("button", { name: "Add API model" }));
  const form = screen.getByRole("form", { name: "New API model" });
  await userEvent.type(within(form).getByLabelText("Name"), "ollama");
  await userEvent.selectOptions(within(form).getByLabelText("Service"), "other");
  await userEvent.type(within(form).getByLabelText("Service address"), "http://127.0.0.1:11434/v1");
  await userEvent.selectOptions(within(form).getByLabelText("Format"), "openai");
  await userEvent.click(within(form).getByLabelText("My own server (free)"));
  await userEvent.type(within(form).getByLabelText("Model"), "qwen3");
  await userEvent.type(within(form).getByLabelText("Family"), "qwen");
  await userEvent.type(within(form).getByLabelText("Context window"), "32768");
  await userEvent.type(within(form).getByLabelText("API key"), "k1");
  await userEvent.click(within(form).getByRole("button", { name: "Save" }));
  expect(setKey).toHaveBeenCalledWith("http://127.0.0.1:11434/v1", "k1");
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [
    set(["profiles", "ollama"], { kind: "api", lane: "free", base_url: "http://127.0.0.1:11434/v1", format: "openai", model: "qwen3", family: "qwen", context_window: 32768 }),
  ]);
});

test("a refused key keeps the form open and saves nothing", async () => {
  const save = vi.fn();
  show({ SetAPIKey: vi.fn().mockRejectedValue(new Error("save API key: the API key has a space")), Save: save });
  await userEvent.click(await screen.findByRole("button", { name: "Add API model" }));
  const form = screen.getByRole("form", { name: "New API model" });
  await userEvent.type(within(form).getByLabelText("Name"), "glm");
  await userEvent.selectOptions(within(form).getByLabelText("Service"), "zai");
  await userEvent.type(within(form).getByLabelText("Model"), "glm-5");
  await userEvent.type(within(form).getByLabelText("API key"), "bad");
  await userEvent.click(within(form).getByRole("button", { name: "Save" }));
  expect(await within(form).findByText("save API key: the API key has a space")).toBeTruthy();
  expect(save).not.toHaveBeenCalled();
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
  expect((within(form).getByLabelText("API key") as HTMLInputElement).value).toBe("");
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

// opencode-go, «OpenCode Go в списке сервисов».
const hint = /Use the base family name/;

test("OpenCode Go: the family is typed by the user, the profile gets the address and the paid lane", async () => {
  const setKeyCall = vi.fn().mockResolvedValue(undefined);
  const save = vi.fn().mockResolvedValue(undefined);
  show({ SetAPIKey: setKeyCall, Save: save, ServiceModels: vi.fn().mockResolvedValue(["glm-5.3", "kimi-k3"]) });
  await userEvent.click(await screen.findByRole("button", { name: "Add API model" }));
  const form = screen.getByRole("form", { name: "New API model" });
  await userEvent.type(within(form).getByLabelText("Name"), "go-glm");
  await userEvent.selectOptions(within(form).getByLabelText("Service"), "opencode-go");
  expect(within(form).getByText(hint)).toBeTruthy();
  await userEvent.type(within(form).getByLabelText("API key"), "sk-oc");
  await userEvent.click(within(form).getByRole("button", { name: "Ask the service" }));
  expect(await within(form).findByText("The service names 2 models.")).toBeTruthy();
  await userEvent.selectOptions(within(form).getByLabelText("Model"), "glm-5.3");
  expect((within(form).getByRole("button", { name: "Save" }) as HTMLButtonElement).disabled).toBe(true);
  await userEvent.type(within(form).getByLabelText("Family"), "glm");
  await userEvent.click(within(form).getByRole("button", { name: "Save" }));
  expect(setKeyCall).toHaveBeenCalledWith("https://opencode.ai/inference/go/anthropic", "sk-oc");
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [
    set(["profiles", "go-glm"], { kind: "api", lane: "paid", base_url: "https://opencode.ai/inference/go/anthropic", model: "glm-5.3", family: "glm" }),
  ]);
});

test("changing the service drops the family it filled in and keeps a typed one", async () => {
  show();
  await userEvent.click(await screen.findByRole("button", { name: "Add API model" }));
  const form = screen.getByRole("form", { name: "New API model" });
  const family = within(form).getByLabelText("Family") as HTMLInputElement;
  const service = within(form).getByLabelText("Service");
  await userEvent.selectOptions(service, "zai");
  expect(family.value).toBe("glm");
  expect(within(form).queryByText(hint)).toBeNull();
  await userEvent.selectOptions(service, "opencode-go");
  expect(family.value).toBe("");
  await userEvent.type(family, "kimi");
  await userEvent.selectOptions(service, "openrouter");
  expect(family.value).toBe("kimi");
  expect(within(form).getByText(hint)).toBeTruthy();
});
