// Форма локальной модели (settings-autofill, спека app-settings «Шаги форм локальной
// модели и Claude»): адрес сервера, потом модель из его списка. Имя, семейство и окно
// подставляются сами и лежат в «Advanced».
import { useEffect, useRef, useState } from "react";
import { useBackend } from "../api/backend";
import type { config, native } from "../api/models";
import { FAMILY_UNKNOWN, autoName, fieldEdits, nameProblem, resolveFamily, serverAddress, whole } from "./profileFields";
import { errText, setKey, type Edit, type Profiles } from "./SettingsScreen";

const FIELDS = ["base_url", "model", "family", "context_window", "optimal_jobs", "executor"] as const;
const NUMBERS = ["context_window", "optimal_jobs"];
type Draft = Record<"name" | (typeof FIELDS)[number], string>;

export function LocalProfileForm({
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
  const num = (n?: number) => (n ? String(n) : "");
  const orig: Draft = {
    name: "",
    base_url: profile?.base_url ?? "",
    model: profile?.model ?? "",
    family: profile?.family ?? "",
    context_window: num(profile?.context_window),
    optimal_jobs: num(profile?.optimal_jobs),
    executor: profile?.executor ?? "",
  };
  const [d, setD] = useState<Draft>(orig);
  const [served, setServed] = useState<native.ServiceModel[] | null>(null); // null — список не получен
  const [manual, setManual] = useState(false); // после отказа пользователь вписывает модель сам
  const [asking, setAsking] = useState(false);
  const [error, setError] = useState("");
  const [named, setNamed] = useState(false); // имя правил пользователь
  const [own, setOwn] = useState({ family: false, context_window: false }); // что пользователь правил сам
  const turn = useRef(0); // номер запроса списка: ответ прежнего адреса отбрасывается
  const put = (k: keyof Draft) => (e: { target: { value: string } }) => {
    if (k === "family" || k === "context_window") setOwn((x) => ({ ...x, [k]: true }));
    setD((x) => ({ ...x, [k]: e.target.value }));
  };

  const choose = (id: string, list = served) => {
    const m = list?.find((x) => x.ID === id);
    if (m) setOwn({ family: false, context_window: false });
    setD((x) => ({
      ...x,
      model: id,
      name: named ? x.name : autoName(id, profiles),
      // Вписанной модели подставленное по прежней не подходит; своё остаётся.
      ...(m ? { family: m.Family, context_window: num(m.ContextWindow) } : { ...(!own.family && { family: orig.family }), ...(!own.context_window && { context_window: orig.context_window }) }),
    }));
  };

  const ask = async () => {
    const n = ++turn.current;
    setAsking(true);
    setManual(false);
    setError("");
    try {
      const list = (await backend.settings.ServerModels(serverAddress(d.base_url))) ?? [];
      if (n !== turn.current) return;
      setServed(list);
      if (!profile && list.length === 1) choose(list[0].ID, list);
    } catch (err) {
      if (n !== turn.current) return;
      setServed(null);
      setError(errText(err));
    } finally {
      if (n === turn.current) setAsking(false);
    }
  };

  // Сохранённый профиль: список нужен, чтобы сменить модель; сам по себе он ничего не меняет.
  useEffect(() => {
    if (profile?.base_url) void ask();
    return () => {
      turn.current++;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // relocate меняет адрес: прежний список и выбранная из него модель к нему не относятся.
  const relocate = (e: { target: { value: string } }) => {
    turn.current++;
    setServed(null);
    setManual(false);
    setAsking(false);
    setError("");
    if (!profile) setOwn({ family: false, context_window: false });
    const base_url = e.target.value;
    setD((x) => (profile ? { ...x, base_url } : { ...x, base_url, model: "", family: "", context_window: "", name: named ? x.name : "" }));
  };

  const modelStep = !!profile || manual || served !== null;
  const canAsk = !!d.base_url.trim() && !asking;

  let problem = profile ? "" : nameProblem(d.name, profiles);
  if (!problem.trim() && d.context_window && !whole(d.context_window)) problem = "Context window must be a positive whole number.";
  if (!problem.trim() && d.optimal_jobs && !whole(d.optimal_jobs)) problem = "Parallel jobs must be a positive whole number.";
  // Профиль без модели берёт ту, что отдаёт сервер: так его можно оставить, но не создать.
  if (!problem && (!d.base_url.trim() || (!d.model.trim() && (!profile || orig.model)))) problem = " ";

  const submit = async () => {
    setError("");
    try {
      const family = await resolveFamily(backend, d, profile ? orig : null);
      if (!family) {
        setError(FAMILY_UNKNOWN);
        return;
      }
      const now: Draft = { ...d, family, base_url: d.base_url === orig.base_url ? orig.base_url : serverAddress(d.base_url) };
      if (editing !== undefined) {
        onSave(fieldEdits(editing, FIELDS, now, orig, NUMBERS), editing);
        return;
      }
      const name = d.name.trim();
      const body: Record<string, unknown> = { kind: "local_stand", lane: "free" };
      for (const f of FIELDS) if (now[f].trim()) body[f] = NUMBERS.includes(f) ? Number(now[f]) : now[f].trim();
      onSave([setKey(["profiles", name], body)], name);
    } catch (err) {
      setError(errText(err));
    }
  };

  const listed = !manual && served && served.length > 0 ? served : null;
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
      <label>
        Server address <input value={d.base_url} onChange={relocate} placeholder="http://127.0.0.1:8000" />
      </label>
      {asking && (
        <p className="muted" role="status">
          Asking the server…
        </p>
      )}
      {error && <p className="error">{error}</p>}
      {!asking && served === null && !manual && (
        <button type={modelStep ? "button" : "submit"} disabled={!canAsk} onClick={modelStep ? () => void ask() : undefined}>
          Show models
        </button>
      )}
      {error && !modelStep && (
        <button type="button" onClick={() => setManual(true)}>
          Enter the model by hand
        </button>
      )}
      {served?.length === 0 && <p className="muted">The server names no models: enter the model by hand.</p>}
      {modelStep && (
        <>
          <label>
            Model{" "}
            {listed ? (
              <select value={d.model} onChange={(e) => choose(e.target.value)}>
                {profile && !orig.model ? <option value="">The one the server runs</option> : !d.model && <option value="">Choose a model</option>}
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
              <label>
                Family <input value={d.family} onChange={put("family")} placeholder="From the model name" />
              </label>
              <label>
                Context window <input inputMode="numeric" value={d.context_window} onChange={put("context_window")} placeholder="Not reported" />
              </label>
              <label>
                Parallel jobs <input inputMode="numeric" value={d.optimal_jobs} onChange={put("optimal_jobs")} placeholder="1" />
              </label>
              <small>Parallel jobs applies to every model on this server unless a model has its own limit.</small>
              <label>
                Executor{" "}
                <select value={d.executor} onChange={put("executor")}>
                  <option value="">{profile?.program ? "Default (Claude Code)" : "Default (Native loop)"}</option>
                  <option value="native">Native loop</option>
                  <option value="cli">Claude Code</option>
                </select>
              </label>
              <p className="muted">Models of one family do not check each other's code. Raise parallel jobs if the server handles several requests at once.</p>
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
