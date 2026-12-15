// Карточка прогона роя в ленте (спека chat-swarm): подтверждение с правкой задачи
// и цены, ход прогона, итог из отчёта и применение результата.
import { useEffect, useState } from "react";
import { useBackend } from "../api/backend";
import type { history, run, runs } from "../api/models";
import { duration, gateText, known, runNodes } from "../agents/tree";
import { STATE_TEXT } from "../components/AgentsPanel";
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
  running: "running",
  finished: "finished",
  failed: "failed",
  interrupted: "interrupted",
};

// paidCalls — «N paid call(s)».
export const paidCalls = (n: number) => `${n} paid call${n === 1 ? "" : "s"}`;

const reason = (e: unknown) => (e instanceof Error ? e.message : String(e));

export function SwarmCard({ run, view, onOpenRun }: { run: history.Run; view: SessionView; onOpenRun?: OpenRun }) {
  const ended = run.State === "finished" || run.State === "failed" || run.State === "interrupted";
  // Статус — только из отчёта законченного прогона. У прерванного — его состояние:
  // прерванный повтор выбора судьи хранит статус прежнего отчёта.
  const badge = run.State === "finished" ? run.Status : HEAD[run.State] ?? run.State;
  return (
    <section className={`card swarm-card state-${run.State}`} aria-label={`Swarm run #${run.ID}`}>
      <h3>
        Swarm run #{run.ID} · <span className="badge">{badge}</span>
      </h3>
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
      {run.State === "running" && <Running run={run} view={view} />}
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
  // Чужая правка (ядро, повтор после смены HEAD) видна, пока пользователь не правил сам.
  useEffect(() => {
    if (edited) return;
    setTask(run.Task);
    setSlider(run.Slider);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [run.Task, run.Slider]);

  const cap = view.swarm.Ceilings?.[slider];
  const unavailable = view.swarm.Unavailable;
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
  const start = () =>
    act(async () => {
      if (task !== run.Task || slider !== run.Slider) await backend.chat.EditSwarm(id, run.ID, task, slider);
      await backend.chat.ConfirmSwarm(id, run.ID);
    });
  const dirty = run.Dirty ?? [];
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
      <dl className="run-facts">
        <dt>Ceiling</dt>
        <dd>{cap === undefined ? "unknown" : `At most ${paidCalls(cap)}`}</dd>
        <dt>Base commit</dt>
        <dd>
          <code title={run.Base}>{run.Base.slice(0, 7)}</code>
        </dd>
      </dl>
      {dirty.length > 0 && (
        <div className="notice">
          <p>The swarm starts from the commit without your uncommitted changes:</p>
          <ul aria-label="Uncommitted files">
            {dirty.map((f) => (
              <li key={f}>{f}</li>
            ))}
          </ul>
        </div>
      )}
      {unavailable && <p className="notice">The swarm is unavailable: {unavailable}</p>}
      {error && (
        <p role="alert" className="error">
          {error}
        </p>
      )}
      <div className="card-actions">
        <button type="button" disabled={busy || !!unavailable || !task.trim()} onClick={() => void start()}>
          Start swarm
        </button>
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
      {cands.length > 0 && (
        <ul className="agent-list" aria-label={`Candidates of swarm run ${run.ID}`}>
          {cands.map((a) => (
            <li key={a.key} className={`agent state-${a.state}`}>
              <span className="agent-label">{a.label}</span>
              {a.lens && <span className="agent-title"> {a.lens}</span>}
              <span className="agent-state"> {STATE_TEXT[a.state]}</span>
              <span className="agent-context"> {a.context.known ? a.context.label : "context unknown"}</span>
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

function Ended({ run, view, onOpenRun }: { run: history.Run; view: SessionView; onOpenRun?: OpenRun }) {
  const backend = useBackend();
  const repo = view.session.Repo;
  const { act, busy, shown } = useAction();
  const [applied, setApplied] = useState("");
  const [d, setD] = useState<runs.Detail | null>(null);
  const [loadError, setLoadError] = useState("");
  // Отчёт есть только у законченного или прерванного прогона с каталогом.
  const report = !!run.TaskID && run.State !== "failed";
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
        {report && (
          <button type="button" onClick={() => onOpenRun?.(run.TaskID, undefined)}>
            Open run
          </button>
        )}
        {ready && (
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
