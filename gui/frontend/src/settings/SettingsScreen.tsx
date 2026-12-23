// Экран настроек (add-gui 5.8, спека app-settings): файлы конфига, модели по
// умолчанию, профили с проверкой и режимы. Каждая запись идёт в ядро с версией
// показанного файла; после любой записи экран перечитывает конфиг — так видно и
// чужое изменение, и отказ ядра.
import { useCallback, useEffect, useRef, useState, type RefObject } from "react";
import { useBackend } from "../api/backend";
import type { app, config } from "../api/models";
import { OpenSpecInstallation } from "../components/Carry";
import { BehaviorSection, DataSection } from "./BehaviorSection";
import { ModesSection } from "./ModesSection";
import { PermissionsSection, ProjectSection, SwarmSection } from "./PermissionsSection";
import { useSandbox } from "./sandbox";
import { SkillsSection } from "./SkillsSection";
import { ToolchainSection } from "./ToolchainSection";
import { ProfilesSection } from "./ProfilesSection";

// Edit — правка ключа конфига (config.Edit).
export type Edit = { Key: string[]; Value: unknown; Delete: boolean };
export const setKey = (Key: string[], Value: unknown): Edit => ({ Key, Value, Delete: false });
export const delKey = (Key: string[]): Edit => ({ Key, Value: null, Delete: true });

// Run выполняет запись и перечитывает экран; false — ядро отказало.
export type Run = (op: () => Promise<unknown>) => Promise<boolean>;

export const errText = (err: unknown) => (err instanceof Error ? err.message : String(err));

export type Profiles = Record<string, config.Profile | undefined>;

// names — имена профилей полосы lane (все при lane ""), по алфавиту. Полоса задаёт
// роль роя, а профиль API ведёт только диалог (chat-any-model): в роли его нет.
export function names(profiles: Profiles, lane: "" | "free" | "paid" = ""): string[] {
  return Object.keys(profiles)
    .filter((n) => !lane || (profiles[n]?.lane === lane && profiles[n]?.kind !== "api"))
    .sort();
}

// label — имя профиля с пометкой платного.
export const label = (profiles: Profiles, name: string) => (profiles[name]?.lane === "paid" ? `${name} (paid)` : name);

// onEnvironment открывает экран проверки окружения: в заголовке окна входа в него нет.
export function SettingsScreen({ repo, session, onEnvironment }: { repo: string; session?: {ID: string; Title: string; Repo: string}; onEnvironment?: () => void }) {
  const backend = useBackend();
  const [s, setS] = useState<app.Settings | null>(null);
  const [error, setError] = useState("");
  const seq = useRef(0);
  const body = useRef<HTMLDivElement>(null);

  const reload = useCallback(async () => {
    const at = ++seq.current;
    try {
      const next = await backend.settings.Load(repo);
      if (at === seq.current) setS(next);
    } catch (err) {
      if (at === seq.current) setError(errText(err));
    }
  }, [backend, repo]);

  useEffect(() => {
    setS(null);
    setError("");
    void reload();
  }, [reload]);

  const run: Run = async (op) => {
    setError("");
    let ok = true;
    try {
      await op();
    } catch (err) {
      setError(errText(err));
      ok = false;
    }
    await reload();
    return ok;
  };

  const save = (repoLayer: boolean, base: string, edits: Edit[]) => run(() => backend.settings.Save(repo, repoLayer, base, edits as config.Edit[]));
  const saveGlobal = (edits: Edit[]) => save(false, s?.Config.Global.File.Version ?? "", edits);
  const sandbox = useSandbox(repo, s, saveGlobal);

  const envButton = onEnvironment && (
    <p>
      <button type="button" onClick={onEnvironment}>
        Check environment
      </button>
    </p>
  );
  if (!s)
    return (
      <section aria-label="Settings">
        {error ? <p role="alert">{error}</p> : "Reading the settings…"}
        {envButton}
      </section>
    );
  const d = s.Config;
  const cfg = d.Effective;
  // Без проекта путь пуст и не совпадёт ни с одним источником: Source не бывает пустым.
  const repoPath = d.Repo.File.Path;
  // Слой, где задан ключ: файл репозитория или общий.
  const layer = (key: string) => {
    const inRepo = d.Source?.[key] === repoPath;
    return { repoLayer: inRepo, base: inRepo ? d.Repo.File.Version : d.Global.File.Version };
  };
  const saveApp = (edits: Edit[]) => run(() => backend.settings.SaveApp(s.AppFile.Version, edits as config.Edit[]));

  return (
    <section aria-label="Settings" className="settings">
      <SectionNav root={body} />
      <div className="settings-body" ref={body}>
        <h2>Settings</h2>
        {envButton}
        {error && <p role="alert">{error}</p>}
        <Files s={s} repo={repo} onReload={() => void run(async () => {})} />
        {cfg ? (
          <>
            <Defaults s={s} cfg={cfg} repoPath={repoPath} saveGlobal={saveGlobal} run={run} />
            <ProfilesSection
              profiles={cfg.profiles ?? {}}
              defaults={{ local: cfg.default_local ?? "", paid: cfg.default_paid ?? "" }}
              source={d.Source ?? {}}
              uses={s.Uses ?? {}}
              repo={repo}
              layer={layer}
              save={save}
              run={run}
            />
            <ModesSection repo={repo} efforts={d.Efforts} modes={d.Modes ?? []} profiles={cfg.profiles ?? {}} set={d.Global.Set ?? []} version={d.Global.File.Version} saveGlobal={saveGlobal} />
            <PermissionsSection s={s} sandbox={sandbox} saveApp={saveApp} />
            {/* Ключи с версией файла: после записи черновики берут прочитанные значения. */}
            <SwarmSection key={`swarm-${d.Global.File.Version}`} s={s} sandbox={sandbox} saveApp={saveApp} saveGlobal={saveGlobal} />
            {repo && <ProjectSection key={`project-${d.Repo.File.Version}`} s={s} save={(edits) => save(true, d.Repo.File.Version, edits)} />}
            {repo && <ToolchainSection key={`toolchain-${d.Repo.File.Version}`} s={s} save={(edits) => save(true, d.Repo.File.Version, edits)} />}
            <SkillsSection s={s} repo={repo} saveGlobal={saveGlobal} />
          </>
        ) : (
          <p>Fix the file and press Reload.</p>
        )}
        <BehaviorSection key={`app-${s.AppFile.Version}`} s={s} saveApp={saveApp} />
        {s.Remote && <RemoteSection key={session?.ID} status={s.Remote} session={session?.Repo === repo ? session : undefined} run={run} />}
        <OpenSpecInstallation />
        <DataSection repo={repo} />
      </div>
    </section>
  );
}

