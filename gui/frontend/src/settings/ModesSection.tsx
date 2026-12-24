// Режимы (спека app-settings «Режимы»): Cheap, Balanced, Power рядом, параметры
// раздела modes, платные вызовы режима и сброс к умолчаниям. Те же пределы и
// правило чужого семейства, что у ядра (config.validateModes), проверяются до записи.
import { EffortSelect, effortLevels, useCodexEfforts } from "../components/Effort";
import { useMemo, useState } from "react";
import type { config } from "../api/models";
import { SLIDERS } from "../swarm/SwarmCard";
import { delKey, label, names, setKey, type Edit, type Profiles } from "./SettingsScreen";

// Пределы параметров режима — как в internal/core/config/modes.go.
const CANDIDATES = [1, 8];
const PAID_CALLS = [4, 8];
const MAX_REVIEWERS = 3;

// Параметры режима, которые у него есть (modeParams в ядре).
const PARAMS: Record<string, string[]> = {
  cheap: ["local", "paid", "candidates", "orchestrator", "planner"],
  balanced: ["local", "paid", "candidates", "max_paid_calls", "probes", "orchestrator", "reviewers", "judge", "planner", "test_author"],
  quality: ["local", "paid", "candidates", "max_paid_calls", "orchestrator", "reviewers", "judge", "planner", "test_author"],
};

type Efforts = Record<string, string[] | undefined | null>;

export function ModesSection({
  repo,
  efforts,
  modes,
  profiles,
  set,
  version,
  saveGlobal,
}: {
  repo: string;
  efforts?: Efforts | null;
  modes: config.Mode[];
  profiles: Profiles;
  set: string[];
  version: string;
  saveGlobal: (edits: Edit[]) => Promise<boolean>;
}) {
  const targets = useMemo(() => Object.entries(profiles).flatMap(([name, p]) =>
    p?.kind === "codex_sub" && efforts?.[name] ? [{ name, program: p.program, model: p.model ?? "" }] : []
  ), [profiles, efforts]);
  const catalog = useCodexEfforts(repo, targets);
  const levels = (name: string) => effortLevels(efforts?.[name], catalog[name]);
  return (
    <section aria-label="Modes" className="settings-modes">
      <h3>Modes</h3>
      <p className="muted">Modes live in the global config only.</p>
      <div className="modes-row">
        {SLIDERS.map((sl) => {
          const m = modes.find((x) => x.name === sl.value);
          if (!m) return null;
          // Ключ с версией файла: после записи черновик берёт новые значения.
          return <ModeCard levels={levels} key={`${sl.value}-${version}`} title={sl.label} mode={m} profiles={profiles} isSet={set.includes(`modes.${sl.value}`)} saveGlobal={saveGlobal} />;
        })}
      </div>
    </section>
  );
}

function spends(m: config.Mode): string {
  if (m.name === "cheap") return "At most 1 paid call: the planner.";
  return `At most ${m.max_paid_calls} paid calls per task, the planner included; the rest go to the judge, probes, a paid candidate and escalation.`;
}

// reviewerProblems — почему список ревьюеров не годится (как config.validateModes).
function reviewerProblems(list: string[], profiles: Profiles, local: string): string[] {
  const out: string[] = [];
  const family = (n: string) => (profiles[n]?.family ?? "").trim().toLowerCase();
  const seen = new Map<string, string>();
  if (list.length > MAX_REVIEWERS) out.push(`At most ${MAX_REVIEWERS} reviewers.`);
  for (const r of list) {
    const p = profiles[r];
    const fam = family(r);
    if (!p) out.push(`Reviewer ${r} is not configured: untick it.`);
    else if (!fam) out.push(`Reviewer ${r} has no family: open it in Models and press Save.`);
    else if (fam === family(local)) out.push(`Reviewer ${r} is of the candidates' family ${p.family}: choose another family.`);
    else if (seen.has(fam)) out.push(`Reviewers ${seen.get(fam)} and ${r} are of the same family ${p.family}: keep one.`);
    else seen.set(fam, r);
  }
  return out;
}

// paidRoles — какие роли ведёт платная модель (ход роя в internal/core/run): судья и
// планировщик уходят с неё, как только заданы свои (spec run-modes «Роль без
// отдельного профиля»).
function paidRoles(name: string, d: Draft): string {
  const roles: string[] = [];
  if (!d.planner) roles.push("planner");
  if (name !== "cheap") {
    if (!d.judge) roles.push("judge");
    if (!d.test_author || d.test_author === d.paid) roles.push("test author");
    if (name === "quality") roles.push("extra candidate");
    roles.push("probes", "escalation");
  }
  return join(roles);
}

const join = (xs: string[]) => (xs.length < 2 ? xs.join("") : `${xs.slice(0, -1).join(", ")} and ${xs[xs.length - 1]}`);

type Draft = { local: string; paid: string; candidates: string; max_paid_calls: string; probes: string; orchestrator: string; judge: string; planner: string; test_author: string };

