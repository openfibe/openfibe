// add-gui 5.9, спека app-settings: разрешения, песочница, гейт проекта, скиллы,
// вид и поведение, данные.
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import { fakeBackend } from "../test/fakeBackend";
import { G, R, del, set, settings } from "../test/settingsFixture";
import { SettingsScreen } from "./SettingsScreen";

const APP = "/h/.config/fibe/app.yaml";

function show(over: Record<string, unknown> = {}, app: Record<string, unknown> = {}, repo = "/r") {
  const backend = fakeBackend({
    settings: {
      Load: vi.fn().mockResolvedValue(settings()),
      Skills: vi.fn().mockResolvedValue({ skills: [], shadowed: [], problems: [], unknown_allow_shell: [] }),
      Data: vi.fn().mockResolvedValue(null),
      ...over,
    },
    app: { UIState: vi.fn().mockResolvedValue(null), SetUIState: vi.fn().mockResolvedValue(undefined), ...app },
  });
  render(
    <BackendContext.Provider value={backend}>
      <SettingsScreen repo={repo} />
    </BackendContext.Provider>,
  );
  return backend;
}

const appFile = (Version: string) => ({ Path: APP, Data: null, Version });

// Сценарий «Разрешённая команда»: список ведётся по точному тексту.
test("allowed commands are added and removed by exact text", async () => {
  const saveApp = vi.fn().mockResolvedValue(undefined);
  const s = settings({ app: { AllowedCommands: ["npm test"] } });
  s.AppFile = appFile("av") as typeof s.AppFile;
  show({ Load: vi.fn().mockResolvedValue(s), SaveApp: saveApp });
  const perm = await screen.findByRole("region", { name: "Permissions" });
  expect(within(perm).getAllByRole("listitem").map((li) => li.querySelector("code")?.textContent)).toEqual(["npm test"]);
  expect(within(perm).getByText(/Compared by exact text/)).toBeTruthy();
  const input = within(perm).getByLabelText("Command");
  const add = within(perm).getByRole("button", { name: "Allow command" }) as HTMLButtonElement;
  expect(add.disabled).toBe(true);
  await userEvent.type(input, "npm test");
  expect(add.disabled).toBe(true);
  await userEvent.type(input, " -- --watch");
  await userEvent.click(add);
  expect(saveApp).toHaveBeenCalledWith("av", [set(["allowed_commands"], ["npm test", "npm test -- --watch"])]);
  await waitFor(() => expect((input as HTMLInputElement).value).toBe(""));
  await userEvent.click(within(perm).getByRole("button", { name: "Remove npm test" }));
  expect(saveApp).toHaveBeenLastCalledWith("av", [del(["allowed_commands"])]);
});

// app-settings «Режим разрешений новых диалогов» (chat-permissions).
test("the permission mode of new chats goes to app settings", async () => {
  const saveApp = vi.fn().mockResolvedValue(undefined);
  show({ Load: vi.fn().mockResolvedValue(settings({ app: { NewChatPermissions: "deny" } })), SaveApp: saveApp });
  const perm = await screen.findByRole("region", { name: "Permissions" });
  const select = within(perm).getByLabelText("New chats permission mode") as HTMLSelectElement;
  expect(select.value).toBe("deny");
  await userEvent.selectOptions(select, "ask");
  expect(saveApp).toHaveBeenLastCalledWith("", [del(["new_chat_permissions"])]);
  await userEvent.selectOptions(select, "allow");
  expect(saveApp).toHaveBeenLastCalledWith("", [set(["new_chat_permissions"], "allow")]);
});

test("removing one of several commands keeps the rest", async () => {
  const saveApp = vi.fn().mockResolvedValue(undefined);
  show({ Load: vi.fn().mockResolvedValue(settings({ app: { AllowedCommands: ["a", "b"] } })), SaveApp: saveApp });
  const perm = await screen.findByRole("region", { name: "Permissions" });
  await userEvent.click(within(perm).getByRole("button", { name: "Remove a" }));
  expect(saveApp).toHaveBeenCalledWith("", [set(["allowed_commands"], ["b"])]);
});