// SectionNav — оглавление экрана: щелчок прокручивает к разделу. Список берётся
// из отрисованных разделов, так что пропавший раздел (нет проекта) не показан.
function SectionNav({ root }: { root: RefObject<HTMLDivElement | null> }) {
  const [labels, setLabels] = useState<string[]>([]);
  useEffect(() => {
    const found = Array.from(root.current?.querySelectorAll(":scope > section[aria-label]") ?? []).map((el) => el.getAttribute("aria-label") ?? "");
    setLabels((was) => (was.join("\n") === found.join("\n") ? was : found));
  });
  return (
    <nav aria-label="Settings sections" className="settings-nav">
      {labels.map((l) => (
        <button
          key={l}
          type="button"
          onClick={() =>
            Array.from(root.current?.querySelectorAll(":scope > section[aria-label]") ?? [])
              .find((el) => el.getAttribute("aria-label") === l)
              ?.scrollIntoView({ block: "start" })
          }
        >
          {l}
        </button>
      ))}
    </nav>
  );
}

function Files({ s, repo, onReload }: { s: app.Settings; repo: string; onReload: () => void }) {
  const d = s.Config;
  const rows: { name: string; layer: config.LayerInfo }[] = [{ name: "Global", layer: d.Global }];
  if (repo) rows.push({ name: "Project", layer: d.Repo });
  const layerErrors = rows.map((r) => r.layer.Error);
  return (
    <section aria-label="Config files" className="settings-files">
      <h3>Config files</h3>
      <dl>
        {rows.map(({ name, layer }) => (
          <div key={name}>
            <dt>{name}</dt>
            <dd>
              <code>{layer.File.Path}</code>
              {!layer.Error && !layer.File.Version && <span className="muted"> not created</span>}
              {layer.Error && <p className="error">{layer.Error}</p>}
            </dd>
          </div>
        ))}
        <div>
          <dt>App</dt>
          <dd>
            <code>{s.AppFile.Path}</code>
            {s.AppError && <p className="error">{s.AppError}</p>}
          </dd>
        </div>
      </dl>
      {d.Error && !layerErrors.includes(d.Error) && <p className="error">{d.Error}</p>}
      <p className="muted">Models, modes and defaults are written to the global file and apply in fibe too, from the next turn and the next run.</p>
      <button type="button" onClick={onReload}>
        Reload
      </button>
    </section>
  );
}

