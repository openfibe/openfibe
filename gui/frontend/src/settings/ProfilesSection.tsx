// Профили моделей (спека app-settings «Модели»): список с пометкой платных,
// проверка без платного вызова, удаление с отказом для занятого, форма профиля.
import { useState } from "react";
import { useBackend } from "../api/backend";
import type { config } from "../api/models";
import { errText, setKey, type Edit, type Profiles, type Run } from "./SettingsScreen";
import { APIProfileForm } from "./APIProfileForm";
import { ChatGPTProfileForm } from "./ChatGPTProfileForm";
import { ClaudeProfileForm } from "./ClaudeProfileForm";
import { LocalProfileForm } from "./LocalProfileForm";

type Layer = (key: string) => { repoLayer: boolean; base: string };

const KIND: Record<string, string> = { local_stand: "local", claude_sub: "Claude", codex_sub: "ChatGPT", cli_template: "program", api: "API" };

// summary — строка профиля: вид, семейство, модель, адрес.
function summary(p: config.Profile): string {
  return [KIND[p.kind] ?? p.kind, p.family, p.model, p.base_url].filter(Boolean).join(" · ");
}

// asDefault назначает первый профиль моделью по умолчанию; назначенную не меняет.
const asDefault = (key: "default_local" | "default_paid", current: string, name: string): Edit[] => (current ? [] : [setKey([key], name)]);

export function ProfilesSection({
  profiles,
  source,
  uses,
  defaults,
  repo,
  layer,
  save,
  run,
}: {
  profiles: Profiles;
  defaults: { local: string; paid: string }; // действующие default_local и default_paid
  source: Record<string, string | undefined>;
  uses: Record<string, string[] | null | undefined>;
  repo: string;
  layer: Layer;
  save: (repoLayer: boolean, base: string, edits: Edit[]) => Promise<boolean>;
  run: Run;
}) {
  const backend = useBackend();
  // form — открытая форма: новый профиль вида kind или правка профиля name.
  const [form, setForm] = useState<{ kind: "local_stand" | "claude_sub" | "codex_sub" | "api" } | { name: string } | null>(null);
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
          const used = (uses[name] ?? []).map((key) => key.endsWith(".test_author") ? key + " (Test author)" : key);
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
              {form && "name" in form && form.name === name && p.kind === "local_stand" && (
                <LocalProfileForm key={layer(`profiles.${name}`).base} title={`Edit ${name}`} profiles={profiles} name={name} profile={p} onSave={(edits) => submit(name, edits)} onCancel={() => setForm(null)} />
              )}
              {form && "name" in form && form.name === name && p.kind === "codex_sub" && (
                <ChatGPTProfileForm key={layer(`profiles.${name}`).base} title={`Edit ${name}`} repo={repo} profiles={profiles} name={name} profile={p} onSave={(edits) => submit(name, edits)} onCancel={() => setForm(null)} />
              )}
              {form && "name" in form && form.name === name && p.kind !== "local_stand" && p.kind !== "api" && p.kind !== "codex_sub" && (
                <ClaudeProfileForm key={layer(`profiles.${name}`).base} title={`Edit ${name}`} profiles={profiles} name={name} profile={p} onSave={(edits) => submit(name, edits)} onCancel={() => setForm(null)} />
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
      <button type="button" onClick={() => setForm({ kind: "codex_sub" })}>
        Add ChatGPT model
      </button>{" "}
      <button type="button" onClick={() => setForm({ kind: "api" })}>
        Add API model
      </button>
      {form && "kind" in form && form.kind === "api" && (
        <APIProfileForm title="New API model" profiles={profiles} onSave={(edits, name) => submit(name, edits)} onCancel={() => setForm(null)} />
      )}
      {form && "kind" in form && form.kind === "local_stand" && (
        <LocalProfileForm title="New local model" profiles={profiles} onSave={(edits, name) => submit(name, [...edits, ...asDefault("default_local", defaults.local, name)])} onCancel={() => setForm(null)} />
      )}
      {form && "kind" in form && form.kind === "claude_sub" && (
        <ClaudeProfileForm title="New Claude model" profiles={profiles} onSave={(edits, name) => submit(name, [...edits, ...asDefault("default_paid", defaults.paid, name)])} onCancel={() => setForm(null)} />
      )}
      {form && "kind" in form && form.kind === "codex_sub" && (
        <ChatGPTProfileForm title="New ChatGPT model" repo={repo} profiles={profiles} onSave={(edits, name) => submit(name, [...edits, ...asDefault("default_paid", defaults.paid, name)])} onCancel={() => setForm(null)} />
      )}
    </section>
  );
}
