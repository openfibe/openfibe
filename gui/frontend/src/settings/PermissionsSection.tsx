// Разрешения и рой (спека app-settings «Разрешения и рой»): команды без вопроса
// (app.yaml), песочница прогонов роя из диалога и сохранение зондов (общий конфиг),
// команда и срок гейта проекта (конфиг репозитория).
import { useState } from "react";
import type { app } from "../api/models";
import { SandboxProblem, type Sandbox } from "./sandbox";
import { delKey, setKey, type Edit } from "./SettingsScreen";

type Save = (edits: Edit[]) => Promise<boolean>;

export function PermissionsSection({ s, sandbox, saveApp }: { s: app.Settings; sandbox: Sandbox; saveApp: Save }) {
  const list = s.App.AllowedCommands ?? [];
  const [cmd, setCmd] = useState("");
  const text = cmd.trim();
  const write = (next: string[]) => saveApp([next.length ? setKey(["allowed_commands"], next) : delKey(["allowed_commands"])]);
  const setMode = async (mode: string) => {
    if (mode === "sandbox" && !(await sandbox.prepare())) return;
    await saveApp([mode === "ask" ? delKey(["new_chat_permissions"]) : setKey(["new_chat_permissions"], mode)]);
  };
  return (
    <section aria-label="Permissions" className="settings-permissions">
      <h3>Permissions</h3>
      <label>
        New chats permission mode{" "}
        <select
          value={s.App.NewChatPermissions || "ask"}
          onChange={(e) => void setMode(e.target.value)}
        >
          <option value="ask">Ask</option>
          <option value="allow">Allow all</option>
          <option value="deny">Deny</option>
          <option value="sandbox">Sandbox</option>
        </select>
      </label>
      {s.App.NewChatPermissions === "sandbox" && !s.Config.Global.Values?.sandbox?.image && <SandboxProblem sandbox={sandbox} what="Commands in the sandbox" />}
      <p className="muted">
        Commands the orchestrator runs without asking. Compared by exact text: <code>npm test</code> does not allow <code>npm test -- --watch</code>.
      </p>
      <ul>
        {list.map((c) => (
          <li key={c}>
            <code>{c}</code>{" "}
            <button type="button" aria-label={`Remove ${c}`} onClick={() => void write(list.filter((x) => x !== c))}>
              Remove
            </button>
          </li>
        ))}
      </ul>
      <form
        className="row"
        onSubmit={(e) => {
          e.preventDefault();
          void write([...list, text]).then((ok) => ok && setCmd(""));
        }}
      >
        <label>
          Command <input value={cmd} onChange={(e) => setCmd(e.target.value)} />
        </label>
        <button type="submit" disabled={!text || list.includes(text)}>
          Allow command
        </button>
      </form>
    </section>
  );
}

export function SwarmSection({ s, sandbox, saveApp, saveGlobal }: { s: app.Settings; sandbox: Sandbox; saveApp: Save; saveGlobal: Save }) {
  const g = s.Config.Global.Values;
  // Не задан — fibe оставляет зонды (config.ShouldKeepProbes).
  const keepProbes = g?.keep_probes ?? true;
  const image = g?.sandbox?.image ?? "";
  const on = s.App.SwarmSandbox;
  const o = sandbox.options;
  const images = o?.Images ?? [];
  // Программу выбирают, только когда есть из чего: установлены обе или в конфиге не та.
  const runtime = g?.sandbox?.runtime || o?.Runtime || "";
  const runtimes = [...new Set([...(o?.Runtimes ?? []), runtime])].filter(Boolean);
  const toggle = async () => {
    if (!on && !(await sandbox.prepare())) return;
    await saveApp([on ? delKey(["swarm_sandbox"]) : setKey(["swarm_sandbox"], true)]);
  };
  return (
    <section aria-label="Swarm runs" className="settings-swarm">
      <h3>Swarm runs</h3>
      <label>
        <input type="checkbox" checked={on} onChange={() => void toggle()} /> Run chat swarm runs in a sandbox
      </label>
      <p className="muted">A disposable container without network runs the candidates' code and every gate, as fibe --sandbox does.</p>
      {on && !image && <SandboxProblem sandbox={sandbox} what="Swarm runs from chats" />}
      {o && runtimes.length > 1 && (
        <label>
          Container runtime{" "}
          <select value={runtime} onChange={(e) => void saveGlobal([setKey(["sandbox", "runtime"], e.target.value)])}>
            {runtimes.map((r) => (
              <option key={r} value={r}>
                {r === "docker" ? "Docker" : "Podman"}
                {!(o.Runtimes ?? []).includes(r) && " (not installed)"}
              </option>
            ))}
          </select>
        </label>
      )}
      {(image || images.length > 0) && (
        <label>
          Image{" "}
          <select value={image} onChange={(e) => void saveGlobal([e.target.value ? setKey(["sandbox", "image"], e.target.value) : delKey(["sandbox", "image"])])}>
            <option value="">{on ? "Not set" : "Picked when the sandbox is turned on"}</option>
            {image && !images.includes(image) && <option value={image}>{o && !o.Problem ? `${image} (not downloaded)` : image}</option>}
            {images.map((i) => (
              <option key={i} value={i}>
                {i}
              </option>
            ))}
          </select>
        </label>
      )}
      <label>
        <input type="checkbox" checked={keepProbes} onChange={() => void saveGlobal([setKey(["keep_probes"], !keepProbes)])} /> Keep passing probes as a
        second commit
      </label>
    </section>
  );
}

const whole = (v: string) => /^[1-9][0-9]*$/.test(v);

export function ProjectSection({ s, save }: { s: app.Settings; save: (edits: Edit[]) => Promise<boolean> }) {
  const d = s.Config;
  const own = d.Repo.Values;
  const orig = { cmd: own?.gate_cmd ?? "", limit: own?.gate_timeout_min ? String(own.gate_timeout_min) : "" };
  const [cmd, setCmd] = useState(orig.cmd);
  const [limit, setLimit] = useState(orig.limit);
  const bad = limit.trim() !== "" && !whole(limit.trim());
  // Что действует, если поле пусто: своё значение проекта тогда не в счёт.
  const g = d.Global.Values;
  const gate = (own?.gate_cmd ? g?.gate_cmd : d.Effective?.gate_cmd) || s.GateCheck || "";
  const minutes = (own?.gate_timeout_min ? g?.gate_timeout_min : d.Effective?.gate_timeout_min) || s.GateTimeoutMin;
  const edits: Edit[] = [];
  if (cmd.trim() !== orig.cmd) edits.push(cmd.trim() ? setKey(["gate_cmd"], cmd.trim()) : delKey(["gate_cmd"]));
  if (limit.trim() !== orig.limit) edits.push(limit.trim() ? setKey(["gate_timeout_min"], Number(limit.trim())) : delKey(["gate_timeout_min"]));
  return (
    <section aria-label="Project" className="settings-project">
      <h3>Project</h3>
      <p className="muted">Written to {d.Repo.File.Path}; fibe run in the terminal uses it too. An empty field uses the value shown in it.</p>
      <label>
        Gate command <input value={cmd} onChange={(e) => setCmd(e.target.value)} placeholder={gate} />
      </label>
      <label>
        Gate time limit, minutes <input inputMode="numeric" value={limit} onChange={(e) => setLimit(e.target.value)} placeholder={minutes ? String(minutes) : ""} />
      </label>
      {bad && <p className="error">The time limit must be a positive whole number of minutes.</p>}
      <button type="button" disabled={bad || edits.length === 0} onClick={() => void save(edits)}>
        Save project gate
      </button>
    </section>
  );
}
