// Разрешения и рой (спека app-settings «Разрешения и рой»): команды без вопроса
// (app.yaml), песочница прогонов роя из диалога и сохранение зондов (общий конфиг),
// команда и срок гейта проекта (конфиг репозитория).
import { useState } from "react";
import type { app } from "../api/models";
import { delKey, setKey, type Edit } from "./SettingsScreen";

type Save = (edits: Edit[]) => Promise<boolean>;

export function PermissionsSection({ s, saveApp }: { s: app.Settings; saveApp: Save }) {
  const list = s.App.AllowedCommands ?? [];
  const [cmd, setCmd] = useState("");
  const text = cmd.trim();
  const write = (next: string[]) => saveApp([next.length ? setKey(["allowed_commands"], next) : delKey(["allowed_commands"])]);
  return (
    <section aria-label="Permissions" className="settings-permissions">
      <h3>Permissions</h3>
      <label>
        New chats permission mode{" "}
        <select
          value={s.App.NewChatPermissions || "ask"}
          onChange={(e) => void saveApp([e.target.value === "ask" ? delKey(["new_chat_permissions"]) : setKey(["new_chat_permissions"], e.target.value)])}
        >
          <option value="ask">Ask</option>
          <option value="allow">Allow all</option>
          <option value="deny">Deny</option>
          <option value="sandbox">Sandbox</option>
        </select>
      </label>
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

export function SwarmSection({ s, saveApp, saveGlobal }: { s: app.Settings; saveApp: Save; saveGlobal: Save }) {
  const g = s.Config.Global.Values;
  // Не задан — fibe оставляет зонды (config.ShouldKeepProbes).
  const keepProbes = g?.keep_probes ?? true;
  const image = g?.sandbox?.image ?? "";
  const [draft, setDraft] = useState(image);
  const on = s.App.SwarmSandbox;
  return (
    <section aria-label="Swarm runs" className="settings-swarm">
      <h3>Swarm runs</h3>
      <label>
        <input type="checkbox" checked={on} onChange={() => void saveApp([on ? delKey(["swarm_sandbox"]) : setKey(["swarm_sandbox"], true)])} /> Run chat swarm runs in
        a sandbox
      </label>
      <p className="muted">A disposable container without network runs the candidates' code and every gate, as fibe --sandbox does.</p>
      {on && !image && <p className="warning">Set an image: without it swarm runs from chats cannot start.</p>}
      <label>
        Container runtime{" "}
        <select value={g?.sandbox?.runtime || "docker"} onChange={(e) => void saveGlobal([setKey(["sandbox", "runtime"], e.target.value)])}>
          <option value="docker">Docker</option>
          <option value="podman">Podman</option>
        </select>
      </label>
      <div className="row">
        <label>
          Image <input value={draft} onChange={(e) => setDraft(e.target.value)} placeholder="golang:1.27" />
        </label>
        <button
          type="button"
          disabled={draft.trim() === image}
          onClick={() => void saveGlobal([draft.trim() ? setKey(["sandbox", "image"], draft.trim()) : delKey(["sandbox", "image"])])}
        >
          Save image
        </button>
      </div>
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
  const edits: Edit[] = [];
  if (cmd.trim() !== orig.cmd) edits.push(cmd.trim() ? setKey(["gate_cmd"], cmd.trim()) : delKey(["gate_cmd"]));
  if (limit.trim() !== orig.limit) edits.push(limit.trim() ? setKey(["gate_timeout_min"], Number(limit.trim())) : delKey(["gate_timeout_min"]));
  return (
    <section aria-label="Project" className="settings-project">
      <h3>Project</h3>
      <p className="muted">Written to {d.Repo.File.Path}; fibe run in the terminal uses it too.</p>
      <label>
        Gate command <input value={cmd} onChange={(e) => setCmd(e.target.value)} placeholder={d.Effective?.gate_cmd ?? ""} />
      </label>
      <label>
        Gate time limit, minutes <input inputMode="numeric" value={limit} onChange={(e) => setLimit(e.target.value)} />
      </label>
      {bad && <p className="error">The time limit must be a positive whole number of minutes.</p>}
      <button type="button" disabled={bad || edits.length === 0} onClick={() => void save(edits)}>
        Save project gate
      </button>
    </section>
  );
}
