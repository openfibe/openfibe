// add-gui 5.8, спека app-settings: экран настроек — файлы, модели по умолчанию,
// профили с проверкой, режимы.
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import type { app } from "../api/models";
import { fakeBackend } from "../test/fakeBackend";
import { SettingsScreen } from "./SettingsScreen";
import { G, R, del, profiles, set, settings } from "../test/settingsFixture";

function show(load: ReturnType<typeof vi.fn>, over: Record<string, unknown> = {}) {
  const backend = fakeBackend({ settings: { Load: load, ...over } });
  render(
    <BackendContext.Provider value={backend}>
      <SettingsScreen repo="/r" />
    </BackendContext.Provider>,
  );
  return backend;
}


test("files: both layers are named, the global one is where values are written", async () => {
  show(vi.fn().mockResolvedValue(settings()));
  const files = await screen.findByRole("region", { name: "Config files" });
  expect(within(files).getByText(G)).toBeTruthy();
  expect(within(files).getByText(R)).toBeTruthy();
  expect(within(files).getByText("not created")).toBeTruthy();
});

test("an overridden default names the project file and writes only the global one", async () => {
  const load = vi
    .fn()
    .mockResolvedValue(settings({ effective: { default_local: "gemma" }, repo: { Set: ["default_local"], File: { Path: R, Data: null, Version: "rv" }, Values: { default_local: "gemma" } }, source: { default_local: R } }));
  const save = vi.fn().mockResolvedValue(undefined);
  show(load, { Save: save });
  const box = (await screen.findByLabelText("Default local model")) as HTMLSelectElement;
  expect(box.value).toBe("stand");
  expect(screen.getByText(`This project sets gemma in ${R}; that value applies here.`)).toBeTruthy();
  await userEvent.selectOptions(box, "gemma");
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [set(["default_local"], "gemma")]);
  await waitFor(() => expect(load).toHaveBeenCalledTimes(2));
});

test("default models offer only profiles of their lane; the paid one is marked", async () => {
  show(vi.fn().mockResolvedValue(settings()));
  const local = (await screen.findByLabelText("Default local model")) as HTMLSelectElement;
  expect([...local.options].map((o) => o.value)).toEqual(["gemma", "stand"]);
  const paid = screen.getByLabelText("Default paid model") as HTMLSelectElement;
  expect([...paid.options].map((o) => o.textContent)).toEqual(["opus (paid)", "sonnet (paid)"]);
});

test("the orchestrator for new chats is an app setting; none means the default local model", async () => {
  const saveApp = vi.fn().mockResolvedValue(undefined);
  const load = vi.fn().mockResolvedValueOnce(settings()).mockResolvedValue(settings({ app: { Orchestrator: "opus" } }));
  show(load, { SaveApp: saveApp });
  const box = (await screen.findByLabelText("Orchestrator for new chats")) as HTMLSelectElement;
  expect(box.value).toBe("");
  expect(box.options[0].textContent).toBe("Default local model (stand)");
  await userEvent.selectOptions(box, "opus");
  expect(saveApp).toHaveBeenCalledWith("", [set(["orchestrator"], "opus")]);
  await waitFor(() => expect((screen.getByLabelText("Orchestrator for new chats") as HTMLSelectElement).value).toBe("opus"));
  expect(screen.getByText("Written to /h/.config/fibe/app.yaml")).toBeTruthy();
  await userEvent.selectOptions(screen.getByLabelText("Orchestrator for new chats"), "");
  expect(saveApp).toHaveBeenLastCalledWith("", [del(["orchestrator"])]);
});

test("a broken file is named with its line, nothing can be edited", async () => {
  const err = `${R}: parse YAML: yaml: line 2: did not find expected node content`;
  show(vi.fn().mockResolvedValue(settings({ effective: null, error: err, repo: { Error: err, File: { Path: R, Data: null, Version: "rv" } } })));
  expect((await screen.findAllByText(err)).length).toBe(1);
  expect(screen.queryByLabelText("Default local model")).toBeNull();
  expect(screen.queryByRole("region", { name: "Models" })).toBeNull();
  expect(screen.getByText("Fix the file and press Reload.")).toBeTruthy();
});

