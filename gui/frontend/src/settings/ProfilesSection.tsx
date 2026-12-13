// Профили моделей (спека app-settings «Модели»): список с пометкой платных,
// проверка без платного вызова, удаление с отказом для занятого, форма профиля.
import { useState } from "react";
import { useBackend } from "../api/backend";
import type { config } from "../api/models";
import { delKey, errText, setKey, type Edit, type Profiles, type Run } from "./SettingsScreen";
import { APIProfileForm } from "./APIProfileForm";

type Layer = (key: string) => { repoLayer: boolean; base: string };

const KIND: Record<string, string> = { local_stand: "local", claude_sub: "Claude", cli_template: "program", api: "API" };

// summary — строка профиля: вид, семейство, модель, адрес.
function summary(p: config.Profile): string {
  return [KIND[p.kind] ?? p.kind, p.family, p.model, p.base_url].filter(Boolean).join(" · ");
}

export function ProfilesSection({
  profiles,
  source,
  uses,
  repo,
  layer,
  save,
  run,
}: {
  profiles: Profiles;
  source: Record<string, string | undefined>;
  uses: Record<string, string[] | null | undefined>;
  repo: string;
  layer: Layer;
  save: (repoLayer: boolean, base: string, edits: Edit[]) => Promise<boolean>;
  run: Run;
}) {
  const backend = useBackend();
  // form — открытая форма: новый профиль вида kind или правка профиля name.
  const [form, setForm] = useState<{ kind: "local_stand" | "claude_sub" | "api" } | { name: string } | null>(null);
  const [checks, setChecks] = useState<Record<string, string>>({});
  const [confirm, setConfirm] = useState("");

  const check = async (name: string) => {
    setChecks((c) => ({ ...c, [name]: "Checking…" }));
    let text: string;
    try {
      const r = await backend.settings.Check(repo, name);
      text = `${r.OK ? "Ready" : "Not ready"}: ${r.Detail}`;
    } catch (err) {
      text = `Not ready: ${errText(err)}`;
    }
    setChecks((c) => ({ ...c, [name]: text }));
  };

  const remove = (name: string) => {
    const { repoLayer, base } = layer(`profiles.${name}`);
    setConfirm("");
    void run(() => backend.settings.DeleteProfile(repo, repoLayer, base, name));
  };

  const submit = async (name: string, edits: Edit[]) => {
    if (edits.length === 0) {
      setForm(null);
      return;
    }
    const { repoLayer, base } = layer(`profiles.${name}`);
    if (await save(repoLayer, base, edits)) setForm(null);
  };

  const all = Object.keys(profiles).sort();
  return (
    <section aria-label="Models" className="settings-models">
      <h3>Models</h3>
      <ul>
        {all.map((name) => {
          const p = profiles[name];
          if (!p) return null;
          const used = uses[name] ?? [];
          return (
            <li key={name} aria-label={name}>
              <div>
                <strong>{name}</strong> {p.lane === "paid" && <span className="paid">paid</span>} <span className="muted">{summary(p)}</span>
              </div>
              {source[`profiles.${name}`] && <div className="muted">In {source[`profiles.${name}`]}</div>}
              {used.length > 0 && <div className="muted">Used by {used.join(", ")}</div>}
              <div className="actions">
                <button type="button" onClick={() => setForm({ name })}>
                  Edit
                </button>
                <button type="button" onClick={() => void check(name)}>
                  Check
                </button>
                <button type="button" onClick={() => setConfirm(name)}>
                  Delete
                </button>
              </div>
              {checks[name] && <div role="status">{checks[name]}</div>}
              {confirm === name && (
                <div className="confirm">
                  Delete {name} from {source[`profiles.${name}`]}?{" "}
                  <button type="button" onClick={() => remove(name)}>
                    Delete {name}
                  </button>{" "}
                  <button type="button" onClick={() => setConfirm("")}>
                    Keep
                  </button>
                </div>
              )}
              {/* Ключ — версия слоя: файл перечитан — черновик берёт новые значения. */}
              {form && "name" in form && form.name === name && p.kind === "api" && (
                <APIProfileForm key={layer(`profiles.${name}`).base} title={`Edit ${name}`} profiles={profiles} name={name} profile={p} onSave={(edits) => submit(name, edits)} onCancel={() => setForm(null)} />
              )}
              {form && "name" in form && form.name === name && p.kind !== "api" && (
                <ProfileForm key={layer(`profiles.${name}`).base} title={`Edit ${name}`} profiles={profiles} name={name} profile={p} onSave={(edits) => submit(name, edits)} onCancel={() => setForm(null)} />
              )}
            </li>
          );
        })}
      </ul>
      <button type="button" onClick={() => setForm({ kind: "local_stand" })}>
        Add local model
      </button>{" "}
      <button type="button" onClick={() => setForm({ kind: "claude_sub" })}>
        Add Claude model
      </button>{" "}
      <button type="button" onClick={() => setForm({ kind: "api" })}>
        Add API model
      </button>
      {form && "kind" in form && form.kind === "api" && (
        <APIProfileForm title="New API model" profiles={profiles} onSave={(edits, name) => submit(name, edits)} onCancel={() => setForm(null)} />
      )}
      {form && "kind" in form && form.kind !== "api" && (
        <ProfileForm
          title={form.kind === "local_stand" ? "New local model" : "New Claude model"}
          profiles={profiles}
          kind={form.kind}
          onSave={(edits, name) => submit(name, edits)}
          onCancel={() => setForm(null)}
        />
      )}
    </section>
  );
}