test("the swarm sandbox: switch, runtime, image and probes", async () => {
  const saveApp = vi.fn().mockResolvedValue(undefined);
  const save = vi.fn().mockResolvedValue(undefined);
  const s = settings({ app: { SwarmSandbox: true }, global: { Values: { keep_probes: true, sandbox: { runtime: "podman" } } } });
  show({ Load: vi.fn().mockResolvedValue(s), SaveApp: saveApp, Save: save });
  const swarm = await screen.findByRole("region", { name: "Swarm runs" });
  expect(within(swarm).getByText("Set an image: without it swarm runs from chats cannot start.")).toBeTruthy();
  expect((within(swarm).getByLabelText("Container runtime") as HTMLSelectElement).value).toBe("podman");
  await userEvent.selectOptions(within(swarm).getByLabelText("Container runtime"), "docker");
  expect(save).toHaveBeenLastCalledWith("/r", false, "gv", [set(["sandbox", "runtime"], "docker")]);
  await userEvent.type(within(swarm).getByLabelText("Image"), "golang:1.27");
  await userEvent.click(within(swarm).getByRole("button", { name: "Save image" }));
  expect(save).toHaveBeenLastCalledWith("/r", false, "gv", [set(["sandbox", "image"], "golang:1.27")]);
  await userEvent.click(within(swarm).getByLabelText("Run chat swarm runs in a sandbox"));
  expect(saveApp).toHaveBeenLastCalledWith("", [del(["swarm_sandbox"])]);
  await userEvent.click(within(swarm).getByLabelText("Keep passing probes as a second commit"));
  expect(save).toHaveBeenLastCalledWith("/r", false, "gv", [set(["keep_probes"], false)]);
});

// Ревью этапа 5: незаданный keep_probes fibe считает включённым (ShouldKeepProbes).
test("probes are kept unless the config says otherwise", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  show({ Load: vi.fn().mockResolvedValue(settings()), Save: save });
  const swarm = await screen.findByRole("region", { name: "Swarm runs" });
  const keep = within(swarm).getByLabelText("Keep passing probes as a second commit") as HTMLInputElement;
  expect(keep.checked).toBe(true);
  await userEvent.click(keep);
  expect(save).toHaveBeenLastCalledWith("/r", false, "gv", [set(["keep_probes"], false)]);
});

test("probes switched off in the config are shown off", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  show({ Load: vi.fn().mockResolvedValue(settings({ global: { Values: { keep_probes: false } } })), Save: save });
  const swarm = await screen.findByRole("region", { name: "Swarm runs" });
  const keep = within(swarm).getByLabelText("Keep passing probes as a second commit") as HTMLInputElement;
  expect(keep.checked).toBe(false);
  await userEvent.click(keep);
  expect(save).toHaveBeenLastCalledWith("/r", false, "gv", [set(["keep_probes"], true)]);
});

test("turning the sandbox on and clearing the image", async () => {
  const saveApp = vi.fn().mockResolvedValue(undefined);
  const save = vi.fn().mockResolvedValue(undefined);
  show({ Load: vi.fn().mockResolvedValue(settings({ global: { Values: { sandbox: { image: "img" } } } })), SaveApp: saveApp, Save: save });
  const swarm = await screen.findByRole("region", { name: "Swarm runs" });
  expect(within(swarm).queryByText(/Set an image/)).toBeNull();
  expect((within(swarm).getByLabelText("Container runtime") as HTMLSelectElement).value).toBe("docker");
  expect((within(swarm).getByRole("button", { name: "Save image" }) as HTMLButtonElement).disabled).toBe(true);
  await userEvent.click(within(swarm).getByLabelText("Run chat swarm runs in a sandbox"));
  expect(saveApp).toHaveBeenLastCalledWith("", [set(["swarm_sandbox"], true)]);
  await userEvent.clear(within(swarm).getByLabelText("Image"));
  await userEvent.click(within(swarm).getByRole("button", { name: "Save image" }));
  expect(save).toHaveBeenLastCalledWith("/r", false, "gv", [del(["sandbox", "image"])]);
});

// Сценарий «Команда гейта проекта»: пишется в .fibe/profiles.yaml проекта.
test("the project gate goes to the project file", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  const s = settings({ repo: { File: { Path: R, Data: null, Version: "rv" }, Values: { gate_timeout_min: 10 } }, effective: { gate_cmd: "make check" }, source: { gate_cmd: G } });
  show({ Load: vi.fn().mockResolvedValue(s), Save: save });
  const proj = await screen.findByRole("region", { name: "Project" });
  expect(within(proj).getByText(`Written to ${R}; fibe run in the terminal uses it too.`)).toBeTruthy();
  const cmd = within(proj).getByLabelText("Gate command") as HTMLInputElement;
  expect(cmd.placeholder).toBe("make check");
  const saveBtn = within(proj).getByRole("button", { name: "Save project gate" }) as HTMLButtonElement;
  expect(saveBtn.disabled).toBe(true);
  await userEvent.type(cmd, "go test ./...");
  const limit = within(proj).getByLabelText("Gate time limit, minutes");
  await userEvent.clear(limit);
  await userEvent.click(saveBtn);
  expect(save).toHaveBeenCalledWith("/r", true, "rv", [set(["gate_cmd"], "go test ./..."), del(["gate_timeout_min"])]);
});