test("a file changed on disk: the save is refused, the new content is shown", async () => {
  const load = vi.fn().mockResolvedValueOnce(settings()).mockResolvedValue(settings({ effective: { default_paid: "sonnet" }, global: { File: { Path: G, Data: null, Version: "gv2" }, Values: { default_paid: "sonnet" } } }));
  const save = vi.fn().mockRejectedValue(new Error(`${G}: config file changed on disk, review the new content and try again`));
  show(load, { Save: save });
  await userEvent.selectOptions(await screen.findByLabelText("Default paid model"), "sonnet");
  expect(await screen.findByRole("alert")).toHaveProperty("textContent", `${G}: config file changed on disk, review the new content and try again`);
  await waitFor(() => expect(load).toHaveBeenCalledTimes(2));
  expect((screen.getByLabelText("Default paid model") as HTMLSelectElement).value).toBe("sonnet");
});

test("profiles: paid ones are marked, the file and the uses are named", async () => {
  show(vi.fn().mockResolvedValue(settings()));
  const opus = await screen.findByRole("listitem", { name: "opus" });
  expect(within(opus).getByText("paid")).toBeTruthy();
  expect(within(opus).getByText("Used by default_paid, modes.quality.paid")).toBeTruthy();
  const stand = screen.getByRole("listitem", { name: "stand" });
  expect(within(stand).queryByText("paid")).toBeNull();
  expect(within(stand).getByText(/local · qwen · m · http:\/\/s:8004/)).toBeTruthy();
});

test("deleting a profile in use is refused with the places it is used", async () => {
  const msg = "delete profile opus: it is used by default_paid, modes.quality.paid; choose another profile there first";
  const remove = vi.fn().mockRejectedValue(new Error(msg));
  show(vi.fn().mockResolvedValue(settings()), { DeleteProfile: remove });
  await userEvent.click(within(await screen.findByRole("listitem", { name: "opus" })).getByRole("button", { name: "Delete" }));
  await userEvent.click(screen.getByRole("button", { name: "Delete opus" }));
  expect(remove).toHaveBeenCalledWith("/r", false, "gv", "opus");
  expect((await screen.findByRole("alert")).textContent).toBe(msg);
});

test("a free profile is deleted from the file that defines it after confirmation", async () => {
  const remove = vi.fn().mockResolvedValue(undefined);
  show(vi.fn().mockResolvedValue(settings({ source: { "profiles.gemma": R }, repo: { File: { Path: R, Data: null, Version: "rv" } } })), { DeleteProfile: remove });
  await userEvent.click(within(await screen.findByRole("listitem", { name: "gemma" })).getByRole("button", { name: "Delete" }));
  await userEvent.click(screen.getByRole("button", { name: "Keep" }));
  expect(remove).not.toHaveBeenCalled();
  await userEvent.click(within(screen.getByRole("listitem", { name: "gemma" })).getByRole("button", { name: "Delete" }));
  await userEvent.click(screen.getByRole("button", { name: "Delete gemma" }));
  expect(remove).toHaveBeenCalledWith("/r", true, "rv", "gemma");
});

test("checking a profile shows the result; a Claude check makes no paid call", async () => {
  const check = vi
    .fn()
    .mockResolvedValueOnce({ OK: true, Models: ["m", "x"], Active: "m", Paid: false, Detail: "the server answers; active model m" })
    .mockResolvedValueOnce({ OK: true, Models: null, Active: "", Paid: true, Detail: "found /usr/bin/claude; no paid call was made, the first run will show whether the account works" });
  show(vi.fn().mockResolvedValue(settings()), { Check: check });
  const stand = await screen.findByRole("listitem", { name: "stand" });
  await userEvent.click(within(stand).getByRole("button", { name: "Check" }));
  expect(check).toHaveBeenCalledWith("/r", "stand");
  expect(await within(stand).findByText("Ready: the server answers; active model m")).toBeTruthy();
  const opus = screen.getByRole("listitem", { name: "opus" });
  await userEvent.click(within(opus).getByRole("button", { name: "Check" }));
  expect(await within(opus).findByText(/^Ready: found \/usr\/bin\/claude; no paid call was made/)).toBeTruthy();
});

test("a failed check says so", async () => {
  const check = vi.fn().mockResolvedValue({ OK: false, Models: ["x"], Active: "x", Paid: false, Detail: "the server does not offer model g" });
  show(vi.fn().mockResolvedValue(settings()), { Check: check });
  const gemma = await screen.findByRole("listitem", { name: "gemma" });
  await userEvent.click(within(gemma).getByRole("button", { name: "Check" }));
  expect(await within(gemma).findByText("Not ready: the server does not offer model g")).toBeTruthy();
});

