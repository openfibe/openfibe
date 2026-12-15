// Раздел «Toolchain» (swarm-any-language 5.2, спека project-toolchain): набор
// инструментов проекта и откуда он взят либо почему его нет; явный набор пишется
// ключом toolchain в .fibe/profiles.yaml проекта целиком (слой заменяет ключ).
import { useState } from "react";
import type { app, config } from "../api/models";
import { delKey, setKey, type Edit } from "./SettingsScreen";

const NAMES = ["go", "node", "python", "rust", "custom"];

// Поля-списки — по значению на строку: запятая встречается внутри команд и шаблонов.
const LISTS = ["tests", "deps", "commands", "env"] as const;
const TEXTS = ["check", "setup", "test_hint"] as const;
type Field = (typeof LISTS)[number] | (typeof TEXTS)[number];

const TITLES: Record<Field, string> = {
  check: "Check command",
  tests: "Test file patterns",
  setup: "Setup command",
  deps: "Dependency directories",
  commands: "Candidate commands",
  env: "Candidate command environment",
  test_hint: "Test hint for models",
};

const split = (v: string) =>
  v
    .split("\n")
    .map((x) => x.trim())
    .filter(Boolean);

function draftOf(tc: config.ToolchainConfig | null | undefined): Record<string, string> {
  const d: Record<string, string> = { name: tc?.name ?? "" };
  for (const k of TEXTS) d[k] = tc?.[k] ?? "";
  for (const k of LISTS) d[k] = (tc?.[k] ?? []).join("\n");
  d.serial = tc?.serial ? "true" : "";
  return d;
}

// toolchainOf — значение ключа toolchain из черновика: только заданные поля.
export function toolchainOf(d: Record<string, string>): Record<string, unknown> {
  const out: Record<string, unknown> = { name: d.name };
  for (const k of TEXTS) if (d[k].trim()) out[k] = d[k].trim();
  for (const k of LISTS) if (split(d[k]).length) out[k] = split(d[k]);
  if (d.serial) out.serial = true;
  return out;
}

export function ToolchainSection({ s, save }: { s: app.Settings; save: (edits: Edit[]) => Promise<boolean> }) {
  const d = s.Config;
  const own = d.Repo.Values?.toolchain;
  const orig = draftOf(own);
  const [draft, setDraft] = useState(orig);
  const changed = JSON.stringify(draft) !== JSON.stringify(orig);
  const custom = draft.name === "custom";
  const missing = custom && (!draft.check.trim() || !split(draft.tests).length);
  const edits: Edit[] = draft.name ? [setKey(["toolchain"], toolchainOf(draft))] : own ? [delKey(["toolchain"])] : [];
  const field = (k: Field) => {
    const props = { value: draft[k], placeholder: draft.name && !custom ? "from the toolchain" : "" };
    const list = (LISTS as readonly string[]).includes(k);
    return (
      <label key={k}>
        {TITLES[k]}{" "}
        {list ? (
          <textarea {...props} rows={Math.max(2, draft[k].split("\n").length)} spellCheck={false} onChange={(e) => setDraft({ ...draft, [k]: e.target.value })} />
        ) : (
          <input {...props} onChange={(e) => setDraft({ ...draft, [k]: e.target.value })} />
        )}
      </label>
    );
  };
  return (
    <section aria-label="Toolchain" className="settings-toolchain">
      <h3>Toolchain</h3>
      {s.Toolchain ? (
        <p>
          The swarm uses <code>{s.Toolchain}</code>.
        </p>
      ) : (
        <p className="error">{s.ToolchainError || "The project has no toolchain."}</p>
      )}
      {/* Набор определился сам — выбирать нечего (settings-autofill). */}
      <details open={!s.Toolchain || !!own}>
        <summary>Set by hand</summary>
        <div className="profile-advanced">
          <p className="muted">
            Without an explicit toolchain it comes from the one manifest in the project root (go.mod, package.json, pyproject.toml, Cargo.toml). Written to{" "}
            {d.Repo.File.Path}.
          </p>
          <label>
            Toolchain{" "}
            <select value={draft.name} onChange={(e) => setDraft({ ...draft, name: e.target.value })}>
              <option value="">From the manifest</option>
              {NAMES.map((n) => (
                <option key={n} value={n}>
                  {n}
                </option>
              ))}
            </select>
          </label>
          {draft.name && (
            <>
              <p className="muted">Patterns, directories, commands and environment variables: one per line.</p>
              {field("check")}
              {field("tests")}
              {field("setup")}
              {field("deps")}
              {field("commands")}
              {field("env")}
              {field("test_hint")}
              <label>
                <input type="checkbox" checked={!!draft.serial} onChange={(e) => setDraft({ ...draft, serial: e.target.checked ? "true" : "" })} /> Project commands run one at a time
              </label>
            </>
          )}
          {missing && <p className="error">A custom toolchain needs a check command and test file patterns.</p>}
          <button type="button" disabled={!changed || missing || edits.length === 0} onClick={() => void save(edits)}>
            Save toolchain
          </button>
        </div>
      </details>
    </section>
  );
}
