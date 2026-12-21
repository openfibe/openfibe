import { useState } from "react";
import { useBackend } from "../api/backend";
import type { history } from "../api/models";

export function LocalCard({attempt: a, id}: {attempt: history.LocalAttempt; id: string}) {
  const backend = useBackend();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const act = async (action: "apply" | "retry" | "swarm") => {
    setBusy(true);
    setError("");
    try {
      if (action === "retry") await backend.chat.SendRouted(id, "local", a.Task, []);
      else if (action === "apply") await backend.chat.ApplyLocal(id, a.Turn, a.Checksum);
      else await backend.chat.ProposeSwarm(id, a.Task);
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  };
  const selection = <div className="muted">Selection {a.SelectionMS} ms · {a.SelectionResponses} replies · {a.SelectionInput} in / {a.SelectionOutput} out</div>;
  if (a.Turn < 0 && (a.ChatFallback || ["chat","refused","queued","selecting"].includes(a.State))) {
    return <details className="local-card">
      <summary>{a.Route} → {a.ChatFallback && a.State !== "chat" ? "Chat · " : ""}{a.State} · {a.Profile} · {a.Reason}</summary>
      {a.Error && <div role="alert">{a.Error}</div>}
      {a.Task}
      {selection}
      {a.Incomplete && "Incomplete usage"}
    </details>;
  }
  return <section className="local-card" aria-label="Local execution">
    <strong>Local · {a.State} · {a.PaidCalls} paid</strong>
    {a.Turn < 0 && <div>{a.Task}</div>}
    {selection}
    <div>{a.Profile} · {a.Model} · {a.Reason}</div>
    <div>{a.Files?.join(", ")}</div>
    <div className="muted">{a.Responses} replies · {a.Input} in / {a.Output} out{a.Incomplete && " · incomplete usage"}</div>
    <div className="muted">Edit {a.WorkMS} ms · Checks {a.CheckMS} ms</div>
    {a.Checks?.map((c,i) => <details key={i}><summary>{c.Outcome} · {c.Dir || "."} · {c.Command} ({c.DurationMS} ms)</summary><pre>{c.Output}</pre></details>)}
    {a.Patch && <details><summary>Review changes · no independent review</summary><pre>{a.Patch}</pre></details>}
    {a.State === "ready" && <button disabled={busy} onClick={() => void act("apply")}>Apply to chat copy</button>}
    {["stale","interrupted"].includes(a.State) && <button disabled={busy} onClick={() => void act("retry")}>Run local task again</button>}
    {a.Error && <div role="alert">{a.Error}</div>}
    {["failed","cancelled","interrupted"].includes(a.State) && <button disabled={busy} onClick={() => void act("swarm")}>Propose full swarm</button>}
    {error && <div role="alert">{error}</div>}
  </section>;
}