test("a wrong gate time limit is refused", async () => {
  show();
  const proj = await screen.findByRole("region", { name: "Project" });
  await userEvent.type(within(proj).getByLabelText("Gate time limit, minutes"), "0");
  expect(within(proj).getByText("The time limit must be a positive whole number of minutes.")).toBeTruthy();
  expect((within(proj).getByRole("button", { name: "Save project gate" }) as HTMLButtonElement).disabled).toBe(true);
  await userEvent.clear(within(proj).getByLabelText("Gate time limit, minutes"));
  await userEvent.type(within(proj).getByLabelText("Gate time limit, minutes"), "15");
  expect((within(proj).getByRole("button", { name: "Save project gate" }) as HTMLButtonElement).disabled).toBe(false);
});

test("without a project there is no project section and no project data", async () => {
  const data = vi.fn().mockResolvedValue({ Sessions: { Path: "/d/sessions.db", Bytes: 2048 }, Snapshots: { Path: "/d/snapshots", Bytes: 0 }, Journal: { Path: "/d/journal.db", Bytes: 0 }, Project: { Chats: 0, SnapshotBytes: 0 } });
  show({ Data: data }, {}, "");
  await screen.findByRole("region", { name: "Permissions" });
  expect(screen.queryByRole("region", { name: "Project" })).toBeNull();
  const box = await screen.findByRole("region", { name: "Data" });
  expect(within(box).queryByRole("button", { name: /Delete this project/ })).toBeNull();
  expect(data).toHaveBeenCalledWith("");
});

const catalog = {
  skills: [
    { name: "deploy", description: "ships it", root: "global", dir: "/h/.claude/skills/deploy", shell_cmds: 2, shell_commands: ["git status -s", "make dist"], shell_allowed: false },
    { name: "lint", description: "", root: "claude", dir: "/r/.claude/skills/lint", shell_cmds: 1, shell_commands: ["npm run lint"], shell_allowed: false },
    { name: "notes", description: "plain", root: "global", dir: "/h/.claude/skills/notes", shell_cmds: 0, shell_allowed: false },
    { name: "ship", description: "", root: "global", dir: "/h/.claude/skills/ship", shell_cmds: 1, shell_commands: ["make"], shell_allowed: true },
  ],
  shadowed: [{ name: "lint", dir: "/r/.agents/skills/lint", by: "/r/.claude/skills/lint" }],
  problems: [{ name: "broken", dir: "/r/.claude/skills/broken", error: "SKILL.md: no front matter" }],
  unknown_allow_shell: ["gone"],
};

// Сценарий «Скилл репозитория»: шелл-вставки разрешаются только глобальному
// скиллу и только с показом команд.
test("skills: sources, warnings, and shell inserts only for global skills", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  const skills = vi.fn().mockResolvedValue(catalog);
  show({ Load: vi.fn().mockResolvedValue(settings({ global: { Values: { skills: { allow_shell: ["ship", "gone"] } } } })), Skills: skills, Save: save });
  const box = await screen.findByRole("region", { name: "Skills" });
  const lint = await within(box).findByRole("listitem", { name: "lint" });
  expect(within(lint).getByText("Project skill · /r/.claude/skills/lint")).toBeTruthy();
  expect(within(lint).getByText("Shell inserts stay disabled: only global skills may run them.")).toBeTruthy();
  expect(within(lint).queryByRole("button", { name: /Allow shell/ })).toBeNull();
  expect(within(box).getByText("/r/.agents/skills/lint is hidden by /r/.claude/skills/lint")).toBeTruthy();
  expect(within(box).getByText("/r/.claude/skills/broken: SKILL.md: no front matter")).toBeTruthy();
  expect(within(box).getByText("allow_shell names gone, but no global skill has that name.")).toBeTruthy();
  const notes = within(box).getByRole("listitem", { name: "notes" });
  expect(within(notes).queryByRole("button")).toBeNull();
  const deploy = within(box).getByRole("listitem", { name: "deploy" });
  expect(within(deploy).getByText("Global skill · /h/.claude/skills/deploy")).toBeTruthy();
  expect(within(deploy).queryByText("make dist")).toBeNull();
  await userEvent.click(within(deploy).getByRole("button", { name: "Allow shell inserts…" }));
  expect(within(deploy).getByText("make dist")).toBeTruthy();
  expect(within(deploy).getByText("git status -s")).toBeTruthy();
  await userEvent.click(within(deploy).getByRole("button", { name: "Cancel" }));
  expect(within(deploy).queryByText("make dist")).toBeNull();
  await userEvent.click(within(deploy).getByRole("button", { name: "Allow shell inserts…" }));
  await userEvent.click(within(deploy).getByRole("button", { name: "Allow these commands" }));
  expect(save).toHaveBeenLastCalledWith("/r", false, "gv", [set(["skills", "allow_shell"], ["ship", "gone", "deploy"])]);
  await waitFor(() => expect(skills).toHaveBeenCalledTimes(2));
  const ship = within(box).getByRole("listitem", { name: "ship" });
  expect(within(ship).getByText("Shell inserts run: make")).toBeTruthy();
  await userEvent.click(within(ship).getByRole("button", { name: "Disallow shell inserts" }));
  expect(save).toHaveBeenLastCalledWith("/r", false, "gv", [set(["skills", "allow_shell"], ["gone"])]);
});

