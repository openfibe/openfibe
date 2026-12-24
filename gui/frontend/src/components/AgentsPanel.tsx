// Панель агентов активного диалога (gui-agents-panel-history, design §5): верх — что
// работает или ждёт, история — законченное, новое сверху. Разбиение — в agents/tree.
import { useEffect, useMemo, useState } from "react";
import { Timing } from "../swarm/Timing";
import { useBackend } from "../api/backend";
import { calls, compact, duration, known, panelTree, runNodes, runTone, unrecorded, working, type AgentRow, type RequestRow, type RunRow } from "../agents/tree";
import { formatTokens } from "../chat/contextUse";
import type { chat, history } from "../api/models";
import type { SessionView } from "../chat/session";
import type { OpenRun } from "../swarm/SwarmCard";

// AGENTS_PANEL — ключ ui_state: видна ли панель (по умолчанию видна).
export const AGENTS_PANEL = "agents_panel";

export const STATE_TEXT: Record<AgentRow["state"], string> = {
  running: "working",
  waiting: "waiting for you",
  done: "finished",
  failed: "failed",
  stopped: "stopped",
  idle: "idle",
};

// Состояние прогона словами; у proposed — ожидание пользователя.
const RUN_TEXT: Record<string, string> = {
  proposed: "waiting for you",
  queued: "waiting for its turn",
  trying: "trying the toolchain",
  running: "running",
};

export const paidCalls = (n: number) => `${n} paid call${n === 1 ? "" : "s"}`;

export function workingAgents(view: SessionView): number {
  return working(view, runNodes(view));
}

