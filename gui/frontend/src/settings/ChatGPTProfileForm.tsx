// Форма модели ChatGPT (change codex-subscription 5.2): модель берётся списком у
// codex без обращения к модели, скрытых в списке нет — их имя вписывается; имя
// профиля подставляется по модели и живёт в «Advanced», семейство всегда gpt.
// Если codex не установлен или вход не выполнен, причина и повторная проверка.
import { useEffect, useState } from "react";
import { useBackend } from "../api/backend";
import type { codex, config } from "../api/models";
import { autoName, fieldEdits, nameProblem } from "./profileFields";
import { errText, setKey, type Edit, type Profiles } from "./SettingsScreen";

const OTHER = "\n"; // такого имени у модели не бывает

export function ChatGPTProfileForm({
  title,
  repo,
  profiles,
  name: editing,
  profile,
  onSave,
  onCancel,
}: {
  title: string;
  repo: string;
  profiles: Profiles;
  name?: string;
  profile?: config.Profile;
  onSave: (edits: Edit[], name: string) => void;
  onCancel: () => void;
}) {
  const backend = useBackend();
  const [models, setModels] = useState<codex.Model[]>([]);
  const [failed, setFailed] = useState("");
  const [busy, setBusy] = useState(true);
  const [d, setD] = useState({ name: "", model: profile?.model ?? "" });
  const [typed, setTyped] = useState(false); // имя модели вписывается вручную
  const [named, setNamed] = useState(false); // имя правил пользователь
  const choose = (model: string) => setD((x) => ({ ...x, model, name: named ? x.name : autoName(model, profiles) }));

  // reload — список моделей у codex; причина отказа (например вход) видна как есть.
  const reload = () => {
    setFailed("");
    setBusy(true);
    backend.settings
      .CodexModels(repo, editing ?? "")
      .then((list) => setModels(list ?? []))
      .catch((err) => setFailed(errText(err)))
      .finally(() => setBusy(false));
  };
  useEffect(reload, []); // eslint-disable-line react-hooks/exhaustive-deps

  let problem = profile ? "" : nameProblem(d.name, profiles);
  // Без модели codex берёт свою по умолчанию, но новый профиль без имени не создают.
  if (!problem && !d.model.trim() && (!profile || profile.model)) problem = " ";

  const original = {
    model: profile?.model ?? "",
    codex_sandbox: profile?.codex_sandbox ?? "",
    codex_approval_policy: profile?.codex_approval_policy ?? "",
  };
  const [sandbox, setSandbox] = useState(original.codex_sandbox);
  const [approval, setApproval] = useState(original.codex_approval_policy);
  const submit = () => {
    if (editing !== undefined) {
      onSave(fieldEdits(editing, ["model", "codex_sandbox", "codex_approval_policy"] as const,
        { model: d.model, codex_sandbox: sandbox, codex_approval_policy: approval }, original), editing);
      return;
    }
    const name = d.name.trim();
    onSave([setKey(["profiles", name], { kind: "codex_sub", lane: "paid", family: "gpt", model: d.model.trim(),
      ...(sandbox && { codex_sandbox: sandbox }), ...(approval && { codex_approval_policy: approval }) })], name);
  };

  return (
    <form
      aria-label={title}
      className="profile-form"
      onSubmit={(e) => {
        e.preventDefault();
        // Неактивная кнопка Save не даёт отправить форму и клавишей Enter.
        if (!problem) submit();
      }}
    >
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
          {!profile?.model && <option value="">{profile ? "The default of codex" : "Choose a model"}</option>}
          {!!profile?.model && !models.some((m) => m.ID === profile.model) && <option value={profile.model}>{profile.model}</option>}
          {models.map((m) => (
            <option key={m.ID} value={m.ID}>
              {m.Name || m.ID}
            </option>
          ))}
          <option value={OTHER}>Other…</option>
        </select>
      </label>
      {typed && (
        <label>
          Model name <input value={d.model} onChange={(e) => choose(e.target.value)} placeholder="gpt-6" />
        </label>
      )}
      {!profile && (
        <details>
          <summary>Advanced</summary>
          <div className="profile-advanced">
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
          </div>
        </details>
      )}
      <fieldset>
        <legend>Codex orchestrator only</legend>
        <label>Native sandbox
          <select value={sandbox} onChange={(e) => setSandbox(e.target.value)}>
            <option value="">Default (read-only)</option>
            <option value="read-only">Read-only (require server confirmation)</option>
          </select>
        </label>
        <label>Native approval policy
          <select value={approval} onChange={(e) => setApproval(e.target.value)}>
            <option value="">Default (never)</option>
            <option value="never">Never</option>
            <option value="on-request">On request</option>
          </select>
        </label>
        <p className="muted">OpenFibe tools handle edits and commands under chat permissions. Swarm settings stay unchanged. Explicit settings require a compatible Codex server.</p>
        {approval === "on-request" && <p role="alert">Warning: Codex may request elevated access. OpenFibe rejects native escalation. Use chat approvals for commands.</p>}
      </fieldset>
      {busy && <p className="muted">Asking codex for its models…</p>}
      {failed && <p className="error">{failed}</p>}
      {problem.trim() && <p className="error">{problem}</p>}
      <div className="actions">
        <button type="submit" disabled={!!problem}>
          Save
        </button>{" "}
        <button type="button" onClick={onCancel}>
          Cancel
        </button>
        {failed && (
          <button type="button" onClick={reload}>
            Retry
          </button>
        )}
      </div>
    </form>
  );
}