test("disallowing the last allowed skill removes the key", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  const one = { ...catalog, skills: [catalog.skills[3]], shadowed: [], problems: [], unknown_allow_shell: [] };
  show({ Load: vi.fn().mockResolvedValue(settings({ global: { Values: { skills: { allow_shell: ["ship"] } } } })), Skills: vi.fn().mockResolvedValue(one), Save: save });
  const ship = await screen.findByRole("listitem", { name: "ship" });
  await userEvent.click(within(ship).getByRole("button", { name: "Disallow shell inserts" }));
  expect(save).toHaveBeenCalledWith("/r", false, "gv", [del(["skills", "allow_shell"])]);
});

test("a skills error is shown", async () => {
  show({ Skills: vi.fn().mockRejectedValue(new Error("list skills: boom")) });
  const box = await screen.findByRole("region", { name: "Skills" });
  expect(await within(box).findByText("list skills: boom")).toBeTruthy();
});

test("appearance preferences are saved to the window state", async () => {
  const setUI = vi.fn().mockResolvedValue(undefined);
  show({}, { SetUIState: setUI, UIState: vi.fn(async (k: string) => ({ theme: "dark", font_size: 15, send_key: "mod-enter", notifications: false })[k] ?? null) });
  const box = await screen.findByRole("region", { name: "Appearance and behavior" });
  await waitFor(() => expect((within(box).getByLabelText("Theme") as HTMLSelectElement).value).toBe("dark"));
  expect((within(box).getByLabelText("Font size") as HTMLSelectElement).value).toBe("15");
  expect((within(box).getByLabelText("Send with") as HTMLSelectElement).value).toBe("mod-enter");
  expect((within(box).getByLabelText("Notifications") as HTMLInputElement).checked).toBe(false);
  await userEvent.selectOptions(within(box).getByLabelText("Theme"), "light");
  expect(setUI).toHaveBeenLastCalledWith("theme", "light");
  await userEvent.selectOptions(within(box).getByLabelText("Font size"), "18");
  expect(setUI).toHaveBeenLastCalledWith("font_size", 18);
  await userEvent.selectOptions(within(box).getByLabelText("Send with"), "enter");
  expect(setUI).toHaveBeenLastCalledWith("send_key", "enter");
  await userEvent.click(within(box).getByLabelText("Notifications"));
  expect(setUI).toHaveBeenLastCalledWith("notifications", true);
  expect(within(box).getByText(/never asks for or stores credentials/)).toBeTruthy();
});

// Сценарий «Внешний редактор не найден».
test("a missing editor is named on save and not saved", async () => {
  const setUI = vi.fn().mockResolvedValue(undefined);
  const check = vi.fn().mockRejectedValueOnce(new Error('editor "nope" not found')).mockResolvedValue(undefined);
  show({ CheckEditor: check }, { SetUIState: setUI });
  const box = await screen.findByRole("region", { name: "Appearance and behavior" });
  const input = within(box).getByLabelText("External editor");
  await userEvent.type(input, "nope");
  await userEvent.click(within(box).getByRole("button", { name: "Save editor" }));
  expect(check).toHaveBeenCalledWith("nope");
  expect(await within(box).findByText('editor "nope" not found')).toBeTruthy();
  expect(setUI).not.toHaveBeenCalledWith("editor", "nope");
  await userEvent.clear(input);
  await userEvent.type(input, "code");
  await userEvent.click(within(box).getByRole("button", { name: "Save editor" }));
  await waitFor(() => expect(setUI).toHaveBeenCalledWith("editor", "code"));
  expect(within(box).queryByText('editor "nope" not found')).toBeNull();
  expect(within(box).getByText("Saved.")).toBeTruthy();
});