// Поля формы: строки, как в полях ввода.
type Draft = { name: string; base_url: string; model: string; family: string; context_window: string; optimal_jobs: string; executor: string };

const FIELDS = ["base_url", "model", "family", "context_window", "optimal_jobs", "executor"] as const;
const NUMBERS = new Set<string>(["context_window", "optimal_jobs"]);

function draftOf(p?: config.Profile, kind?: string): Draft {
  const num = (n?: number) => (n ? String(n) : "");
  return {
    name: "",
    base_url: p?.base_url ?? "",
    model: p?.model ?? "",
    family: p?.family ?? (kind === "claude_sub" ? "claude" : ""),
    context_window: num(p?.context_window),
    optimal_jobs: num(p?.optimal_jobs),
    executor: p?.executor ?? "",
  };
}

const whole = (s: string) => /^[1-9][0-9]*$/.test(s);

function ProfileForm({
  title,
  profiles,
  name: editing,
  profile,
  kind,
  onSave,
  onCancel,
}: {
  title: string;
  profiles: Profiles;
  name?: string;
  profile?: config.Profile;
  kind?: "local_stand" | "claude_sub";
  onSave: (edits: Edit[], name: string) => void;
  onCancel: () => void;
}) {
  const backend = useBackend();
  const local = (profile?.kind ?? kind) === "local_stand";
  const [d, setD] = useState<Draft>(() => draftOf(profile, kind));
  const [served, setServed] = useState<string[] | null>(null);
  const [ask, setAsk] = useState("");
  const orig = draftOf(profile, kind);
  const put = (k: keyof Draft) => (e: { target: { value: string } }) => setD((x) => ({ ...x, [k]: e.target.value }));

  const askServer = async () => {
    setAsk("Asking the server…");
    try {
      const list = (await backend.settings.ServerModels(d.base_url)) ?? [];
      setServed(list);
      setAsk(`The server names ${list.length} ${list.length === 1 ? "model" : "models"}.`);
    } catch (err) {
      setServed(null);
      setAsk(errText(err));
    }
  };

  let problem = "";
  if (!profile) {
    if (!d.name.trim()) problem = " ";
    else if (profiles[d.name.trim()]) problem = `A profile named ${d.name.trim()} already exists.`;
  }
  for (const f of FIELDS) {
    if (NUMBERS.has(f) && d[f] && !whole(d[f])) problem = `${f === "context_window" ? "Context window" : "Parallel jobs"} must be a positive whole number.`;
  }
  if (!problem && local && !d.base_url.trim()) problem = " ";
  if (!problem && !d.family.trim()) problem = " ";

  const value = (f: (typeof FIELDS)[number]) => (NUMBERS.has(f) ? Number(d[f]) : d[f].trim());
  const submit = () => {
    if (editing !== undefined) {
      const name = editing;
      // Поля, которых форма не показывает, не меняются и в правки не попадают.
      const edits = FIELDS
        .filter((f) => d[f].trim() !== orig[f])
        .map((f) => (d[f].trim() ? setKey(["profiles", name, f], value(f)) : delKey(["profiles", name, f])));
      onSave(edits, name);
      return;
    }
    const name = d.name.trim();
    const body: Record<string, unknown> = { kind, lane: local ? "free" : "paid" };
    for (const f of FIELDS) if (d[f].trim()) body[f] = value(f);
    onSave([setKey(["profiles", name], body)], name);
  };

  const modelOptions = served && served.length > 0 ? (d.model && !served.includes(d.model) ? [d.model, ...served] : served) : null;
  return (
    <form
      aria-label={title}
      className="profile-form"
      onSubmit={(e) => {
        e.preventDefault();
        // Неактивная кнопка Save не даёт отправить форму и клавишей Enter.
        submit();
      }}
    >
      {!profile && (
        <label>
          Name <input value={d.name} onChange={put("name")} />
        </label>
      )}
      {local && (
        <>
          <label>
            Server address <input value={d.base_url} onChange={put("base_url")} placeholder="http://127.0.0.1:8004" />
          </label>
          <button type="button" disabled={!d.base_url.trim()} onClick={() => void askServer()}>
            Ask the server
          </button>
          {ask && <p className="muted">{ask}</p>}
        </>
      )}
      <label>
        Model{" "}
        {modelOptions ? (
          <select value={d.model} onChange={put("model")}>
            {!d.model && <option value="">Choose a model</option>}
            {modelOptions.map((m) => (
              <option key={m} value={m}>
                {m}
              </option>
            ))}
          </select>
        ) : (
          <input value={d.model} onChange={put("model")} />
        )}
      </label>
      <label>
        Family <input value={d.family} onChange={put("family")} />
      </label>
      {local && (
        <>
          <label>
            Context window <input inputMode="numeric" value={d.context_window} onChange={put("context_window")} />
          </label>
          <label>
            Parallel jobs <input inputMode="numeric" value={d.optimal_jobs} onChange={put("optimal_jobs")} />
          </label>
          <label>
            Executor{" "}
            <select value={d.executor} onChange={put("executor")}>
              <option value="">Default (Claude Code)</option>
              <option value="cli">Claude Code</option>
              <option value="native">Native loop</option>
            </select>
          </label>
        </>
      )}
      {problem.trim() && <p className="error">{problem}</p>}
      <button type="submit" disabled={!!problem}>
        Save
      </button>{" "}
      <button type="button" onClick={onCancel}>
        Cancel
      </button>
    </form>
  );
}