function AuthorHint({ draft: d, profiles, mode }: { draft: Draft; profiles: Profiles; mode: string }) {
  if (!d.test_author) {
    return <p className="muted">{mode === "balanced" ? "Local first, then the paid model if rejected." : "The paid model writes the test."} A local model can fix the test after the swarm.</p>;
  }
  const reserve = profiles[d.orchestrator];
  const unavailable = !reserve ? "no orchestrator set" : reserve.kind === "api" ? "API profiles cannot write swarm tests" : "";
  const paid = !unavailable && reserve?.lane === "paid" ? 2 : 1;
  return (
    <p className="muted">
      {d.test_author} (paid) writes the test first.{" "}
      {unavailable ? "CLI fallback unavailable — " + unavailable + ". " : "One fallback on " + d.orchestrator + " (" + reserve?.lane + ") for either creating or fixing the test. "}
      Up to {paid} of {d.max_paid_calls} paid calls. In chat the queued model is the fallback. Skipping test creation uses no calls.
    </p>
  );
}

function effortRoles(mode: string, d: Draft, reviewers: string[]) {
  const assignments: [string, string, string][] = [
    ["orchestrator", "Orchestrator", d.orchestrator],
    ["candidate", "Candidates", d.local],
    ["planner", "Planner", d.planner || d.paid],
  ];
  if (mode !== "cheap") {
    assignments.push(
      ["judge", "Judge", d.judge || d.paid],
      ["test_author", "Paid test author", d.test_author || d.paid],
      ["probe_author", "Probe author", d.paid],
      ["escalation", "Escalation", d.paid],
    );
    if (mode === "quality") assignments.push(["paid_candidate", "Extra candidate", d.paid]);
  }
  for (const name of reviewers) assignments.push(["reviewer/" + name, "Reviewer · " + name, name]);
  return assignments;
}