test("adding a local model offers the models the server names", async () => {
  const models = vi.fn().mockResolvedValue(["q1", "q2"]);
  const save = vi.fn().mockResolvedValue(undefined);
  show(vi.fn().mockResolvedValue(settings()), { ServerModels: models, Save: save });
  await userEvent.click(await screen.findByRole("button", { name: "Add local model" }));
  const form = screen.getByRole("form", { name: "New local model" });
  await userEvent.type(within(form).getByLabelText("Name"), "lab");
  await userEvent.type(within(form).getByLabelText("Server address"), "http://lab:8000");
  await userEvent.click(within(form).getByRole("button", { name: "Ask the server" }));
  expect(models).toHaveBeenCalledWith("http://lab:8000");
  expect(await within(form).findByText("The server names 2 models.")).toBeTruthy();
  await userEvent.selectOptions(within(form).getByLabelText("Model"), "q2");
  await userEvent.type(within(form).getByLabelText("Family"), "qwen");
  await userEvent.type(within(form).getByLabelText("Context window"), "131072");
  await userEvent.selectOptions(within(form).getByLabelText("Executor"), "native");
  await userEvent.click(within(form).getByRole("button", { name: "Save" }));
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [
    set(["profiles", "lab"], { kind: "local_stand", lane: "free", family: "qwen", base_url: "http://lab:8000", model: "q2", context_window: 131072, executor: "native" }),
  ]);
  await waitFor(() => expect(screen.queryByRole("form", { name: "New local model" })).toBeNull());
});

test("an unreachable server is named and the model can be typed", async () => {
  const models = vi.fn().mockRejectedValue(new Error("model server http://lab:1 is unavailable: connection refused"));
  show(vi.fn().mockResolvedValue(settings()), { ServerModels: models });
  await userEvent.click(await screen.findByRole("button", { name: "Add local model" }));
  const form = screen.getByRole("form", { name: "New local model" });
  await userEvent.type(within(form).getByLabelText("Server address"), "http://lab:1");
  await userEvent.click(within(form).getByRole("button", { name: "Ask the server" }));
  expect(await within(form).findByText("model server http://lab:1 is unavailable: connection refused")).toBeTruthy();
  expect(within(form).getByLabelText("Model").tagName).toBe("INPUT");
});

test("a new profile needs a free name", async () => {
  const save = vi.fn();
  show(vi.fn().mockResolvedValue(settings()), { Save: save });
  await userEvent.click(await screen.findByRole("button", { name: "Add Claude model" }));
  const form = screen.getByRole("form", { name: "New Claude model" });
  expect((within(form).getByRole("button", { name: "Save" }) as HTMLButtonElement).disabled).toBe(true);
  await userEvent.type(within(form).getByLabelText("Name"), "opus");
  expect(within(form).getByText("A profile named opus already exists.")).toBeTruthy();
  expect((within(form).getByRole("button", { name: "Save" }) as HTMLButtonElement).disabled).toBe(true);
  await userEvent.type(within(form).getByLabelText("Name"), "2");
  expect((within(form).getByLabelText("Family") as HTMLInputElement).value).toBe("claude");
  await userEvent.type(within(form).getByLabelText("Model"), "claude-opus-5-5");
  await userEvent.click(within(form).getByRole("button", { name: "Save" }));
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [set(["profiles", "opus2"], { kind: "claude_sub", lane: "paid", family: "claude", model: "claude-opus-5-5" })]);
});

test("editing a profile writes only the changed fields", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  show(vi.fn().mockResolvedValue(settings()), { Save: save });
  await userEvent.click(within(await screen.findByRole("listitem", { name: "stand" })).getByRole("button", { name: "Edit" }));
  const form = screen.getByRole("form", { name: "Edit stand" });
  expect((within(form).getByLabelText("Model") as HTMLInputElement).value).toBe("m");
  const jobs = within(form).getByLabelText("Parallel jobs");
  await userEvent.clear(jobs);
  const ctx = within(form).getByLabelText("Context window");
  await userEvent.clear(ctx);
  await userEvent.type(ctx, "262144");
  await userEvent.click(within(form).getByRole("button", { name: "Save" }));
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [set(["profiles", "stand", "context_window"], 262144), del(["profiles", "stand", "optimal_jobs"])]);
});