function Defaults({
  s,
  cfg,
  repoPath,
  saveGlobal,
  run,
}: {
  s: app.Settings;
  cfg: config.Config;
  repoPath: string;
  saveGlobal: (edits: Edit[]) => Promise<boolean>;
  run: Run;
}) {
  const backend = useBackend();
  const d = s.Config;
  const profiles = cfg.profiles ?? {};
  const global = d.Global.Values;
  const pick = (key: "default_local" | "default_paid", title: string, lane: "free" | "paid") => {
    const value = global?.[key] ?? "";
    const options = names(profiles, lane);
    const overridden = d.Source?.[key] === repoPath;
    return (
      <div className="field">
        <label>
          {title}{" "}
          <select value={value} onChange={(e) => void saveGlobal([setKey([key], e.target.value)])}>
            {(!value || !options.includes(value)) && <option value={value}>{value ? `${value} (missing)` : "Not set"}</option>}
            {options.map((n) => (
              <option key={n} value={n}>
                {label(profiles, n)}
              </option>
            ))}
          </select>
        </label>
        {overridden && (
          <p className="muted">
            This project sets {cfg[key]} in {repoPath}; that value applies here.
          </p>
        )}
      </div>
    );
  };
  const orch = s.App.Orchestrator;
  const all = names(profiles);
  return (
    <section aria-label="Default models" className="settings-defaults">
      <h3>Default models</h3>
      {pick("default_local", "Default local model", "free")}
      {pick("default_paid", "Default paid model", "paid")}
      <div className="field">
        <label>
          Orchestrator for new chats{" "}
          <select
            value={orch}
            onChange={(e) => {
              const v = e.target.value;
              void run(() => backend.settings.SaveApp(s.AppFile.Version, [v ? setKey(["orchestrator"], v) : delKey(["orchestrator"])] as config.Edit[]));
            }}
          >
            <option value="">Default local model ({cfg.default_local || "none"})</option>
            {orch && !all.includes(orch) && <option value={orch}>{orch} (missing)</option>}
            {all.map((n) => (
              <option key={n} value={n}>
                {label(profiles, n)}
              </option>
            ))}
          </select>
        </label>
        <p className="muted">Written to {s.AppFile.Path}</p>
      </div>
    </section>
  );
}

export function RemoteSection({ status, session, run }: {
  status: NonNullable<app.Settings["Remote"]>;
  session?: { ID: string; Title: string };
  run: Run;
}) {
  const { settings } = useBackend();
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState(false);
  const [paired, setPaired] = useState(false);
  const [restart, setRestart] = useState(false);
  async function submit(action: string, value = "") {
    setBusy(true);
    setPaired(false);
    try {
      if (await run(() => settings.RemoteMCP(action, action === "pair" ? session?.ID ?? "" : "", value))) {
        setCode("");
        setPaired(action === "pair");
        setRestart(action === "trust" || action === "untrust" || action === "enable");
      }
    } finally {
      setBusy(false);
    }
  }
  return (
    <section aria-label="Codex Remote">
      <h3>Codex Remote</h3>
      {status.Listening ? (
        <p>{status.Verified
          ? "On · Automatic connection verified"
          : status.Automatic
            ? "On · Waiting for a recognized Codex client. Continue an OpenFibe chat in Codex to connect automatically."
            : "Listening locally · use manual pairing for this Codex installation."}</p>
      ) : <p>{status.Enabled ? "Disconnected" : "Off"}</p>}
      {status.Problem && <p role="alert">{status.Problem}</p>}
      {status.Repair && <button disabled={busy} onClick={() => submit("disable")}>Reset local access and keep Codex settings</button>}
      {status.Enabled ? (
        <>
          <p className="muted">Keep OpenFibe running. Each chat uses its own workspace and permissions.</p>
          {status.Listening && !status.Problem && (
            <div>
              <h4>Codex approval</h4>
              <p>{status.Trusted
                ? "Codex trusts the OpenFibe tool. OpenFibe still checks permissions and asks for approval when needed."
                : "Codex can ask before each call. Trust only the OpenFibe tool to skip that extra prompt for all connected chats. OpenFibe permissions still apply."}</p>
              <button disabled={busy} onClick={() => submit(status.Trusted ? "untrust" : "trust", status.Version)}>
                {status.Trusted ? "Revoke Codex trust" : "Trust OpenFibe in Codex"}
              </button>
              {restart && <p role="status">Restart the Codex client to load the new settings.</p>}
            </div>
          )}
          <button disabled={busy} onClick={() => submit("disable")}>Disconnect and revoke all access</button>
        </>
      ) : (
        <>
          <p>Enable access for OpenFibe chats by registering a local MCP server in Codex.</p>
          <button disabled={busy || status.Registered || status.Repair} onClick={() => submit("enable", status.Version)}>Enable local MCP</button>
        </>
      )}
      {status.Listening && (
        <details>
          <summary>Manual pairing</summary>
          {session ? (
            <>
              <p>Only if automatic connection is unavailable, ask the original Codex chat to call OpenFibe with action pair. Enter the code here within five minutes.</p>
              <label>Pairing code <input value={code} autoComplete="off" onChange={(e) => setCode(e.target.value.trim().toUpperCase())} /></label>
              <button disabled={busy || !code} onClick={() => submit("pair", code)}>Pair with {session.Title || session.ID}</button>
              {paired && <p role="status">Client paired</p>}
            </>
          ) : <p>Open the original chat to pair a client.</p>}
        </details>
      )}
      <details>
        <summary>Connection details</summary>
        <p>{status.Registered ? "Codex entry present" : "No confirmed Codex entry"} · {status.Paired} manual pairings</p>
        <pre>{status.Preview}</pre>
      </details>
    </section>
  );
}
