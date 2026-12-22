// Карточка прогона роя в ленте (спека chat-swarm): подтверждение с правкой задачи
// и цены, ход прогона, итог из отчёта и применение результата.
import { useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { Timing } from "./Timing";
import { useBackend } from "../api/backend";
import type { chat, history, run, runs } from "../api/models";
import { duration, gateText, known, runNodes } from "../agents/tree";
import { STATE_TEXT } from "../components/AgentsPanel";
import { AuthorAttempts } from "../runs/AuthorAttempts";
import { reviewText } from "../runs/format";
import type { SessionView } from "../chat/session";

export const SLIDERS: { value: string; label: string }[] = [
  { value: "cheap", label: "Cheap" },
  { value: "balanced", label: "Balanced" },
  { value: "quality", label: "Power" },
];

// READY — статусы с победителем: только их можно применить.
const READY = ["READY_FOR_REVIEW", "READY_FOR_REVIEW_UNJUDGED"];

// OpenRun открывает прогон справа; show — метка кандидата, чей диф показать.
export type OpenRun = (taskID: string, show?: string) => void;

const HEAD: Record<string, string> = {
  proposed: "waiting for your confirmation",
  rejected: "declined",
  queued: "waiting for its turn",
  trying: "trying the toolchain",
  running: "running",
  finished: "finished",
  failed: "failed",
  interrupted: "interrupted",
};

// paidCalls — «N paid call(s)».
export const paidCalls = (n: number) => `${n} paid call${n === 1 ? "" : "s"}`;

const reason = (e: unknown) => (e instanceof Error ? e.message : String(e));

function TestAuthor({ view, slider, reserve }: { view: SessionView; slider: string; reserve: string }) {
  const author = view.swarm.TestAuthors?.[slider];
  if (!author) return null;
  const lane = view.swarm.ReserveLanes?.[reserve];
  const why = !reserve ? "no chat model selected" : !lane ? "profile missing" : lane === "api" ? "API profile" : "";
  return (
    <p className="muted">
      Test author {author} (paid) · {why ? "Fallback unavailable — " + why : "One fallback on " + reserve + " (" + lane + ") for creation or correction"}
    </p>
  );
}

export function SwarmCard({ run, view, onOpenRun }: { run: history.Run; view: SessionView; onOpenRun?: OpenRun }) {
  const dirty = run.Dirty ?? [];
  const ended = run.State === "finished" || run.State === "failed" || run.State === "interrupted";
  // Статус — только из отчёта законченного прогона. У прерванного — его состояние:
  // прерванный повтор выбора судьи хранит статус прежнего отчёта.
  const badge = run.State === "finished" ? run.Status : HEAD[run.State] ?? run.State;
  return (
    <section className={`card swarm-card state-${run.State}`} aria-label={`Swarm run #${run.ID}`}>
      <h3>
        Swarm run #{run.ID} · <span className="badge">{badge}</span>
      </h3>
      {!ended && run.State !== "proposed" && run.State !== "rejected" && <TestAuthor view={view} slider={run.Slider} reserve={run.ReserveModel} />}
      {dirty.length > 0 && (run.State === "proposed" || run.State === "queued" || run.State === "trying" || run.State === "running") && (
        <div className="notice">
          <p>The swarm starts from the commit without your uncommitted changes:</p>
          <ul aria-label="Uncommitted files">
            {dirty.map((f) => (
              <li key={f}>{f}</li>
            ))}
          </ul>
        </div>
      )}
      {run.State === "proposed" ? (
        <Proposed run={run} view={view} />
      ) : (
        <details className="swarm-task" open={run.State !== "finished"}>
          <summary>Task</summary>
          <p className="run-text">{run.Task}</p>
        </details>
      )}
      {run.State === "rejected" && run.Error && <p className="notice">{run.Error}</p>}
      {run.State === "queued" && <Queued run={run} view={view} />}
      {run.State === "trying" && <Trying run={run} view={view} />}
      {run.State === "running" && <Running run={run} view={view} />}
      {view.follow?.Results?.filter((r) => r.RunID === run.ID).map((r) => (
        <details key={r.Commit}>
          <summary>Direct recovery · {r.Profile} · {paidCalls(r.Calls)} · {r.Commit.slice(0, 12)}</summary>
          <p>{r.Item}</p><code>{r.Commit}</code>
          <p>Core gate {r.Passed ? "passed" : "failed"}</p><pre>{r.Output}</pre>
          {!!r.Tests?.length && <p>Changed tests: {r.Tests.join(", ")}</p>}
        </details>
      ))}
      {ended && <Ended run={run} view={view} onOpenRun={onOpenRun} />}
    </section>
  );
}

function Proposed({ run, view }: { run: history.Run; view: SessionView }) {
  const backend = useBackend();
  const id = view.session.ID;
  const [task, setTask] = useState(run.Task);
  const [slider, setSlider] = useState(run.Slider);
  const [edited, setEdited] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [declining, setDeclining] = useState(false);
  const [comment, setComment] = useState("");
  // Набор предложен вместе с задачей: поля набора правятся на карточке (swarm-unknown-toolchain).
  const p = proposalOf(view, run.ID);
  const [draft, setDraft] = useState(() => draftOf(p?.Toolchain));
  const [tcEdited, setTcEdited] = useState(false);
  const shownTc = JSON.stringify(toolchainOf(draftOf(p?.Toolchain)));
  const tcDirty = !!p && JSON.stringify(toolchainOf(draft)) !== shownTc;
  useEffect(() => {
    if (!tcEdited) setDraft(draftOf(p?.Toolchain));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [shownTc]);
  // Поля снова совпали с набором ядра (правка записана): дальше они следуют за ним.
  useEffect(() => {
    if (!tcDirty) setTcEdited(false);
  }, [tcDirty]);
  // Чужая правка (ядро, повтор после смены HEAD) видна, пока пользователь не правил сам.
  useEffect(() => {
    if (edited) return;
    setTask(run.Task);
    setSlider(run.Slider);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [run.Task, run.Slider]);

  const cap = view.swarm.Ceilings?.[slider];
  // Причина недоступности роя относится к кнопке пользователя и прогонам без набора:
  // карточку с набором она не блокирует.
  const unavailable = p ? "" : view.swarm.Unavailable;
  const act = async (f: () => Promise<void>) => {
    setBusy(true);
    setError("");
    try {
      await f();
    } catch (e) {
      setError(reason(e));
    } finally {
      setBusy(false);
    }
  };
  // Задача и цена пишутся перед любым запуском: прогон идёт с тем, что на карточке.
  const saveEdits = async () => {
    if (task !== run.Task || slider !== run.Slider) await backend.chat.EditSwarm(id, run.ID, task, slider);
  };
  const accept = () =>
    act(async () => {
      await saveEdits();
      await backend.chat.AcceptSwarmToolchain(id, run.ID);
    });
  const start = () =>
    act(async () => {
      await saveEdits();
      if (p && tcDirty) await backend.chat.EditSwarmToolchain(id, run.ID, toolchainOf(draft));
      await backend.chat.ConfirmSwarm(id, run.ID);
    });
  return (
    <>
      {run.Reason && <p className="swarm-reason">{run.Reason}</p>}
      <textarea
        aria-label="Swarm task"
        className="swarm-task-edit"
        rows={4}
        value={task}
        onChange={(e) => {
          setTask(e.target.value);
          setEdited(true);
        }}
      />
      <div role="radiogroup" aria-label="Run price" className="segmented">
        {SLIDERS.map((s) => {
          const c = view.swarm.Ceilings?.[s.value];
          return (
            <label key={s.value}>
              <input
                type="radio"
                name={`price-${view.session.ID}-${run.ID}`}
                checked={slider === s.value}
                onChange={() => {
                  setSlider(s.value);
                  setEdited(true);
                }}
              />
              {s.label}
              {c !== undefined && <span className="cap"> ≤{c} paid</span>}
            </label>
          );
        })}
      </div>
      <TestAuthor view={view} slider={slider} reserve={view.session.Model} />
      <dl className="run-facts">
        <dt>Ceiling</dt>
        <dd>{cap === undefined ? "unknown" : `At most ${paidCalls(cap)}`}</dd>
        <dt>Base commit</dt>
        <dd>
          <code title={run.Base}>{run.Base.slice(0, 7)}</code>
        </dd>
      </dl>
      {p && (
        <ToolchainEditor
          run={run}
          p={p}
          draft={draft}
          dirty={tcDirty}
          onChange={(d) => {
            setDraft(d);
            setTcEdited(true);
          }}
        />
      )}
      {p?.Trial && <TrialResult trial={p.Trial} />}
      {/* Почему прогон вернулся из очереди или с пробы. */}
      {run.Error && <p className="notice">{run.Error}</p>}
      {unavailable && <p className="notice">The swarm is unavailable: {unavailable}</p>}
      {error && (
        <p role="alert" className="error">
          {error}
        </p>
      )}
      <div className="card-actions">
        <button type="button" disabled={busy || !!unavailable || !task.trim() || (!!p?.Error && !tcDirty)} onClick={() => void start()}>
          {p ? "Try and run" : "Start swarm"}
        </button>
        {p?.CanAccept && !tcDirty && (
          <button type="button" disabled={busy || !task.trim()} onClick={() => void accept()}>
            Use anyway
          </button>
        )}
        {!declining && (
          <button type="button" disabled={busy} onClick={() => setDeclining(true)}>
            Decline…
          </button>
        )}
      </div>
      {declining && (
        <div className="card-actions">
          <input aria-label="Why decline" placeholder="Why (optional)" value={comment} onChange={(e) => setComment(e.target.value)} />
          <button type="button" disabled={busy} onClick={() => void act(() => backend.chat.RejectSwarm(id, run.ID, comment))}>
            Decline run
          </button>
        </div>
      )}
    </>
  );
}

// useAction — действие кнопки с ошибкой на карточке.
function useAction() {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const act = async <T,>(f: () => Promise<T>): Promise<T | undefined> => {
    setBusy(true);
    setError("");
    try {
      return await f();
    } catch (e) {
      setError(reason(e));
      return undefined;
    } finally {
      setBusy(false);
    }
  };
  const shown = error ? (
    <p role="alert" className="error">
      {error}
    </p>
  ) : null;
  return { act, busy, shown };
}

function Queued({ run, view }: { run: history.Run; view: SessionView }) {
  const backend = useBackend();
  const { act, busy, shown } = useAction();
  return (
    <>
      {shown}
      <div className="card-actions">
        <button type="button" disabled={busy} onClick={() => void act(() => backend.chat.StopSwarm(view.session.ID, run.ID))}>
          Cancel run
        </button>
      </div>
    </>
  );
}

// Trying — проба набора идёт: прогон остановить можно, как идущий.
function Trying({ run, view }: { run: history.Run; view: SessionView }) {
  const backend = useBackend();
  const { act, busy, shown } = useAction();
  const p = proposalOf(view, run.ID);
  return (
    <>
      <p role="status">Trying the toolchain…</p>
      {p && (
        <dl className="run-facts">
          <dt>Check</dt>
          <dd>
            <code className="wrap">{p.Gate}</code>
          </dd>
        </dl>
      )}
      {shown}
      <div className="card-actions">
        <button type="button" disabled={busy} onClick={() => void act(() => backend.chat.StopSwarm(view.session.ID, run.ID))}>
          Stop run
        </button>
      </div>
    </>
  );
}

function paidLine(n: number, cap: number | undefined): string {
  return cap === undefined ? `Paid calls: ${n}` : `Paid calls: ${n} of ${cap}`;
}

function Running({ run, view }: { run: history.Run; view: SessionView }) {
  const backend = useBackend();
  const { act, busy, shown } = useAction();
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, []);
  const p = view.swarm.Progress?.Run === run.ID ? view.swarm.Progress : null;
  const steps: run.Event[] = p?.Steps ?? [];
  const paid = steps.filter((s) => s.Kind === "paid_call").at(-1)?.PaidCalls ?? run.PaidCalls;
  const stage = steps.filter((s) => s.Kind === "stage_start").at(-1)?.Stage;
  const node = runNodes(view, view.recent).find((n) => n.run.ID === run.ID);
  const cands = (node?.rows ?? []).filter((a) => a.lens !== undefined);
  return (
    <>
      <dl className="run-facts">
        <dt>Now</dt>
        <dd>{stage ? `Step: ${stage}` : "Step: starting"}</dd>
        <dt>Cost</dt>
        <dd>{paidLine(paid, view.swarm.Ceilings?.[run.Slider])}</dd>
        <dt>Time</dt>
        <dd>{duration(run.StartedAt, "", now)}</dd>
      </dl>
      {p?.Generation?.map((g) => (
        <p key={g.Stand}>{g.Stand} · Model requests {g.Active}/{g.Limit} · Waiting for model {g.Waiting}</p>
      ))}
      <Timing value={p?.Timing} now={now} />
      {cands.length > 0 && (
        <ul className="agent-list" aria-label={`Candidates of swarm run ${run.ID}`}>
          {cands.map((a) => (
            <li key={a.key} className={`agent state-${a.state}`}>
              <span className="agent-label">{a.label}</span>
              {a.lens && <span className="agent-title"> {a.lens}</span>}
              <span className="agent-state"> {STATE_TEXT[a.state]}</span>
              {a.queue && <span className="agent-action"> {a.queue}</span>}
              {a.context.known && <span className="agent-context"> {a.context.label}</span>}
              {a.condensations ? <span className="agent-compactions"> compacted {a.condensations}×</span> : null}
              {a.gate && <span className="agent-gate"> {a.gate}</span>}
            </li>
          ))}
        </ul>
      )}
      {shown}
      <div className="card-actions">
        <button type="button" disabled={busy} onClick={() => void act(() => backend.chat.StopSwarm(view.session.ID, run.ID))}>
          Stop run
        </button>
      </div>
    </>
  );
}

// runRoot — корень, где лежит каталог прогона: копия чата или папка проекта.
export function runRoot(run: history.Run, fallback: string): string {
  const m = /^(.*)[/\\]\.fibe[/\\]runs[/\\][^/\\]+$/.exec(run.RunDir ?? "");
  return m ? m[1] : fallback;
}

function Ended({ run, view, onOpenRun }: { run: history.Run; view: SessionView; onOpenRun?: OpenRun }) {
  const backend = useBackend();
  const repo = runRoot(run, view.session.Repo);
  const { act, busy, shown } = useAction();
  const [applied, setApplied] = useState("");
  const [d, setD] = useState<runs.Detail | null>(null);
  const [loadError, setLoadError] = useState("");
  // Отчёт есть только у законченного или прерванного прогона с каталогом.
  const report = !!run.TaskID && (run.State !== "failed" || (!!run.RunDir && !!run.Status));
  useEffect(() => {
    setD(null);
    setLoadError("");
    if (!report) return;
    let live = true;
    backend.runs.Load(repo, run.TaskID).then(
      (x) => live && setD(x),
      (e) => live && setLoadError(reason(e)),
    );
    return () => {
      live = false;
    };
  }, [backend, repo, run.TaskID, run.State, run.Status, report]);

  const ready = run.State === "finished" && READY.includes(run.Status);
  const cands = d?.Candidates ?? [];
  const winner = cands.find((c) => c.Result.index === d?.Report.winner_index);
  const apply = async () => {
    setApplied("");
    const res = await act(() => backend.chat.ApplySwarm(view.session.ID, run.ID));
    if (res) setApplied(`Applied ${res.Branch} to the working copy: ${(res.Files ?? []).join(", ")}`);
  };
  return (
    <>
      {!!d?.Report?.generation?.length && (
        <details>
          <summary>Model request history</summary>
          {d.Report.generation.map((g, i) => (
            <div key={i}>{g.Time} · {g.Stand} · {g.Role} #{g.Request} {g.State} · {g.Active}/{g.Limit} active · {g.Waiting} waiting</div>
          ))}
        </details>
      )}
      <Timing value={d?.Report?.timing} />
      <dl className="run-facts">
        <dt>Cost</dt>
        <dd>{paidLine(run.PaidCalls, view.swarm.Ceilings?.[run.Slider])}</dd>
        {known(run.StartedAt) && (
          <>
            <dt>Time</dt>
            <dd>{duration(run.StartedAt, run.EndedAt, Date.now())}</dd>
          </>
        )}
        {ready && (
          <>
            <dt>Branch</dt>
            <dd>
              <code>fibe/{run.TaskID}</code>
            </dd>
          </>
        )}
      </dl>
      {run.Error && <p className={`notice${run.State === "failed" ? " error" : ""}`}>{run.Error}</p>}
      {run.State === "interrupted" && run.RunDir && (
        <p className="muted">
          Artifacts: <code>{run.RunDir}</code>
        </p>
      )}
      <AuthorAttempts author={d?.Report.test_author} />
      {loadError && <p className="notice">Cannot read the run: {loadError}</p>}
      {winner && <p>{`Winner: ${winner.Label}${winner.Result.lens ? ` (${winner.Result.lens})` : ""}`}</p>}
      {cands.length > 0 && (
        <ul className="swarm-cands" aria-label={`Candidates of swarm run ${run.ID}`}>
          {cands.map((c) => (
            <li key={c.Label}>
              <button type="button" className="link" onClick={() => onOpenRun?.(run.TaskID, c.Label)}>
                {c.Label}
              </button>
              {c.Result.lens ? ` ${c.Result.lens}` : ""} · {gateText(c.Result)}
            </li>
          ))}
        </ul>
      )}
      {d?.Report.judge && <p>Judge: {d.Report.judge.verdict}</p>}
      {(d?.Report.reviews ?? []).length > 0 && (
        <ul className="swarm-cands" aria-label={`Reviewers of swarm run ${run.ID}`}>
          {(d?.Report.reviews ?? []).map((r) => (
            <li key={r.profile}>{`${r.profile}: ${reviewText(r)}`}</li>
          ))}
        </ul>
      )}
      {shown}
      {applied && (
        <p role="status" className="notice">
          {applied}
        </p>
      )}
      <div className="card-actions">
        {winner && (
          <button type="button" onClick={() => onOpenRun?.(run.TaskID, winner.Label)}>
            Show winner diff
          </button>
        )}
        {report && (run.State !== "failed" || !!d?.Report) && (
          <button type="button" onClick={() => onOpenRun?.(run.TaskID, undefined)}>
            Open run
          </button>
        )}
        {ready && !view.cleanup?.Removed && (
          <button type="button" disabled={busy} onClick={() => void apply()}>
            Apply to working copy
          </button>
        )}
        {run.State === "finished" && run.Status === "JUDGE_UNAVAILABLE" && (
          <button type="button" disabled={busy} onClick={() => void act(() => backend.chat.ReselectSwarm(view.session.ID, run.ID))}>
            Retry the pick (paid call)
          </button>
        )}
      </div>
    </>
  );
}

// proposalOf — данные карточки прогона с предложенным набором; undefined — набора нет.
function proposalOf(view: SessionView, runID: number): chat.SwarmProposal | undefined {
  return view.swarm.Proposals?.[String(runID) as `${number}`];
}

// Draft — поля набора, как они стоят на экране: списки — по одному значению на строку
// (запятая встречается внутри команд и шаблонов), срок — число минут текстом.
interface Draft {
  check: string;
  tests: string;
  setup: string;
  deps: string;
  commands: string;
  env: string;
  test_hint: string;
  serial: boolean;
  minutes: string;
}

function draftOf(tc: chat.SwarmToolchain | undefined): Draft {
  const lines = (l: string[] | null | undefined) => (l ?? []).join("\n");
  return {
    check: tc?.check ?? "", tests: lines(tc?.tests), setup: tc?.setup ?? "", deps: lines(tc?.deps), commands: lines(tc?.commands),
    env: lines(tc?.env), test_hint: tc?.test_hint ?? "", serial: !!tc?.serial, minutes: tc?.gate_timeout_min ? String(tc.gate_timeout_min) : "",
  };
}

const lines = (v: string) =>
  v
    .split("\n")
    .map((x) => x.trim())
    .filter(Boolean);

// toolchainOf — набор из полей: целиком, только заданные значения.
function toolchainOf(d: Draft): chat.SwarmToolchain {
  const tc: chat.SwarmToolchain = {};
  if (d.check.trim()) tc.check = d.check.trim();
  if (lines(d.tests).length) tc.tests = lines(d.tests);
  if (d.setup.trim()) tc.setup = d.setup.trim();
  if (lines(d.deps).length) tc.deps = lines(d.deps);
  if (lines(d.commands).length) tc.commands = lines(d.commands);
  if (lines(d.env).length) tc.env = lines(d.env);
  if (d.test_hint.trim()) tc.test_hint = d.test_hint.trim();
  if (d.serial) tc.serial = true;
  const m = Math.trunc(Number(d.minutes));
  if (m > 0) tc.gate_timeout_min = m;
  return tc;
}

// Area — поле, растущее по тексту: команда видна целиком, с переносом строк.
function Area({ label, value, onChange }: { label: string; value: string; onChange: (v: string) => void }) {
  const id = useId();
  const ref = useRef<HTMLTextAreaElement>(null);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${el.scrollHeight}px`;
  }, [value]);
  return (
    <div className="tc-field">
      <label htmlFor={id}>{label}</label>
      <textarea id={id} ref={ref} rows={1} spellCheck={false} value={value} onChange={(e) => onChange(e.target.value)} />
    </div>
  );
}

const plural = (n: number, one: string, many: string) => (n === 1 ? one : many);

function ToolchainEditor({ run, p, draft, dirty, onChange }: { run: history.Run; p: chat.SwarmProposal; draft: Draft; dirty: boolean; onChange: (d: Draft) => void }) {
  const set = (k: keyof Draft) => (v: string) => onChange({ ...draft, [k]: v });
  const minutesId = useId();
  const unprotected = p.UnprotectedSample ?? [];
  return (
    <section className="swarm-toolchain" aria-label={`Toolchain of swarm run ${run.ID}`}>
      <h4>Toolchain</h4>
      <p className="muted">The model proposed these commands. Nothing runs until you confirm; the check is tried on a clean copy of the base commit first.</p>
      {p.GateFromConfig && (
        <p>
          The check that runs: <code className="wrap">{p.Gate}</code> (from gate_cmd in the config; the check command below is not used)
        </p>
      )}
      {p.Error && (
        <p role="alert" className="error">
          The toolchain cannot be used: {p.Error}
        </p>
      )}
      <Area label="Check command" value={draft.check} onChange={set("check")} />
      <Area label="Setup command" value={draft.setup} onChange={set("setup")} />
      <Area label="Test file patterns" value={draft.tests} onChange={set("tests")} />
      {(p.Tests ?? []).length > 0 && (
        <>
          <ul className="swarm-cands" aria-label="Test files by pattern">
            {(p.Tests ?? []).map((t) => (
              <li key={t.Pattern}>
                {t.Pattern} · {t.Files} {plural(t.Files, "file", "files")}
              </li>
            ))}
          </ul>
          {dirty && <p className="muted">The counts are for the saved patterns; they update when you try the toolchain.</p>}
        </>
      )}
      <Area label="Dependency directories" value={draft.deps} onChange={set("deps")} />
      <Area label="Candidate commands" value={draft.commands} onChange={set("commands")} />
      <Area label="Candidate command environment" value={draft.env} onChange={set("env")} />
      <Area label="Test hint for models" value={draft.test_hint} onChange={set("test_hint")} />
      <div className="tc-field">
        <label htmlFor={minutesId}>Time limit, minutes</label>
        <input id={minutesId} type="number" min={0} value={draft.minutes} placeholder="as the run" onChange={(e) => onChange({ ...draft, minutes: e.target.value })} />
      </div>
      <label className="tc-serial">
        <input type="checkbox" checked={draft.serial} onChange={(e) => onChange({ ...draft, serial: e.target.checked })} />
        Project commands run one at a time
      </label>
      {p.Unprotected > 0 && (
        <div className="warning">
          <p>
            {p.Unprotected} {plural(p.Unprotected, "file looks like a test but matches", "files look like tests but match")} no pattern, so the candidates may change{" "}
            {plural(p.Unprotected, "it", "them")}:
          </p>
          <ul aria-label="Unprotected files">
            {unprotected.map((f) => (
              <li key={f}>{f}</li>
            ))}
          </ul>
          {p.Unprotected > unprotected.length && <p>and {p.Unprotected - unprotected.length} more</p>}
        </div>
      )}
      {p.OpenNetwork && <p className="warning">Candidates' commands can reach the network: the swarm sandbox is off.</p>}
    </section>
  );
}

const STEP_NAME: Record<string, string> = { deps: "dependency directories", setup: "setup", check: "check" };

// TrialResult — неудачная проба: шаг, код или срок, конец вывода.
function TrialResult({ trial }: { trial: chat.SwarmTrial }) {
  const name = STEP_NAME[trial.step ?? ""] ?? trial.step ?? "step";
  let what: string;
  if (trial.error) what = `The trial could not be done: ${trial.error}`;
  else if (trial.step === "deps") what = "The dependency directories were refused before any command ran.";
  else if (trial.timed_out) what = `The ${name} timed out:`;
  else what = `The ${name} failed with code ${trial.exit_code ?? 0}:`;
  return (
    <section className="swarm-trial notice" aria-label="Trial of the toolchain">
      <p>
        {what} {trial.command && !trial.error && trial.step !== "deps" && <code className="wrap">{trial.command}</code>}
      </p>
      {trial.output && (
        <pre className="trial-output" aria-label="End of the output" tabIndex={0}>
          {trial.output}
        </pre>
      )}
    </section>
  );
}
