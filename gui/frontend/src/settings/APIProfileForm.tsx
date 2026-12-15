// Форма модели по API (chat-any-model и opencode-go, спека app-settings «Шаги формы модели
// по API»): сервис, ключ, модель из списка. Имя, семейство и окно подставляются сами и
// лежат в «Advanced». Ключ из ядра не приходит: форма знает только, сохранён ли он.
import { useEffect, useRef, useState } from "react";
import { useBackend } from "../api/backend";
import type { config, native } from "../api/models";
import { FAMILY_UNKNOWN, autoName, fieldEdits, nameProblem, resolveFamily, whole } from "./profileFields";
import { errText, setKey, type Edit, type Profiles } from "./SettingsScreen";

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
  const [saved, setSaved] = useState<boolean | null>(null); // ключ адреса сохранён; null — ещё неизвестно
  const [served, setServed] = useState<native.ServiceModel[] | null>(null); // null — список не получен
  const [manual, setManual] = useState(false); // после отказа пользователь вписывает модель сам
  const [asking, setAsking] = useState(false);
  const [failed, setFailed] = useState(false);
  const [error, setError] = useState("");
  const [named, setNamed] = useState(false); // имя правил пользователь
  const [own, setOwn] = useState({ family: false, context_window: false }); // что пользователь правил сам
  const turn = useRef(0); // номер запроса списка: ответ прежнего сервиса отбрасывается
  const put = (k: keyof Draft) => (e: { target: { value: string } }) => {
    if (k === "family" || k === "context_window") setOwn((x) => ({ ...x, [k]: true }));
    setD((x) => ({ ...x, [k]: e.target.value }));
  };
  const site = origin(d.base_url);
  const custom = d.service === "other";
  const service = services.find((s) => s.id === d.service);

  // forget забывает список и отказ: сервис, адрес или ключ уже другой. У нового
  // профиля с ними уходит и модель со всем, что по ней подставлено.
  const forget = () => {
    turn.current++;
    setServed(null);
    setManual(false);
    setAsking(false);
    setFailed(false);
    setError("");
    if (profile) return;
    setOwn({ family: false, context_window: false });
    setD((x) => ({ ...x, model: "", family: "", context_window: "", name: named ? x.name : "" }));
  };

  useEffect(() => {
    if (profile) return;
    let live = true;
    void backend.settings.APIServices().then((list) => live && setServices(list ?? []), () => undefined);
    return () => {
      live = false;
    };
  }, [backend, profile]);

  // ask запрашивает модели сервиса. По нажатию (store) введённый ключ сначала уходит
  // в хранилище; запрос, который форма сделала сама, ключ не записывает.
  const ask = async (store = true) => {
    const n = ++turn.current;
    setAsking(true);
    setFailed(false);
    setError("");
    try {
      if (store) await storeKey();
      if (n !== turn.current) return;
      const list = (await backend.settings.ServiceModels(d.base_url.trim(), d.format)) ?? [];
      if (n === turn.current) setServed(list);
    } catch (err) {
      if (n !== turn.current) return;
      setServed(null);
      setFailed(true);
      setError(errText(err));
    } finally {
      if (n === turn.current) setAsking(false);
    }
  };

  useEffect(() => {
    setSaved(null);
    if (!site) return;
    let live = true;
    backend.settings.HasAPIKey(d.base_url.trim()).then(
      (has) => {
        if (!live) return;
        setSaved(has);
        // Ключ уже есть — список без лишнего нажатия; свой адрес ещё набирают.
        if (has && (profile || !custom)) void ask(false);
      },
      () => live && setSaved(false),
    );
    return () => {
      live = false;
    };
    // Ключ хранится по адресу без пути: перепроверка — при смене адреса сервиса.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [backend, site]);

  const pick = (id: string) => {
    const s = services.find((x) => x.id === id);
    forget();
    setNamed(false);
    setD({ ...orig, service: id, base_url: s?.base_url ?? "", format: s?.format ?? "anthropic" });
  };

  // relocate меняет адрес или формат: прежний список к ним не относится.
  // Введённый ключ остаётся только у того же сервиса: другому он не достанется.
  const relocate = (k: "base_url" | "format") => (e: { target: { value: string } }) => {
    forget();
    put(k)(e);
    if (k === "base_url" && origin(e.target.value) !== site) setD((x) => ({ ...x, key: "" }));
  };

  const choose = (id: string) => {
    const m = served?.find((x) => x.ID === id);
    if (m) setOwn({ family: false, context_window: false });
    setD((x) => ({
      ...x,
      model: id,
      name: named ? x.name : autoName(id, profiles),
      // Вписанной модели подставленное по прежней не подходит; своё остаётся.
      ...(m
        ? { family: service?.family || m.Family, context_window: m.ContextWindow > 0 ? String(m.ContextWindow) : "" }
        : { ...(!own.family && { family: orig.family }), ...(!own.context_window && { context_window: orig.context_window }) }),
    }));
  };

  // storeKey пишет введённый ключ; отказ ядра — исключение. Сервис за это время могли
  // сменить: тогда форма уже о другом ключе, и её состояние не трогается.
  const storeKey = async () => {
    if (!d.key.trim()) return;
    const n = turn.current;
    await backend.settings.SetAPIKey(d.base_url.trim(), d.key.trim());
    if (n !== turn.current) return;
    setD((x) => ({ ...x, key: "" }));
    setSaved(true);
  };

  const removeKey = async () => {
    const n = turn.current;
    try {
      await backend.settings.DeleteAPIKey(d.base_url.trim());
      if (n !== turn.current) return;
      forget();
      setSaved(false);
    } catch (err) {
      if (n === turn.current) setError(errText(err));
    }
  };

  // Шаг модели: список получен, выбран ручной ввод или правится готовый профиль.
  const modelStep = !!profile || manual || served !== null;
  const canAsk = !!site && !asking && (custom || saved === true || !!d.key.trim());

  let problem = profile ? "" : nameProblem(d.name, profiles);
  if (!problem && d.context_window && !whole(d.context_window)) problem = "Context window must be a positive whole number.";
  if (!problem && (!site || !d.model.trim())) problem = " ";

  const submit = async () => {
    setError("");
    try {
      await storeKey();
      const family = await resolveFamily(backend, d, profile ? orig : null, service?.family);
      if (!family) {
        setError(FAMILY_UNKNOWN);
        return;
      }
      if (editing !== undefined) {
        onSave(fieldEdits(editing, FIELDS, { ...d, family }, orig, ["context_window"]), editing);
        return;
      }
      const name = d.name.trim();
      const body: Record<string, unknown> = { kind: "api", lane: custom && d.free ? "free" : "paid", base_url: d.base_url.trim() };
      if (d.format === "openai") body.format = "openai";
      body.model = d.model.trim();
      body.family = family;
      if (d.context_window) body.context_window = Number(d.context_window);
      onSave([setKey(["profiles", name], body)], name);
    } catch (err) {
      setError(errText(err));
    }
  };

  const listed = !manual && served && served.length > 0 ? served : null;
  const address = (
    <>
      <label>
        Service address <input value={d.base_url} onChange={relocate("base_url")} placeholder="https://api.example.com/v1" />
      </label>
      <label>
        Format{" "}
        <select value={d.format} onChange={relocate("format")}>
          <option value="anthropic">Anthropic Messages</option>
          <option value="openai">OpenAI Chat Completions</option>
        </select>
      </label>
    </>
  );
  return (
    <form
      aria-label={title}
      className="profile-form"
      onSubmit={(e) => {
        e.preventDefault();
        if (!modelStep) {
          if (canAsk) void ask();
        } else if (!problem) void submit();
      }}
    >
      {!profile && (
        <label>
          Service{" "}
          <select value={d.service} onChange={(e) => pick(e.target.value)}>
            <option value="" disabled>
              Choose a service
            </option>
            {services.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
            <option value="other">Other</option>
          </select>
        </label>
      )}
      {!profile && custom && (
        <>
          {address}
          <label>
            <input type="checkbox" checked={d.free} onChange={(e) => setD((x) => ({ ...x, free: e.target.checked }))} /> My own server (free)
          </label>
        </>
      )}
      {site && (saved === false || failed) && (
        <label>
          API key <input type="password" autoComplete="off" value={d.key} onChange={put("key")} placeholder={saved ? "Enter another key" : ""} />
        </label>
      )}
      {site && saved === true && (
        <p className="muted">
          Key saved for {site}{" "}
          <button type="button" onClick={() => void removeKey()}>
            Remove key
          </button>
        </p>
      )}
      {profile && saved === false && <p className="muted">No key saved for {site}</p>}
      {asking && (
        <p className="muted" role="status">
          Asking the service…
        </p>
      )}
      {error && <p className="error">{error}</p>}
      {d.service && !asking && (!modelStep || (profile && served === null)) && (
        <button type={modelStep ? "button" : "submit"} disabled={!canAsk} onClick={modelStep ? () => void ask() : undefined}>
          Show models
        </button>
      )}
      {failed && !modelStep && (
        <button type="button" onClick={() => setManual(true)}>
          Enter the model by hand
        </button>
      )}
      {modelStep && (
        <>
          <label>
            Model{" "}
            {listed ? (
              <select value={d.model} onChange={(e) => choose(e.target.value)}>
                {!d.model && <option value="">Choose a model</option>}
                {d.model && !listed.some((m) => m.ID === d.model) && <option value={d.model}>{d.model}</option>}
                {listed.map((m) => (
                  <option key={m.ID} value={m.ID}>
                    {m.Name}
                  </option>
                ))}
              </select>
            ) : (
              <input value={d.model} onChange={(e) => choose(e.target.value)} />
            )}
          </label>
          <details>
            <summary>Advanced</summary>
            <div className="profile-advanced">
              {!profile && (
                <label>
                  Name{" "}
                  <input
                    value={d.name}
                    onChange={(e) => {
                      setNamed(true);
                      put("name")(e);
                    }}
                  />
                </label>
              )}
              {profile && address}
              <label>
                Family <input value={d.family} onChange={put("family")} placeholder="From the model name" />
              </label>
              <label>
                Context window <input inputMode="numeric" value={d.context_window} onChange={put("context_window")} placeholder="Not reported" />
              </label>
              <p className="muted">Models of one family do not check each other's code.</p>
            </div>
          </details>
          {problem.trim() && <p className="error">{problem}</p>}
        </>
      )}
      <div className="actions">
        {modelStep && (
          <button type="submit" disabled={!!problem}>
            Save
          </button>
        )}{" "}
        <button type="button" onClick={onCancel}>
          Cancel
        </button>
      </div>
    </form>
  );
}