test("the mode of new chats and the snapshot period go to app settings", async () => {
  const saveApp = vi.fn().mockResolvedValue(undefined);
  show({ Load: vi.fn().mockResolvedValue(settings({ app: { NewChatMode: "plan", SnapshotDays: 45 } })), SaveApp: saveApp });
  const box = await screen.findByRole("region", { name: "Appearance and behavior" });
  expect((within(box).getByLabelText("New chats start in") as HTMLSelectElement).value).toBe("plan");
  await userEvent.selectOptions(within(box).getByLabelText("New chats start in"), "build");
  expect(saveApp).toHaveBeenLastCalledWith("", [del(["new_chat_mode"])]);
  await userEvent.selectOptions(within(box).getByLabelText("New chats start in"), "plan");
  expect(saveApp).toHaveBeenLastCalledWith("", [set(["new_chat_mode"], "plan")]);
  const days = within(box).getByLabelText("Keep snapshots, days") as HTMLInputElement;
  expect(days.value).toBe("45");
  const keep = within(box).getByRole("button", { name: "Save snapshot period" }) as HTMLButtonElement;
  expect(keep.disabled).toBe(true);
  await userEvent.clear(days);
  await userEvent.type(days, "29");
  expect(within(box).getByText("From 30 to 36500 days.")).toBeTruthy();
  expect(keep.disabled).toBe(true);
  await userEvent.clear(days);
  await userEvent.type(days, "36501");
  expect(within(box).getByText("From 30 to 36500 days.")).toBeTruthy();
  expect(keep.disabled).toBe(true);
  await userEvent.clear(days);
  await userEvent.type(days, "36500");
  await userEvent.click(keep);
  expect(saveApp).toHaveBeenLastCalledWith("", [set(["snapshot_days"], 36500)]);
  await userEvent.clear(days);
  await userEvent.type(days, "30");
  await userEvent.click(keep);
  expect(saveApp).toHaveBeenLastCalledWith("", [del(["snapshot_days"])]);
  await userEvent.clear(days);
  await userEvent.type(days, "90");
  await userEvent.click(keep);
  expect(saveApp).toHaveBeenLastCalledWith("", [set(["snapshot_days"], 90)]);
});

const dataInfo = {
  Sessions: { Path: "/d/sessions.db", Bytes: 2048 },
  Snapshots: { Path: "/d/snapshots", Bytes: 5 * 1024 * 1024 },
  Journal: { Path: "/d/journal.db", Bytes: 512 },
  Project: { Chats: 3, SnapshotBytes: 1536 },
};

// Сценарий «Удаление данных проекта».
test("data: places and sizes; the project's chats and snapshots are deleted after confirmation", async () => {
  const data = vi.fn().mockResolvedValueOnce(dataInfo).mockResolvedValue({ ...dataInfo, Project: { Chats: 0, SnapshotBytes: 0 } });
  const remove = vi.fn().mockResolvedValue(undefined);
  show({ Data: data, DeleteProjectData: remove });
  const box = await screen.findByRole("region", { name: "Data" });
  expect(await within(box).findByText("/d/sessions.db")).toBeTruthy();
  expect(within(box).getByText("2.0 KB")).toBeTruthy();
  expect(within(box).getByText("5.0 MB")).toBeTruthy();
  expect(within(box).getByText("512 B")).toBeTruthy();
  expect(within(box).getByText("This project: 3 chats, 1.5 KB of snapshots.")).toBeTruthy();
  await userEvent.click(within(box).getByRole("button", { name: "Delete this project's chats and snapshots…" }));
  expect(within(box).getByText("Delete 3 chats of /r and their snapshots? The project's files, .fibe/runs and the fibe journal stay.")).toBeTruthy();
  await userEvent.click(within(box).getByRole("button", { name: "Keep" }));
  expect(remove).not.toHaveBeenCalled();
  await userEvent.click(within(box).getByRole("button", { name: "Delete this project's chats and snapshots…" }));
  await userEvent.click(within(box).getByRole("button", { name: "Delete chats and snapshots" }));
  expect(remove).toHaveBeenCalledWith("/r");
  expect(await within(box).findByText("This project: 0 chats, 0 B of snapshots.")).toBeTruthy();
  expect((within(box).getByRole("button", { name: "Delete this project's chats and snapshots…" }) as HTMLButtonElement).disabled).toBe(true);
});