function ModeCard({
  levels,
  title,
  mode,
  profiles,
  isSet,
  saveGlobal,
}: {
  levels: (name: string) => string[];
  title: string;
  mode: config.Mode;
  profiles: Profiles;
  isSet: boolean;
  saveGlobal: (edits: Edit[]) => Promise<boolean>;
}) {
  const orig: Draft = {
    local: mode.local,
    paid: mode.paid ?? "",
    candidates: String(mode.candidates),
    max_paid_calls: String(mode.max_paid_calls),
    probes: mode.probes ?? "",
    orchestrator: mode.orchestrator ?? "",
    judge: mode.judge ?? "",
    planner: mode.planner ?? "",
    test_author: mode.test_author ?? "",
  };
  const [d, setD] = useState<Draft>(orig);
  const origReviewers = mode.reviewers ?? [];
  const [reviewers, setReviewers] = useState<string[]>(origReviewers);
  const params = PARAMS[mode.name] ?? [];
  const reviewed = params.includes("reviewers");
  const judged = params.includes("judge");
  const roles = paidRoles(mode.name, d);
  const put = (k: keyof Draft) => (e: { target: { value: string } }) => setD((x) => ({ ...x, [k]: e.target.value }));

  const problems: string[] = [];
  const inRange = (v: string, [lo, hi]: number[]) => /^[0-9]+$/.test(v) && Number(v) >= lo && Number(v) <= hi;
  if (!inRange(d.candidates, CANDIDATES)) problems.push(`Candidates must be from ${CANDIDATES[0]} to ${CANDIDATES[1]}.`);
  if (params.includes("max_paid_calls") && !inRange(d.max_paid_calls, PAID_CALLS)) problems.push(`Paid calls must be from ${PAID_CALLS[0]} to ${PAID_CALLS[1]}.`);
  // У cheap платный профиль только планирует: код он не проверяет.
  const fam = profiles[d.local]?.family;
  if (mode.name !== "cheap" && fam && fam === profiles[d.paid]?.family) {
    problems.push(`The candidates (${d.local}) and the paid model (${d.paid}) are both of family ${fam}: the judge must be of another family.`);
  }
  // Судья семейства кандидатов ядро не примет (config.validateModes); у планировщика
  // такого правила нет.
  if (judged && fam && d.judge && fam === profiles[d.judge]?.family) {
    problems.push(`The candidates (${d.local}) and the judge (${d.judge}) are both of family ${fam}: choose another family.`);
  }

  if (reviewed) problems.push(...reviewerProblems(reviewers, profiles, d.local));

  const edits: Edit[] = params
    .filter((p) => p !== "reviewers" && d[p as keyof Draft] !== orig[p as keyof Draft])
    .map((p) => {
      const v = d[p as keyof Draft];
      const key = ["modes", mode.name, p];
      if (!v) return delKey(key);
      return setKey(key, p === "candidates" || p === "max_paid_calls" ? Number(v) : v);
    });

  if (reviewed && reviewers.join("\n") !== origReviewers.join("\n")) {
    const key = ["modes", mode.name, "reviewers"];
    edits.push(reviewers.length > 0 ? setKey(key, reviewers) : delKey(key));
  }

  const [effort, setEffort] = useState(mode.effort ?? {});
  const initial = new Map(effortRoles(mode.name, orig, origReviewers).map(([role, , name]) => [role, name]));
  const assignments = effortRoles(mode.name, d, reviewers);
  const fields = assignments.map(([role, text, name]) => ({ role, text, name, options: levels(name) }))
    .filter(({ role, name, options }) => options.length > 0 || (initial.get(role) === name && mode.effort?.[role]));
  const selected: Record<string, string> = {};
  for (const { role, name, options } of fields) {
    const value = effort[role];
    // Обновившийся каталог не должен молча стереть настройку при сохранении другой роли.
    const unchanged = initial.get(role) === name && value === mode.effort?.[role];
    if (value && (unchanged || options.includes(value))) selected[role] = value;
  }
  for (const role of new Set([...Object.keys(mode.effort ?? {}), ...Object.keys(selected)])) {
    if (selected[role] === mode.effort?.[role]) continue;
    const key = ["modes", mode.name, "effort", role];
    edits.push(selected[role] ? setKey(key, selected[role]) : delKey(key));
  }

  const pick = (k: keyof Draft, text: string, options: string[], none?: string) => (
    <label>
      {text}{" "}
      <select value={d[k]} onChange={put(k)}>
        {none !== undefined && <option value="">{none}</option>}
        {d[k] && !options.includes(d[k]) && <option value={d[k]}>{d[k]} (missing)</option>}
        {options.map((n) => (
          <option key={n} value={n}>
            {label(profiles, n)}
          </option>
        ))}
      </select>
    </label>
  );

  return (
    <fieldset aria-label={title} className="mode-card">
      <h4>{title}</h4>
      <p className="muted">{spends(mode)}</p>
      {pick("local", "Candidates model", names(profiles, "free"))}
      {pick("paid", "Paid model", names(profiles, "paid"))}
      {roles && <p className="muted">Paid model runs: {roles}.</p>}
      <label>
        Candidates <input inputMode="numeric" value={d.candidates} onChange={put("candidates")} />
      </label>
      {params.includes("max_paid_calls") && (
        <label>
          Paid calls <input inputMode="numeric" value={d.max_paid_calls} onChange={put("max_paid_calls")} />
        </label>
      )}
      {params.includes("probes") && (
        <label>
          Probes{" "}
          <select value={d.probes} onChange={put("probes")}>
            <option value="auto">When the task needs them</option>
            <option value="always">Always</option>
          </select>
        </label>
      )}
      {pick("orchestrator", "Orchestrator", names(profiles), "Not set")}
      {judged && pick("judge", "Judge", names(profiles, "paid"), "Same as paid model")}
      {pick("planner", "Planner", names(profiles, "paid"), "Same as paid model")}
      {judged && pick("test_author", "Test author", names(profiles, "paid"), "Default")}
      {judged && <AuthorHint draft={d} profiles={profiles} mode={mode.name} />}
      {reviewed && (
        <fieldset aria-label="Reviewers" className="mode-reviewers">
          <legend>Reviewers</legend>
          <p className="muted">
            They read the winning patch and have no veto. Paid reviewers spend this mode's paid calls last, in the order you tick them. The task, the patch and the files they read go to the reviewer's service.
          </p>
          {[...names(profiles), ...origReviewers.filter((n) => !profiles[n])].map((n) => (
            <label key={n}>
              <input type="checkbox" checked={reviewers.includes(n)} onChange={() => setReviewers((x) => (x.includes(n) ? x.filter((y) => y !== n) : [...x, n]))} />{" "}
              {profiles[n] ? label(profiles, n) : `${n} (missing)`}
            </label>
          ))}
          {reviewers.length > 1 && <p className="muted">Order: {reviewers.join(", ")}</p>}
        </fieldset>
      )}
      {fields.length > 0 && (
        <fieldset className="mode-effort">
          <legend>Reasoning effort</legend>
          {fields.map(({ role, text, name, options }) => (
            <label key={role} title={name}>
              <span>{text}<span className="sr-only"> effort</span></span>
              <EffortSelect label={text + " effort"} levels={options} value={selected[role] ?? ""}
                onChange={(value) => setEffort((prev) => ({ ...prev, [role]: value }))} />
            </label>
          ))}
        </fieldset>
      )}
      {problems.map((p) => (
        <p key={p} className="error">
          {p}
        </p>
      ))}
      <button type="button" aria-label={`Save ${title}`} disabled={edits.length === 0 || problems.length > 0} onClick={() => void saveGlobal(edits)}>
        Save
      </button>{" "}
      <button type="button" aria-label={`Reset ${title}`} disabled={!isSet} onClick={() => void saveGlobal([delKey(["modes", mode.name])])}>
        Reset to defaults
      </button>
    </fieldset>
  );
}