// Ревью этапа 5: после отказа «файл изменили снаружи» форма берёт новые значения —
// повторное сохранение не возвращает чужую правку старым черновиком.
test("after a refused save the profile form shows the new content", async () => {
  const changed = settings({
    effective: { profiles: { ...profiles, stand: { ...profiles.stand, model: "m2" } } },
    global: { File: { Path: G, Data: null, Version: "gv2" } },
  });
  const load = vi.fn().mockResolvedValueOnce(settings()).mockResolvedValue(changed);
  const save = vi.fn().mockRejectedValueOnce(new Error(`${G}: config file changed on disk, review the new content and try again`)).mockResolvedValue(undefined);
  show(load, { Save: save });
  await userEvent.click(within(await screen.findByRole("listitem", { name: "stand" })).getByRole("button", { name: "Edit" }));
  let form = screen.getByRole("form", { name: "Edit stand" });
  const ctx = within(form).getByLabelText("Context window");
  await userEvent.clear(ctx);
  await userEvent.type(ctx, "262144");
  await userEvent.click(within(form).getByRole("button", { name: "Save" }));
  await waitFor(() => expect(load).toHaveBeenCalledTimes(2));
  form = await screen.findByRole("form", { name: "Edit stand" });
  await waitFor(() => expect((within(form).getByLabelText("Model") as HTMLInputElement).value).toBe("m2"));
  expect((within(form).getByLabelText("Context window") as HTMLInputElement).value).toBe("600000");
  await userEvent.click(within(form).getByRole("button", { name: "Save" }));
  expect(save).toHaveBeenCalledTimes(1);
});

test("editing with no change writes nothing", async () => {
  const save = vi.fn();
  show(vi.fn().mockResolvedValue(settings()), { Save: save });
  await userEvent.click(within(await screen.findByRole("listitem", { name: "opus" })).getByRole("button", { name: "Edit" }));
  const form = screen.getByRole("form", { name: "Edit opus" });
  expect(within(form).queryByLabelText("Server address")).toBeNull();
  await userEvent.click(within(form).getByRole("button", { name: "Save" }));
  expect(save).not.toHaveBeenCalled();
  expect(screen.queryByRole("form", { name: "Edit opus" })).toBeNull();
});

test("modes side by side with their paid calls", async () => {
  show(vi.fn().mockResolvedValue(settings()));
  const modes = await screen.findByRole("region", { name: "Modes" });
  const heads = within(modes).getAllByRole("heading", { level: 4 }).map((h) => h.textContent);
  expect(heads).toEqual(["Cheap", "Balanced", "Power"]);
  const cheap = within(modes).getByRole("group", { name: "Cheap" });
  expect(within(cheap).getByText("At most 1 paid call: the planner.")).toBeTruthy();
  expect(within(cheap).queryByLabelText("Paid calls")).toBeNull();
  const power = within(modes).getByRole("group", { name: "Power" });
  expect(within(power).getByText("At most 8 paid calls per task, the planner included; the rest go to the judge, probes, a paid candidate and escalation.")).toBeTruthy();
  expect((within(power).getByLabelText("Candidates") as HTMLInputElement).value).toBe("3");
  expect(within(power).queryByLabelText("Probes")).toBeNull();
  const balanced = within(modes).getByRole("group", { name: "Balanced" });
  expect((within(balanced).getByLabelText("Probes") as HTMLSelectElement).value).toBe("auto");
});

test("a mode saves only what changed", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  show(vi.fn().mockResolvedValue(settings()), { Save: save });
  const power = await screen.findByRole("group", { name: "Power" });
  const save1 = within(power).getByRole("button", { name: "Save Power" }) as HTMLButtonElement;
  expect(save1.disabled).toBe(true);
  await userEvent.selectOptions(within(power).getByLabelText("Paid model"), "sonnet");
  const calls = within(power).getByLabelText("Paid calls");
  await userEvent.clear(calls);
  await userEvent.type(calls, "6");
  await userEvent.selectOptions(within(power).getByLabelText("Orchestrator"), "opus");
  await userEvent.click(save1);
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [
    set(["modes", "quality", "paid"], "sonnet"),
    set(["modes", "quality", "max_paid_calls"], 6),
    set(["modes", "quality", "orchestrator"], "opus"),
  ]);
});

