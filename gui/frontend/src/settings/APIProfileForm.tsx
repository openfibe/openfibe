// Форма модели по API (chat-any-model, спека app-settings «Модели» и «Ключи API»):
// сервис из готового списка или свой адрес, ключ в хранилище ключей, модели сервиса.
// Ключ из ядра не приходит: форма знает только, сохранён ли он.
import { useEffect, useState } from "react";
import { useBackend } from "../api/backend";
import type { config } from "../api/models";
import { delKey, errText, setKey, type Edit, type Profiles } from "./SettingsScreen";

type Draft = { name: string; service: string; base_url: string; format: string; model: string; family: string; context_window: string; free: boolean; key: string };

const FIELDS = ["base_url", "format", "model", "family", "context_window"] as const;

// origin — адрес сервиса без пути: ключ хранится для него.
function origin(addr: string): string {
  try {
    const u = new URL(addr.trim());
    return u.protocol === "http:" || u.protocol === "https:" ? u.origin : "";
  } catch {
    return "";
  }
}

const whole = (s: string) => /^[1-9][0-9]*$/.test(s);

export function APIProfileForm({
  title,
  profiles,
  name: editing,
  profile,
  onSave,
  onCancel,
}: {
  title: string;
  profiles: Profiles;
  name?: string;
  profile?: config.Profile;
  onSave: (edits: Edit[], name: string) => void;
  onCancel: () => void;
}) {
  const backend = useBackend();
  const orig: Draft = {
    name: "",
    service: profile ? "other" : "",
    base_url: profile?.base_url ?? "",
    format: profile?.format || "anthropic",
    model: profile?.model ?? "",
    family: profile?.family ?? "",
    context_window: profile?.context_window ? String(profile.context_window) : "",
    free: profile?.lane === "free",
    key: "",
  };
  const [d, setD] = useState<Draft>(orig);
  const [services, setServices] = useState<config.APIService[]>([]);
  const [saved, setSaved] = useState<boolean | null>(null); // ключ адреса сохранён; null — неизвестно
  const [served, setServed] = useState<string[] | null>(null);
  const [ask, setAsk] = useState("");
  const [error, setError] = useState("");
  const put = (k: keyof Draft) => (e: { target: { value: string } }) => setD((x) => ({ ...x, [k]: e.target.value }));
  const site = origin(d.base_url);

  useEffect(() => {
    if (profile) return;
    let live = true;
    void backend.settings.APIServices().then((list) => live && setServices(list ?? []), () => undefined);
    return () => {
      live = false;
    };
  }, [backend, profile]);

  useEffect(() => {
    setSaved(null);
    if (!site) return;
    let live = true;
    backend.settings.HasAPIKey(d.base_url.trim()).then(
      (has) => live && setSaved(has),
      () => live && setSaved(null),
    );
    return () => {
      live = false;
    };
    // Ключ хранится по адресу без пути: перепроверка — при смене адреса сервиса.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [backend, site]);

  const pick = (id: string) => {
    const s = services.find((x) => x.id === id);
    setServed(null);
    setAsk("");
    setD((x) => {
      // Семейство, подставленное прежним сервисом, новому не подходит; вписанное пользователем остаётся.
      const typed = x.family === services.find((y) => y.id === x.service)?.family ? "" : x.family;
      return s
        ? { ...x, service: id, base_url: s.base_url, format: s.format, family: s.family || typed, free: false }
        : { ...x, service: id, base_url: "", format: "anthropic", family: typed };
    });
  };

  // storeKey пишет введённый ключ; false — ядро отказало, причина показана.
  const storeKey = async (): Promise<boolean> => {
    if (!d.key.trim()) return true;
    try {
      await backend.settings.SetAPIKey(d.base_url.trim(), d.key.trim());
    } catch (err) {
      setError(errText(err));
      return false;
    }
    setD((x) => ({ ...x, key: "" }));
    setSaved(true);
    return true;
  };

  const askService = async () => {
    setError("");
    if (!(await storeKey())) return;
    setAsk("Asking the service…");
    try {
      const list = (await backend.settings.ServiceModels(d.base_url.trim(), d.format)) ?? [];
      setServed(list);
      setAsk(`The service names ${list.length} ${list.length === 1 ? "model" : "models"}.`);
    } catch (err) {
      setServed(null);
      setAsk(errText(err));
    }
  };

  const removeKey = async () => {
    setError("");
    try {
      await backend.settings.DeleteAPIKey(d.base_url.trim());
      setSaved(false);
    } catch (err) {
      setError(errText(err));
    }
  };

  let problem = "";
  if (!profile) {
    if (!d.name.trim()) problem = " ";
    else if (profiles[d.name.trim()]) problem = `A profile named ${d.name.trim()} already exists.`;
    else if (!d.service) problem = " ";
  }
  if (!problem && d.context_window && !whole(d.context_window)) problem = "Context window must be a positive whole number.";
  if (!problem && (!site || !d.model.trim() || !d.family.trim())) problem = " ";

  const value = (f: (typeof FIELDS)[number]) => (f === "context_window" ? Number(d[f]) : d[f].trim());
  const submit = async () => {
    setError("");
    if (!(await storeKey())) return;
    if (editing !== undefined) {
      const edits = FIELDS.filter((f) => d[f].trim() !== orig[f]).map((f) => (d[f].trim() ? setKey(["profiles", editing, f], value(f)) : delKey(["profiles", editing, f])));
      onSave(edits, editing);
      return;
    }
    const name = d.name.trim();
    const body: Record<string, unknown> = { kind: "api", lane: d.service === "other" && d.free ? "free" : "paid", base_url: d.base_url.trim() };
    if (d.format === "openai") body.format = "openai";
    body.model = d.model.trim();
    body.family = d.family.trim();
    if (d.context_window) body.context_window = Number(d.context_window);
    onSave([setKey(["profiles", name], body)], name);
  };

  const custom = d.service === "other";
  // mixed — у выбранного сервиса модели разных семейств.
  const mixed = services.some((s) => s.id === d.service && !s.family);
  const modelOptions = served && served.length > 0 ? (d.model && !served.includes(d.model) ? [d.model, ...served] : served) : null;
  return (
    <form
      aria-label={title}
      className="profile-form"
      onSubmit={(e) => {
        e.preventDefault();
        void submit();
      }}
    >
      {!profile && (
        <>
          <label>
            Name <input value={d.name} onChange={put("name")} />
          </label>
          <label>
            Service{" "}
            <select value={d.service} onChange={(e) => pick(e.target.value)}>
              <option value="">Choose a service</option>
              {services.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
              <option value="other">Other</option>
            </select>
          </label>
        </>
      )}
      {custom && (
        <>
          <label>
            Service address <input value={d.base_url} onChange={put("base_url")} placeholder="https://api.example.com/v1" />
          </label>
          <label>
            Format{" "}
            <select value={d.format} onChange={put("format")}>
              <option value="anthropic">Anthropic Messages</option>
              <option value="openai">OpenAI Chat Completions</option>
            </select>
          </label>
          {!profile && (
            <label>
              <input type="checkbox" checked={d.free} onChange={(e) => setD((x) => ({ ...x, free: e.target.checked }))} /> My own server (free)
            </label>
          )}
        </>
      )}
      {site && (
        <>
          <label>
            API key <input type="password" autoComplete="off" value={d.key} onChange={put("key")} placeholder={saved ? "Leave empty to keep the saved key" : ""} />
          </label>
          {saved === true && (
            <p className="muted">
              Key saved for {site}{" "}
              <button type="button" onClick={() => void removeKey()}>
                Remove key
              </button>
            </p>
          )}
          {saved === false && <p className="muted">No key saved for {site}</p>}
          <button type="button" onClick={() => void askService()}>
            Ask the service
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
      {mixed && <p className="muted">Use the base family name, such as glm or qwen, without the model variant: models of one family must not check each other.</p>}
      <label>
        Context window <input inputMode="numeric" value={d.context_window} onChange={put("context_window")} />
      </label>
      {problem.trim() && <p className="error">{problem}</p>}
      {error && <p className="error">{error}</p>}
      <button type="submit" disabled={!!problem}>
        Save
      </button>{" "}
      <button type="button" onClick={onCancel}>
        Cancel
      </button>
    </form>
  );
}