export function AgentsPanel({ view, onOpenRun, task }: { view: SessionView; task?: chat.TaskPanel; onOpenRun?: OpenRun }) {
  // Дерево строится один раз на вид: панель перерисовывается на каждый чанк ответа и раз в секунду.
  const backend = useBackend();
  const recovery = view.follow?.Recovery;
  const nodes = useMemo(() => runNodes(view, view.recent), [view]);
  const tree = useMemo(() => panelTree(view, nodes), [view, nodes]);
  const [selected, setSelected] = useState("");
  // Длительность идущих агентов тикает раз в секунду.
  const [now, setNow] = useState(() => Date.now());
  const busy = working(view, nodes) > 0;
  useEffect(() => {
    if (!busy) return;
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [busy]);

  const toggle = (key: string) => setSelected((s) => (s === key ? "" : key));
  const sel = (key: string) => selected === key;
  const reviews = task?.Ready.Stages?.filter((s) => s.Reviewers?.some((r) => r.State === "running")) ?? [];
  const empty = !recovery && !reviews.length && !tree.active.request && tree.active.subs.length === 0 && tree.active.runs.length === 0;

  return (
    <aside className="agents" aria-label="Agents">
      <div className="agents-top">
        <Timing value={view.swarm.Progress?.Timing} now={now} />
        {view.local?.filter(a => ["working","checking","applying"].includes(a.State)).map(a =>
          <div key={a.Turn} className="agent">Local · {a.Profile} · {a.State} · {a.Responses} replies · {a.PaidCalls} paid</div> )}
        <ul className="agent-list" aria-label="Active agents">
          {recovery && <li className="agent">
            <strong>Direct recovery · #{recovery.RunID}</strong>
            <p>{recovery.Item}</p>
            <p>{recovery.Profile} · {paidCalls(recovery.Calls)}</p>
            <p>{view.follow?.Waiting || view.follow?.Reason || "Working in the chat copy"}</p>
            <button onClick={() => void backend.chat.Stop(view.session.ID)}>Stop recovery</button>
          </li>}
          {reviews.map((s) => (
            <li className="agent" key={s.ID}>
              <strong>Required review · {s.ID}</strong>
              {s.Reviewers?.map((r) => <div key={r.Name}>{r.Name} · {r.Model} · paid · {r.State}</div>)}
            </li>
          ))}
          {tree.active.request && (
            <li key={tree.active.request.key} className={`agent request agent-group state-${tree.active.request.state}`}>
              <ReqBody r={tree.active.request} now={now} sel={sel} toggle={toggle} />
              {sel(tree.active.request.key) && <Details view={view} a={tree.active.request} now={now} />}
              {tree.active.subs.length > 0 && (
                <ul className="agent-list nested" aria-label="Subagents">
                  {tree.active.subs.map((a) => (
                    <li key={a.key} className={`agent state-${a.state}`}>
                      <AgentBody a={a} now={now} sel={sel} toggle={toggle} />
                      {sel(a.key) && <Details view={view} a={a} now={now} />}
                    </li>
                  ))}
                </ul>
              )}
            </li>
          )}
          {tree.active.runs.map((r) => (
            <RunRow key={r.key} r={r} now={now} sel={sel} toggle={toggle} view={view} onOpenRun={onOpenRun} />
          ))}
        </ul>
        {empty && <p className="muted">Nothing is running</p>}
      </div>
      {tree.history.length > 0 && (
        <div className="agents-history">
          <h4 className="agents-finished">Finished</h4>
          <ul className="agent-list" aria-label="Finished">
            {tree.history.map((h) => {
              if (h.kind === "group")
                return (
                  <li key={h.request.key} className={`agent request agent-group state-${h.request.state}`}>
                    <ReqBody r={h.request} now={now} sel={sel} toggle={toggle} />
                    {sel(h.request.key) && <Details view={view} a={h.request} now={now} />}
                    {(h.subs.length > 0 || h.runs.length > 0) && (
                      <ul className="agent-list nested">
                        {h.subs.map((a) => (
                          <li key={a.key} className={`agent state-${a.state}`}>
                            <AgentBody a={a} now={now} sel={sel} toggle={toggle} />
                            {sel(a.key) && <Details view={view} a={a} now={now} />}
                          </li>
                        ))}
                        {h.runs.map((r) => (
                          <RunRow key={r.key} r={r} now={now} sel={sel} toggle={toggle} view={view} onOpenRun={onOpenRun} />
                        ))}
                      </ul>
                    )}
                  </li>
                );
              if (h.kind === "sub")
                return (
                  <li key={h.row.key} className={`agent state-${h.row.state}`}>
                    <AgentBody a={h.row} now={now} sel={sel} toggle={toggle} />
                    {sel(h.row.key) && <Details view={view} a={h.row} now={now} />}
                  </li>
                );
              return <RunRow key={h.row.key} r={h.row} now={now} sel={sel} toggle={toggle} view={view} onOpenRun={onOpenRun} />;
            })}
          </ul>
        </div>
      )}
      <Totals usage={view.usage} accounting={view.accounting} />
    </aside>
  );
}

// Totals — итог диалога по полосам: всегда на виду, вне прокрутки; обе полосы —
// колонками (имя, вызовы, токены); точные числа — в подсказке.
const tokenValue = (n: number | null) => n === null ? "?" : formatTokens(n);

function Totals({ usage, accounting }: Pick<SessionView, "usage" | "accounting">) {
  const totals = accounting?.Total;
  const reasons = Object.entries(totals?.Gaps ?? {}).map(([reason, n]) => `${reason.replaceAll("_", " ")} (${n})`);
  const limits = Object.keys(totals?.Limitations ?? {}).map((reason) =>
    reason === "opaque_cli" ? "hidden CLI requests" : reason.replaceAll("_", " "),
  );
  const known = (name: string) => name === "Paid" ? accounting?.Bands?.paid?.Known : accounting?.Bands?.free?.Known;
  const lane = (name: string, s: history.Spend) => (
    <p title={`${known(name)?.Input === false ? "?" : formatTokens(s.input_tokens)} in / ${known(name)?.Output === false ? "?" : formatTokens(s.output_tokens)} out`}>
      <span>{name}</span>
      <span>{calls(s.calls)}</span>
      <span>
        · {known(name)?.Input === false ? "?" : compact(s.input_tokens)} in / {known(name)?.Output === false ? "?" : compact(s.output_tokens)} out
      </span>
      {name === "Paid" && s.calls > 0 && (
        <span style={{ gridColumn: "2 / -1" }}>
          <span>{usage.PaidReads ?? 0} reads</span> · <span>{usage.PaidExploreTasks ?? 0} explore tasks</span>
        </span>
      )}
    </p>
  );
  return (
    <section className="agents-totals" aria-label="Totals">
      {lane("Paid", usage.Paid)}
      {lane("Free", usage.Free)}
      {totals && (
        <>
          <p className="muted">
            {accounting.Turns} {accounting.Turns === 1 ? "turn" : "turns"} · {totals.CountersExact ? totals.Calls : "?"} {totals.CountersExact && totals.Calls === 1 ? "model request" : "model requests"} · {totals.Tools} {totals.Tools === 1 ? "tool execution" : "tool executions"}
          </p>
          {(totals.Known.Read || totals.Known.Creation) && (
            <p className="muted">Cache · {totals.Known.Read ? compact(totals.CacheReadInputTokens) : "?"} read / {totals.Known.Creation ? compact(totals.CacheCreationInputTokens) : "?"} written</p>
          )}
          {(totals.Completeness !== "complete" || !totals.CountersExact) && (
            <p className="muted" role="status">
              Usage {totals.Completeness} · {totals.CallsWithoutUsage} {totals.CallsWithoutUsage === 1 ? "request" : "requests"} without usage
              {reasons.length > 0 && ` · ${reasons.join(", ")}`}
              {!totals.CountersExact && " · Request and gap counts are inexact"}
              {limits.length > 0 && ` (${limits.join(", ")})`}
            </p>
          )}
        </>
      )}
      {usage.Unrecorded > 0 && <p className="muted">{unrecorded(usage.Unrecorded)}</p>}
    </section>
  );
}

interface RowProps {
  now: number;
  sel: (key: string) => boolean;
  toggle: (key: string) => void;
}

// ReqBody — содержимое строки запроса; li и подробности — у вызывающего.
function ReqBody({ r, now, sel, toggle }: RowProps & { r: RequestRow }) {
  return (
    <>
      <button
        type="button"
        aria-pressed={sel(r.key)}
        aria-expanded={sel(r.key)}
        aria-label={[r.label, r.text].filter(Boolean).join(": ")}
        title={r.text}
        onClick={() => toggle(r.key)}
      >
        {r.label && <span className="agent-label">{r.label}</span>}
        {r.text && <span className="agent-title"> {r.text}</span>}
      </button>
      <span className="agent-state"> {STATE_TEXT[r.state]}</span>
      {r.state === "failed" && r.reason && <span className="error" title={r.reason}>{Array.from(r.reason).slice(0, 100).join("")}{Array.from(r.reason).length > 100 && "…"}</span>}
      {r.model && <span className="agent-model"> {r.model}</span>}
      {r.paid && <span className="paid"> paid</span>}
      {r.action && <span className="agent-action" title={r.action}> {r.action}</span>}
      {r.context.known && <span className="agent-context"> {r.context.label}</span>}
      <span className="agent-time"> {duration(r.started, r.ended, now)}</span>
      {r.tokens && <span className="agent-tokens"> {tokenValue(r.tokens.input)} in / {tokenValue(r.tokens.output)} out</span>}
      {r.reverted && <span className="reverted"> reverted</span>}
    </>
  );
}

// AgentBody — содержимое строки субагента; li и подробности — у вызывающего.
function AgentBody({ a, now, sel, toggle }: RowProps & { a: AgentRow }) {
  const ended = known(a.ended);
  return (
    <>
      <button type="button" aria-pressed={sel(a.key)} aria-expanded={sel(a.key)} aria-label={`${a.label}${a.title ? `: ${a.title}` : ""}`} onClick={() => toggle(a.key)}>
        <span className="agent-label">{a.label}</span>
        {a.title && <span className="agent-title"> {a.title}</span>}
      </button>
      <span className="agent-state"> {STATE_TEXT[a.state]}</span>
      <span className="agent-model"> {a.model || "model unknown"}</span>
      {a.paid && <span className="paid"> paid</span>}
      {a.action && <span className="agent-action" title={a.action}> {a.action}</span>}
      {/* Контекст — только у работающих: у агента роя, который о нём не сообщает, строки нет;
          закончившийся субагент показывает токены, а не контекст. */}
      {(a.context.known || (a.key.startsWith("agent:") && (a.state === "running" || a.state === "waiting" || a.state === "idle"))) && (
        <span className="agent-context"> {a.context.known ? a.context.label : "context unknown"}</span>
      )}
      {a.condensations ? <span className="agent-compactions"> compacted {a.condensations}×</span> : null}
      <span className="agent-time"> {duration(a.started, a.ended, now)}</span>
      {(ended || a.tokens) && <span className="agent-tokens"> {a.tokens ? `${tokenValue(a.tokens.input)} in / ${tokenValue(a.tokens.output)} out` : "tokens unknown"}</span>}
      {a.gate && <span className="agent-gate"> {a.gate}</span>}
    </>
  );
}

// RunRow — строка прогона роя: у идущего — состояние и шаг с агентами под ним,
// у закончившегося — статус отчёта и длительность.
function RunRow({ r, now, sel, toggle, view, onOpenRun }: RowProps & { r: RunRow; view: SessionView; onOpenRun?: OpenRun }) {
  const live = RUN_TEXT[r.state] !== undefined;
  // Статус отчёта — только у законченного: сорванный повтор выбора судьи хранит статус прежнего.
  const state = live ? RUN_TEXT[r.state] : r.state === "finished" && r.status ? r.status : r.state;
  const tone = runTone(r);
  return (
    <li className={`agent run state-${r.state}${tone ? ` tone-${tone}` : ""}`}>
      <section className="run-agents" aria-label={`Swarm run ${r.id}`}>
        <button
          type="button"
          aria-pressed={sel(r.key)}
          aria-expanded={sel(r.key)}
          aria-label={`Swarm run #${r.id}${r.task ? `: ${r.task}` : ""}`}
          title={r.task}
          onClick={() => toggle(r.key)}
        >
          <span className="agent-label">Swarm run #{r.id}</span>
          {r.task && <span className="agent-title"> {r.task}</span>}
        </button>
        <span className="agent-state"> {state}</span>
        {live && r.stage && <span className="agent-model"> {r.stage}</span>}
        {/* Прогон, который не начинался, длительности не показывает. */}
        {known(r.started) && <span className="agent-time"> {duration(r.started, r.ended, now)}</span>}
        {r.state === "proposed" && <StartRun view={view} r={r} />}
        {sel(r.key) && <RunDetails r={r} onOpenRun={onOpenRun} />}
        {r.rows.length > 0 && (
          <ul className="agent-list nested" aria-label={`Agents of swarm run ${r.id}`}>
            {r.rows.map((a) => (
              <li key={a.key} className={`agent state-${a.state}`}>
                <AgentBody a={a} now={now} sel={sel} toggle={toggle} />
                {sel(a.key) && <Details view={view} a={a} now={now} />}
              </li>
            ))}
          </ul>
        )}
      </section>
    </li>
  );
}

const reason = (e: unknown) => (e instanceof Error ? e.message : String(e));

// StartRun — запуск ждущего прогона прямо из панели: искать карточку в ленте не нужно.
// Прогон с предложенным набором запускается с карточки: там набор правится и пробуется.
function StartRun({ view, r }: { view: SessionView; r: RunRow }) {
  const backend = useBackend();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const toolchain = !!view.swarm.Proposals?.[String(r.id) as `${number}`];
  const unavailable = view.swarm.Unavailable;
  const act = async (fn: () => Promise<unknown>) => {
    setBusy(true);
    setError("");
    try {
      await fn();
    } catch (e) {
      // Сменившийся HEAD ядро уже записало новой базой: повторное нажатие запустит прогон.
      setError(reason(e));
    } finally {
      setBusy(false);
    }
  };
  const start = () => act(() => backend.chat.ConfirmSwarm(view.session.ID, r.id));
  // Отклонение — как в карточке, без комментария; доступно и для прогона с набором.
  const decline = () => act(() => backend.chat.RejectSwarm(view.session.ID, r.id, ""));
  return (
    <div className="card-actions">
      {toolchain ? (
        <p className="notice">Review the proposed toolchain on the run card in the chat</p>
      ) : (
        <button type="button" disabled={busy || !!unavailable} title={unavailable || undefined} onClick={() => void start()}>
          Start swarm
        </button>
      )}
      <button type="button" disabled={busy} onClick={() => void decline()}>
        Decline
      </button>
      {error && (
        <p role="alert" className="error">
          {error}
        </p>
      )}
    </div>
  );
}

// RunDetails — задача, счёт по полосам (или платные вызовы без токенов), ошибка и отчёт.
function RunDetails({ r, onOpenRun }: { r: RunRow; onOpenRun?: OpenRun }) {
  const lane = (name: string, s: { calls: number; input_tokens: number; output_tokens: number }) => (
    <p title={`${s.input_tokens.toLocaleString("en-US")} in / ${s.output_tokens.toLocaleString("en-US")} out`}>
      {name} {s.calls} {s.calls === 1 ? "call" : "calls"} · {formatTokens(s.input_tokens)} in / {formatTokens(s.output_tokens)} out
    </p>
  );
  return (
    <section className="agent-details" aria-label="Agent details">
      {r.task && <p className="run-text">{r.task}</p>}
      {/* Прогон, который не начинался, ничего не потратил. */}
      {known(r.started) &&
        (r.usage ? (
          <>
            {lane("Paid", r.usage.paid)}
            {lane("Free", r.usage.free)}
          </>
        ) : (
          <p>{paidCalls(r.paidCalls)}, tokens were not recorded</p>
        ))}
      {r.error && <p className="error">{r.error}</p>}
      {r.state === "finished" && r.runDir && onOpenRun && (
        <div className="card-actions">
          <button type="button" onClick={() => onOpenRun(r.taskID)}>
            Open report
          </button>
        </div>
      )}
    </section>
  );
}

type Row = AgentRow | RequestRow;

function Details({ view, a, now }: { view: SessionView; a: Row; now: number }) {
  if ("text" in a)
    return (
      <section className="agent-details" aria-label="Agent details">
        <h3>{a.label || "Request"}</h3>
        {a.text && <p className="req-text">{a.text}</p>}
        {a.reason && <p>{a.reason}</p>}
      </section>
    );
  return (
    <section className="agent-details" aria-label="Agent details">
      <h3>{a.label}</h3>
      {a.title && <p>{a.lens ? `Lens: ${a.lens}` : `Task: ${a.title}`}</p>}
      <p>
        {STATE_TEXT[a.state]} · {duration(a.started, a.ended, now)}
      </p>
      {a.key === "agent:0" && <p className="muted">The orchestrator's work is the chat itself.</p>}
      {a.agent !== undefined && <SubagentTranscript view={view} a={a} />}
      {a.key.startsWith("run:") && (
        <>
          {a.recent && a.recent.length > 0 && (
            <>
              <h4>Last actions</h4>
              <ol aria-label="Last actions">
                {a.recent.map((x, i) => (
                  <li key={i}>{x}</li>
                ))}
              </ol>
            </>
          )}
          {a.gate && <p>Result: {a.gate}</p>}
          {known(a.ended) && a.lens !== undefined && <p className="muted">The diff and the gate log are in the run report.</p>}
        </>
      )}
    </section>
  );
}

function SubagentTranscript({ view, a }: { view: SessionView; a: AgentRow }) {
  const backend = useBackend();
  const result = view.agents.find((x) => x.ID === a.agent)?.Result ?? "";
  const ended = known(a.ended);
  const [raw, setRaw] = useState<unknown>(undefined);
  const [error, setError] = useState("");
  useEffect(() => {
    if (!ended || a.agent === undefined) return;
    let live = true;
    backend.chat.AgentTranscript(view.session.ID, a.agent).then(
      (r) => live && setRaw(r),
      (e) => live && setError(e instanceof Error ? e.message : String(e)),
    );
    return () => {
      live = false;
    };
  }, [backend, view.session.ID, a.agent, ended]);
  return (
    <>
      {a.action && <p>Now: {a.action}</p>}
      {result && (
        <>
          <h4>Answer</h4>
          <p className="agent-result">{result}</p>
        </>
      )}
      <h4>Work</h4>
      {!ended && <p className="muted">The full transcript appears when the agent finishes.</p>}
      {error && <p role="alert">{error}</p>}
      {raw !== undefined && <Transcript raw={raw} />}
    </>
  );
}

type Block = { type?: string; text?: string; name?: string; input?: unknown; content?: unknown };

const MAX_OUTPUT = 2000;
const cut = (s: string) => (s.length > MAX_OUTPUT ? s.slice(0, MAX_OUTPUT) + "\n…" : s);

function blockText(b: Block): string {
  if (b.type === "text") return b.text ?? "";
  if (b.type === "tool_use") return `${b.name ?? "tool"} ${JSON.stringify(b.input ?? {})}`;
  if (b.type === "tool_result") {
    const c = b.content;
    const text = typeof c === "string" ? c : Array.isArray(c) ? (c as Block[]).map(blockText).join("\n") : JSON.stringify(c);
    return cut(text);
  }
  return JSON.stringify(b);
}

// Transcript — переписка субагента только для чтения: сообщения его модели или,
// если формат незнаком, сам JSON.
export function Transcript({ raw }: { raw: unknown }) {
  const t = raw as { messages?: { role: string; content: unknown }[]; result_text?: string } | null;
  if (!t || !Array.isArray(t.messages)) {
    return <pre className="transcript">{cut(typeof raw === "string" ? raw : JSON.stringify(raw, null, 2))}</pre>;
  }
  return (
    <ol className="transcript" aria-label="Transcript">
      {t.messages.map((m, i) => (
        <li key={i} className={`role-${m.role}`}>
          <strong>{m.role}</strong>
          <pre>{typeof m.content === "string" ? cut(m.content) : Array.isArray(m.content) ? (m.content as Block[]).map(blockText).join("\n") : JSON.stringify(m.content)}</pre>
        </li>
      ))}
    </ol>
  );
}