test("candidates and the paid model of one family are refused before saving", async () => {
  const save = vi.fn();
  const fam = { ...profiles, opus: { ...profiles.opus, family: "qwen" } };
  show(vi.fn().mockResolvedValue(settings({ effective: { profiles: fam } })), { Save: save });
  const power = await screen.findByRole("group", { name: "Power" });
  await userEvent.selectOptions(within(power).getByLabelText("Candidates model"), "gemma");
  await userEvent.selectOptions(within(power).getByLabelText("Candidates model"), "stand");
  expect(within(power).getByText("The candidates (stand) and the paid model (opus) are both of family qwen: the judge must be of another family.")).toBeTruthy();
  expect((within(power).getByRole("button", { name: "Save Power" }) as HTMLButtonElement).disabled).toBe(true);
});

test("out-of-range numbers are refused before saving", async () => {
  show(vi.fn().mockResolvedValue(settings()));
  const power = await screen.findByRole("group", { name: "Power" });
  const calls = within(power).getByLabelText("Paid calls");
  await userEvent.clear(calls);
  await userEvent.type(calls, "9");
  expect(within(power).getByText("Paid calls must be from 4 to 8.")).toBeTruthy();
  const cand = within(power).getByLabelText("Candidates");
  await userEvent.clear(cand);
  await userEvent.type(cand, "0");
  expect(within(power).getByText("Candidates must be from 1 to 3.")).toBeTruthy();
  expect((within(power).getByRole("button", { name: "Save Power" }) as HTMLButtonElement).disabled).toBe(true);
});

test("cheap may share the family: its paid model only plans", async () => {
  const fam = { ...profiles, opus: { ...profiles.opus, family: "qwen" } };
  show(vi.fn().mockResolvedValue(settings({ effective: { profiles: fam } })));
  const cheap = await screen.findByRole("group", { name: "Cheap" });
  const c = within(cheap).getByLabelText("Candidates");
  await userEvent.clear(c);
  await userEvent.type(c, "1");
  expect(within(cheap).queryByText(/judge must be of another family/)).toBeNull();
  expect((within(cheap).getByRole("button", { name: "Save Cheap" }) as HTMLButtonElement).disabled).toBe(false);
});

test("reset removes only that mode and only when it is set", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  show(vi.fn().mockResolvedValue(settings()), { Save: save });
  const power = await screen.findByRole("group", { name: "Power" });
  expect((within(screen.getByRole("group", { name: "Cheap" })).getByRole("button", { name: "Reset Cheap" }) as HTMLButtonElement).disabled).toBe(true);
  await userEvent.click(within(power).getByRole("button", { name: "Reset Power" }));
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [del(["modes", "quality"])]);
});

test("without a project the global config is shown alone", async () => {
  const load = vi.fn().mockResolvedValue(settings({ repo: { File: { Path: "", Data: null, Version: "" } } }));
  const backend = fakeBackend({ settings: { Load: load } });
  render(
    <BackendContext.Provider value={backend}>
      <SettingsScreen repo="" />
    </BackendContext.Provider>,
  );
  const files = await screen.findByRole("region", { name: "Config files" });
  expect(load).toHaveBeenCalledWith("");
  expect(within(files).queryByText("Project")).toBeNull();
});

test("an unreadable file shows its error, not \"not created\"", async () => {
  const err = `read ${R}: permission denied`;
  show(vi.fn().mockResolvedValue(settings({ effective: null, error: err, repo: { Error: err } })));
  const files = await screen.findByRole("region", { name: "Config files" });
  expect(within(files).getByText(err)).toBeTruthy();
  expect(within(files).queryByText("not created")).toBeNull();
});

test("a merged-config error unlike the layer errors is shown too", async () => {
  const err = "modes.quality: profile \"gone\" is not configured";
  show(vi.fn().mockResolvedValue(settings({ effective: null, error: err })));
  expect(await screen.findByText(err)).toBeTruthy();
});

test("a default naming a missing profile is shown as missing", async () => {
  show(vi.fn().mockResolvedValue(settings({ global: { Values: { default_local: "gone", default_paid: "opus" } } })));
  const local = (await screen.findByLabelText("Default local model")) as HTMLSelectElement;
  expect(local.value).toBe("gone");
  expect(local.options[0].textContent).toBe("gone (missing)");
});