test("a failed delete is shown", async () => {
  const remove = vi.fn().mockRejectedValue(new Error("delete project data: busy"));
  show({ Data: vi.fn().mockResolvedValue(dataInfo), DeleteProjectData: remove });
  const box = await screen.findByRole("region", { name: "Data" });
  await userEvent.click(await within(box).findByRole("button", { name: "Delete this project's chats and snapshots…" }));
  await userEvent.click(within(box).getByRole("button", { name: "Delete chats and snapshots" }));
  expect(await within(box).findByText("delete project data: busy")).toBeTruthy();
});

test("one chat is named in the singular", async () => {
  show({ Data: vi.fn().mockResolvedValue({ ...dataInfo, Project: { Chats: 1, SnapshotBytes: 0 } }) });
  const box = await screen.findByRole("region", { name: "Data" });
  expect(await within(box).findByText("This project: 1 chat, 0 B of snapshots.")).toBeTruthy();
});

test("without the sandbox switch a missing image is not a warning", async () => {
  show();
  const swarm = await screen.findByRole("region", { name: "Swarm runs" });
  expect(within(swarm).queryByText(/Set an image/)).toBeNull();
});

test("clearing the project gate command removes it", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  show({ Load: vi.fn().mockResolvedValue(settings({ repo: { File: { Path: R, Data: null, Version: "rv" }, Values: { gate_cmd: "make" } } })), Save: save });
  const proj = await screen.findByRole("region", { name: "Project" });
  await userEvent.clear(within(proj).getByLabelText("Gate command"));
  await userEvent.click(within(proj).getByRole("button", { name: "Save project gate" }));
  expect(save).toHaveBeenCalledWith("/r", true, "rv", [del(["gate_cmd"])]);
});

test("a project skill without inserts has no shell note; allowing closes the list of commands", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  const plain = { name: "readme", description: "", root: "agents", dir: "/r/.agents/skills/readme", shell_cmds: 0, shell_allowed: false };
  const cat = { ...catalog, skills: [...catalog.skills, plain] };
  show({ Skills: vi.fn().mockResolvedValue(cat), Save: save });
  const readme = await screen.findByRole("listitem", { name: "readme" });
  expect(within(readme).queryByText(/Shell inserts/)).toBeNull();
  const deploy = screen.getByRole("listitem", { name: "deploy" });
  await userEvent.click(within(deploy).getByRole("button", { name: "Allow shell inserts…" }));
  expect(within(deploy).queryByRole("button", { name: "Allow shell inserts…" })).toBeNull();
  await userEvent.click(within(deploy).getByRole("button", { name: "Allow these commands" }));
  await waitFor(() => expect(within(deploy).queryByRole("button", { name: "Allow these commands" })).toBeNull());
});

test("a failed reload of the skills is shown and cleared by the next good one", async () => {
  const skills = vi.fn().mockResolvedValueOnce(catalog).mockRejectedValueOnce(new Error("list skills: boom")).mockResolvedValue(catalog);
  show({ Skills: skills, Save: vi.fn().mockResolvedValue(undefined) });
  const allow = async () => {
    const deploy = await screen.findByRole("listitem", { name: "deploy" });
    await userEvent.click(within(deploy).getByRole("button", { name: "Allow shell inserts…" }));
    await userEvent.click(within(deploy).getByRole("button", { name: "Allow these commands" }));
  };
  await allow();
  expect(await screen.findByText("list skills: boom")).toBeTruthy();
  expect(screen.getByRole("listitem", { name: "deploy" })).toBeTruthy();
  await allow();
  await waitFor(() => expect(screen.queryByText("list skills: boom")).toBeNull());
});

test("a fractional snapshot period is refused", async () => {
  show();
  const box = await screen.findByRole("region", { name: "Appearance and behavior" });
  const days = within(box).getByLabelText("Keep snapshots, days");
  await userEvent.clear(days);
  await userEvent.type(days, "30.5");
  expect(within(box).getByText("From 30 to 36500 days.")).toBeTruthy();
});
