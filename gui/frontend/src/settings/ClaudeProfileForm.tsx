// Форма модели Claude (settings-autofill): модель из списка, имя — по ней, семейство
// всегда claude. Этой же формой правится профиль cli_template: программа там любая,
// поэтому модель вписывается, а семейство видно в «Advanced».
import { useState } from "react";
import { useBackend } from "../api/backend";
import type { config } from "../api/models";
import { FAMILY_UNKNOWN, autoName, fieldEdits, nameProblem, resolveFamily } from "./profileFields";
import { errText, setKey, type Edit, type Profiles } from "./SettingsScreen";

// Короткие имена программа claude сама ведёт к последней версии модели.
const MODELS = [
  ["opus", "Opus"],
  ["sonnet", "Sonnet"],
  ["haiku", "Haiku"],
  ["fable", "Fable"],
];
const OTHER = "\n"; // такого имени у модели не бывает

const FIELDS = ["model", "family"] as const;

export function ClaudeProfileForm({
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
  const template = !!profile && profile.kind !== "claude_sub";
  const orig = { model: profile?.model ?? "", family: profile?.family ?? "" };
  const [d, setD] = useState({ name: "", ...orig });
  const [typed, setTyped] = useState(template); // модель вписывается, а не выбирается
  const [named, setNamed] = useState(false); // имя правил пользователь
  const [error, setError] = useState("");
  const choose = (model: string) => setD((x) => ({ ...x, model, name: named ? x.name : autoName(model, profiles) }));

  let problem = profile ? "" : nameProblem(d.name, profiles);
  // Без модели claude берёт свою по умолчанию: такой профиль можно оставить, но не создать.
  if (!problem && !d.model.trim() && (!profile || orig.model)) problem = " ";

  const submit = async () => {
    setError("");
    try {
      const family = template ? await resolveFamily(backend, d, orig) : d.family.trim() || "claude";
      if (!family) {
        setError(FAMILY_UNKNOWN);
        return;
      }
      if (editing !== undefined) {
        onSave(fieldEdits(editing, FIELDS, { model: d.model, family }, orig), editing);
        return;
      }
      const name = d.name.trim();
      onSave([setKey(["profiles", name], { kind: "claude_sub", lane: "paid", family, model: d.model.trim() })], name);
    } catch (err) {
      setError(errText(err));
    }
  };

  return (
    <form
      aria-label={title}
      className="profile-form"
      onSubmit={(e) => {
        e.preventDefault();
        // Неактивная кнопка Save не даёт отправить форму и клавишей Enter.
        if (!problem) void submit();
      }}
    >
      {!template && (
        <label>
          Model{" "}
          <select
            value={typed ? OTHER : d.model}
            onChange={(e) => {
              const other = e.target.value === OTHER;
              setTyped(other);
              choose(other ? "" : e.target.value);
            }}
          >
            {!orig.model && <option value="">{profile ? "The default of claude" : "Choose a model"}</option>}
            {orig.model && !MODELS.some(([id]) => id === orig.model) && <option value={orig.model}>{orig.model}</option>}
            {MODELS.map(([id, text]) => (
              <option key={id} value={id}>
                {text}
              </option>
            ))}
            <option value={OTHER}>Other…</option>
          </select>
        </label>
      )}
      {typed && (
        <label>
          Model name <input value={d.model} onChange={(e) => choose(e.target.value)} placeholder={template ? "" : "claude-opus-5-5"} />
        </label>
      )}
      {(!profile || template) && (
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
                    setD((x) => ({ ...x, name: e.target.value }));
                  }}
                />
              </label>
            )}
            {template && (
              <label>
                Family <input value={d.family} onChange={(e) => setD((x) => ({ ...x, family: e.target.value }))} placeholder="From the model name" />
              </label>
            )}
          </div>
        </details>
      )}
      {error && <p className="error">{error}</p>}
      {problem.trim() && <p className="error">{problem}</p>}
      <div className="actions">
        <button type="submit" disabled={!!problem}>
          Save
        </button>{" "}
        <button type="button" onClick={onCancel}>
          Cancel
        </button>
      </div>
    </form>
  );
}