test("a slow load of the previous project does not replace the new one", async () => {
  let first: (v: app.Settings) => void = () => {};
  const load = vi.fn((repo: string) =>
    repo === "/a" ? new Promise<app.Settings>((r) => (first = r)) : Promise.resolve(settings({ global: { Values: { default_local: "gemma" } } })),
  );
  const backend = fakeBackend({ settings: { Load: load } });
  const { rerender } = render(
    <BackendContext.Provider value={backend}>
      <SettingsScreen repo="/b" />
    </BackendContext.Provider>,
  );
  expect(((await screen.findByLabelText("Default local model")) as HTMLSelectElement).value).toBe("gemma");
  rerender(
    <BackendContext.Provider value={backend}>
      <SettingsScreen repo="/a" />
    </BackendContext.Provider>,
  );
  expect(screen.queryByLabelText("Default local model")).toBeNull();
  rerender(
    <BackendContext.Provider value={backend}>
      <SettingsScreen repo="/b" />
    </BackendContext.Provider>,
  );
  await screen.findByLabelText("Default local model");
  const { act } = await import("@testing-library/react");
  await act(async () => first(settings()));
  expect((screen.getByLabelText("Default local model") as HTMLSelectElement).value).toBe("gemma");
});

test("a failed load of the previous project does not show its error", async () => {
  let fail: (e: Error) => void = () => {};
  const load = vi.fn((repo: string) => (repo === "/a" ? new Promise<app.Settings>((_, r) => (fail = r)) : Promise.resolve(settings())));
  const backend = fakeBackend({ settings: { Load: load } });
  const { rerender } = render(
    <BackendContext.Provider value={backend}>
      <SettingsScreen repo="/a" />
    </BackendContext.Provider>,
  );
  rerender(
    <BackendContext.Provider value={backend}>
      <SettingsScreen repo="/b" />
    </BackendContext.Provider>,
  );
  await screen.findByLabelText("Default local model");
  const { act } = await import("@testing-library/react");
  await act(async () => fail(new Error("old project")));
  expect(screen.queryByRole("alert")).toBeNull();
});

test("a check that fails to run says not ready", async () => {
  show(vi.fn().mockResolvedValue(settings()), { Check: vi.fn().mockRejectedValue(new Error("check profile stand: boom")) });
  const stand = await screen.findByRole("listitem", { name: "stand" });
  await userEvent.click(within(stand).getByRole("button", { name: "Check" }));
  expect(await within(stand).findByText("Not ready: check profile stand: boom")).toBeTruthy();
});

test("the delete confirmation closes once the delete is sent; unused profiles name no uses", async () => {
  show(vi.fn().mockResolvedValue(settings()), { DeleteProfile: vi.fn().mockResolvedValue(undefined) });
  const gemma = await screen.findByRole("listitem", { name: "gemma" });
  expect(within(gemma).queryByText(/Used by/)).toBeNull();
  await userEvent.click(within(gemma).getByRole("button", { name: "Delete" }));
  await userEvent.click(screen.getByRole("button", { name: "Delete gemma" }));
  await waitFor(() => expect(screen.queryByRole("button", { name: "Delete gemma" })).toBeNull());
});

test("a local profile needs an address, a family and positive numbers", async () => {
  show(vi.fn().mockResolvedValue(settings()));
  await userEvent.click(await screen.findByRole("button", { name: "Add local model" }));
  const form = screen.getByRole("form", { name: "New local model" });
  const saveBtn = within(form).getByRole("button", { name: "Save" }) as HTMLButtonElement;
  await userEvent.type(within(form).getByLabelText("Name"), "lab");
  await userEvent.type(within(form).getByLabelText("Family"), "qwen");
  expect(saveBtn.disabled).toBe(true);
  await userEvent.type(within(form).getByLabelText("Server address"), "http://lab:1");
  expect(saveBtn.disabled).toBe(false);
  await userEvent.type(within(form).getByLabelText("Context window"), "0");
  expect(within(form).getByText("Context window must be a positive whole number.")).toBeTruthy();
  expect(saveBtn.disabled).toBe(true);
  await userEvent.clear(within(form).getByLabelText("Context window"));
  await userEvent.clear(within(form).getByLabelText("Family"));
  expect(saveBtn.disabled).toBe(true);
});

test("enter does not save a form with a problem", async () => {
  const save = vi.fn();
  show(vi.fn().mockResolvedValue(settings()), { Save: save });
  await userEvent.click(await screen.findByRole("button", { name: "Add Claude model" }));
  const form = screen.getByRole("form", { name: "New Claude model" });
  await userEvent.type(within(form).getByLabelText("Name"), "opus{Enter}");
  expect(save).not.toHaveBeenCalled();
});

