// Панель агентов активного диалога (задача 4.10): оркестратор, субагенты, прогоны роя.
import { useEffect, useState } from "react";
import { useBackend } from "../api/backend";
import { dialogAgents, duration, known, runNodes, working, type AgentRow, type RunNode } from "../agents/tree";
import { formatTokens } from "../chat/contextUse";
import type { SessionView } from "../chat/session";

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

const finished = (a: AgentRow) => a.state !== "running" && a.state !== "waiting" && a.state !== "idle";

export function workingAgents(view: SessionView): number {
  return working(view, runNodes(view));
}

export function AgentsPanel({ view }: { view: SessionView }) {
  const runs = runNodes(view, view.recent);
  const own = dialogAgents(view);
  const [selected, setSelected] = useState("");
  // Длительность идущих агентов тикает раз в секунду.
  const [now, setNow] = useState(() => Date.now());
  const busy = working(view, runs) > 0;
  useEffect(() => {
    if (!busy) return;
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [busy]);

  const [main, ...subs] = own;
  const live = subs.filter((a) => !finished(a));
  const done = subs.filter(finished);
  const all = [...own, ...runs.flatMap((r) => r.rows)];
  const pick = all.find((a) => a.key === selected);
  const row = (a: AgentRow) => <Row key={a.key} a={a} now={now} selected={a.key === selected} onSelect={() => setSelected(a.key === selected ? "" : a.key)} />;

  return (
    <aside className="agents" aria-label="Agents">
      <ul className="agent-list" aria-label="Chat agents">
        {main && row(main)}
        {live.map(row)}
      </ul>
      {done.length > 0 && (
        <details className="agents-done">
          <summary>Finished agents ({done.length})</summary>
          <ul aria-label="Finished agents">{done.map(row)}</ul>
        </details>
      )}
      {runs.map((r) => (
        <RunBlock key={r.run.ID} node={r} row={row} />
      ))}
      {pick && <Details view={view} a={pick} now={now} />}
    </aside>
  );
}

function RunBlock({ node, row }: { node: RunNode; row: (a: AgentRow) => React.ReactNode }) {
  const r = node.run;
  const head = `Swarm run #${r.ID} · ${r.State}${node.stage ? ` · ${node.stage}` : ""}`;
  const list = (
    <ul className="agent-list" aria-label={`Agents of swarm run ${r.ID}`}>
      {node.rows.map(row)}
    </ul>
  );
  // Идущий прогон раскрыт, закончившиеся — свёрнуты.
  if (r.State === "running" || r.State === "trying") {
    return (
      <section className="run-agents" aria-label={`Swarm run ${r.ID}`}>
        <h3>{head}</h3>
        {list}
      </section>
    );
  }
  return (
    <details className="run-agents">
      <summary>{head}</summary>
      {node.rows.length > 0 ? list : <p className="muted">The run's agents are in its report.</p>}
    </details>
  );
}

function Row({ a, now, selected, onSelect }: { a: AgentRow; now: number; selected: boolean; onSelect: () => void }) {
  const ended = known(a.ended);
  return (
    <li className={`agent state-${a.state}`}>
      <button type="button" aria-pressed={selected} aria-label={`${a.label}${a.title ? `: ${a.title}` : ""}`} onClick={onSelect}>
        <span className="agent-label">{a.label}</span>
        {a.title && <span className="agent-title"> {a.title}</span>}
      </button>
      <span className="agent-state"> {STATE_TEXT[a.state]}</span>
      <span className="agent-model"> {a.model || "model unknown"}</span>
      {a.paid && <span className="paid"> paid</span>}
      {a.action && <span className="agent-action"> {a.action}</span>}
      {/* Агент роя, который о контексте не сообщает, строки о нём не получает; у агента диалога окно ещё не измерено. */}
      {(a.context.known || a.key.startsWith("agent:")) && <span className="agent-context"> {a.context.known ? a.context.label : "context unknown"}</span>}
      {a.condensations ? <span className="agent-compactions"> compacted {a.condensations}×</span> : null}
      <span className="agent-time"> {duration(a.started, a.ended, now)}</span>
      {ended && <span className="agent-tokens"> {a.tokens ? `${formatTokens(a.tokens.input)} in / ${formatTokens(a.tokens.output)} out` : "tokens unknown"}</span>}
      {a.gate && <span className="agent-gate"> {a.gate}</span>}
    </li>
  );
}

function Details({ view, a, now }: { view: SessionView; a: AgentRow; now: number }) {
  return (
    <section className="agent-details" aria-label="Agent details">
      <h3>{a.label}</h3>
      {a.title && <p>{a.lens ? `Lens: ${a.lens}` : `Task: ${a.title}`}</p>}
      <p>
        {STATE_TEXT[a.state]} · {duration(a.started, a.ended, now)}
      </p>
      {a.agent === undefined && a.key === "agent:0" && <p className="muted">The orchestrator's work is the chat itself.</p>}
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