test("a server that names no models leaves the model to type", async () => {
  show(vi.fn().mockResolvedValue(settings()), { ServerModels: vi.fn().mockResolvedValue([]) });
  await userEvent.click(await screen.findByRole("button", { name: "Add local model" }));
  const form = screen.getByRole("form", { name: "New local model" });
  await userEvent.type(within(form).getByLabelText("Server address"), "http://lab:1");
  await userEvent.click(within(form).getByRole("button", { name: "Ask the server" }));
  expect(await within(form).findByText("The server names 0 models.")).toBeTruthy();
  expect(within(form).getByLabelText("Model").tagName).toBe("INPUT");
});

test("a fractional number of candidates is refused", async () => {
  show(vi.fn().mockResolvedValue(settings()));
  const power = await screen.findByRole("group", { name: "Power" });
  const cand = within(power).getByLabelText("Candidates");
  await userEvent.clear(cand);
  await userEvent.type(cand, "2.5");
  expect(within(power).getByText("Candidates must be from 1 to 3.")).toBeTruthy();
});

test("clearing a mode's orchestrator removes the key", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  const modes = settings().Config.Modes!.map((m) => (m.name === "quality" ? { ...m, orchestrator: "opus" } : m));
  const s = settings();
  s.Config.Modes = modes;
  show(vi.fn().mockResolvedValue(s), { Save: save });
  const power = await screen.findByRole("group", { name: "Power" });
  await userEvent.selectOptions(within(power).getByLabelText("Orchestrator"), "");
  await userEvent.click(within(power).getByRole("button", { name: "Save Power" }));
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [del(["modes", "quality", "orchestrator"])]);
});

test("after a write the mode shows the values read back", async () => {
  const reset = settings({ global: { File: { Path: G, Data: null, Version: "gv2" }, Set: [] } });
  const load = vi.fn().mockResolvedValueOnce(settings()).mockResolvedValue(reset);
  show(load, { Save: vi.fn().mockResolvedValue(undefined) });
  const power = await screen.findByRole("group", { name: "Power" });
  const cand = within(power).getByLabelText("Candidates");
  await userEvent.clear(cand);
  await userEvent.type(cand, "2");
  await userEvent.click(within(power).getByRole("button", { name: "Reset Power" }));
  await waitFor(() => expect((within(screen.getByRole("group", { name: "Power" })).getByLabelText("Candidates") as HTMLInputElement).value).toBe("3"));
  expect((within(screen.getByRole("group", { name: "Power" })).getByRole("button", { name: "Save Power" }) as HTMLButtonElement).disabled).toBe(true);
});

// add-gui 5.10: оглавление перечисляет отрисованные разделы и прокручивает к ним.
test("the section nav lists the shown sections and scrolls to one", async () => {
  show(vi.fn().mockResolvedValue(settings()));
  await screen.findByRole("region", { name: "Config files" });
  const nav = screen.getByRole("navigation", { name: "Settings sections" });
  await waitFor(() => expect(within(nav).getByRole("button", { name: "Modes" })).toBeTruthy());
  const names = within(nav)
    .getAllByRole("button")
    .map((b) => b.textContent);
  expect(names).toEqual(["Config files", "Default models", "Models", "Modes", "Permissions", "Swarm runs", "Project", "Toolchain", "Skills", "Appearance and behavior", "Data"]);
  const modes = screen.getByRole("region", { name: "Modes" });
  const scroll = vi.fn();
  modes.scrollIntoView = scroll;
  await userEvent.click(within(nav).getByRole("button", { name: "Modes" }));
  expect(scroll).toHaveBeenCalledWith({ block: "start" });
});

test("without a project the section nav has no project section", async () => {
  const backend = fakeBackend({ settings: { Load: vi.fn().mockResolvedValue(settings()) } });
  render(
    <BackendContext.Provider value={backend}>
      <SettingsScreen repo="" />
    </BackendContext.Provider>,
  );
  await screen.findByRole("region", { name: "Config files" });
  const nav = screen.getByRole("navigation", { name: "Settings sections" });
  await waitFor(() => expect(within(nav).getByRole("button", { name: "Modes" })).toBeTruthy());
  expect(within(nav).queryByRole("button", { name: "Project" })).toBeNull();
  expect(screen.queryByRole("region", { name: "Project" })).toBeNull();
});
