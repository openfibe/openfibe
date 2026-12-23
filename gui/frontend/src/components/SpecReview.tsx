import { useEffect, useRef, useState } from "react";
import { useBackend } from "../api/backend";
import type { chat, history } from "../api/models";
import type { SessionView } from "../chat/session";

export function SpecReview({ view }: { view: SessionView }) {
  const { chat: api } = useBackend();
  const id = view.session.ID;
  const [status, setStatus] = useState<history.SpecReview>();
  const [open, show] = useState(false);
  const [change, select] = useState("");
  const [branch, setBranch] = useState("");
  const [run, setRun] = useState(0);
  const [method, setMethod] = useState("direct");
  const [authors, setAuthors] = useState("");
  const [files, setFiles] = useState("");
  const [error, setError] = useState("");
  const [plan, setPlan] = useState<chat.PlanCommit>();
  const [operations, count] = useState(0);
  const busy = operations > 0;
  const [requests, refresh] = useState(0);
  useEffect(() => {
    const update = () => refresh(n => n + 1);
    window.addEventListener("spec-requested", update);
    return () => window.removeEventListener("spec-requested", update);
  }, []);
  const previous = useRef<number | undefined>(undefined);
  const attempt = status?.Attempts?.at(-1);
  const linked = status?.State && status.State !== "cancelled";
  useEffect(() => {
    let live = true;
    api.SpecStatus(id).then((v) => {
      if (!live || !v) return;
      if (previous.current !== undefined && previous.current !== v.Revision &&
          (v.State === "consent" || v.State === "select")) {
        show(true);
      }
      previous.current = v.Revision;
      setStatus(v);
      if ((!open || (v.State === "consent" && v.Change !== change)) && v.State && v.State !== "cancelled") {
        select(v.Change);
        setBranch(v.Branch);
        setRun(v.TargetRun || 0);
        setMethod(v.Method === "patch" ? "direct" : v.Method || "direct");
        setAuthors(v.Authors?.join(", ") || "");
        setFiles(v.Extra?.join("\n") || "");
      }
    }, (e) => { if (live) setError(String(e)); });
    return () => { live = false; };
  }, [id, api, view.messages.length, view.taskVersion, open, requests]);
  const perform = async (fn: () => Promise<unknown>) => {
    setError("");
    count(n => n + 1);
    try { await fn(); }
    catch (e) { setError(String(e)); }
    finally {
      try { setStatus(await api.SpecStatus(id)); } catch (e) { setError(String(e)); }
      count(n => n - 1);
    }
  };
  if (view.cleanup?.Removed || view.follow?.State === "done") return null;
  return <div className="worktree-bar carry">
    <button aria-expanded={open} onClick={() => show(!open)}>Spec review{linked && " · " + status.Change + " · " + status.State}</button>
    {linked && <span>{status.Reason}</span>}
    {open && <div className="worktree-dialog" role="dialog" aria-label="Spec review">
      <p>Review the plan and project evidence before implementation. No push or fetch.</p>
      {status?.Pending && <p>Carry to end pending · {status.Pending.Change} · {status.Pending.Profile} · limit {status.Pending.Limit}</p>}
      <fieldset disabled={busy}>
        <label>OpenSpec change <input value={change} onChange={e => select(e.target.value)} /></label>
        <label>Local integration branch <input placeholder="dev or saved base" value={branch} onChange={e => setBranch(e.target.value)} /></label>
        {!status?.Pending && !view.follow?.State && <label>Execution <select value={method} onChange={e => setMethod(e.target.value)}>
          <option value="direct">Build in this copy</option><option value="swarm">Swarm from HEAD</option>
        </select></label>}
        {!status?.Pending && !view.follow?.State && <label>Existing winner to apply, optional run number
          <input type="number" min="1" value={run || ""} onChange={e => setRun(Number(e.target.value))}/>
        </label>}
        <label>Plan author families <input value={authors} placeholder="Comma separated, or human" onChange={e => setAuthors(e.target.value)} /></label>
        <label>Extra files, one path per line <textarea value={files} onChange={e => setFiles(e.target.value)} /></label>
        <button disabled={!change.trim()} onClick={() => void perform(() => api.PreviewSpec(id, {
          RunID: run, Change: change.trim(), Branch: branch.trim(), Method: method, Authors: authors.split(",").map(a => a.trim()).filter(Boolean),
          Extra: files.split("\n").map(f => f.trim()).filter(Boolean),
        }))}>Preview review</button>
        {linked && <button onClick={() => void perform(async () => setPlan(await api.CommitPlan(id, "")))}>Preview plan commit</button>}
      </fieldset>
      {plan && <section>
        <p>{plan.Branch} · {plan.Head}</p><pre className="diff">{plan.Diff}</pre>
        <button disabled={busy} onClick={() => void perform(async () => { await api.CommitPlan(id, plan.Token); setPlan(undefined); })}>Commit shown plan edits</button>
        <button disabled={busy} onClick={() => setPlan(undefined)}>Discard preview</button>
      </section>}
      {status && !!status.Limit && <p>{status.Spent} of {status.Limit} paid calls · {status.Reserved} reserved · change spec_review.max_calls in app.yaml</p>}
      {status?.Attempts?.map((a, i) => <details key={a.Snapshot} open={a === attempt}>
        <summary>Attempt {i + 1} · {a.Method} {!!a.Selected && " · run " + a.Selected} · {a.Bytes} bytes</summary>
        <p>{a.Head ? a.Branch + " " + a.BranchSHA + " · HEAD " + a.Head : "Shared folder without Git"}</p>
        <p>Authors · {a.Authors?.join(", ")}</p>
        <pre>{a.Files?.join("\n")}</pre>
        {a.Calls?.map(c => <div key={c.Profile}>
          <strong>{c.Profile} · {c.Family} · {c.Model}</strong> {c.Provider} {c.Address}
          <p>{c.State} {c.Verdict} {c.Reason} · {c.InputTokens} in / {c.OutputTokens} out</p>
          {c.Findings && <pre>{JSON.stringify(c.Findings, null, 2)}</pre>}
        </div>)}
      </details>)}
      {status?.State === "consent" && attempt && <button disabled={busy || status.Limit - status.Spent < 2}
        onClick={() => void perform(() => api.ReviewSpec(id, attempt.Snapshot))}>Send shown files to both external reviewers</button>}
      {linked && <button onClick={() => void perform(async () => {
        const current = await api.SpecStatus(id);
        if (current.Change !== status.Change || current.Attempts?.at(-1)?.Snapshot !== attempt?.Snapshot) throw new Error("review changed, refresh before cancelling");
        await api.CancelSpec(id, current.Revision);
      })}>Cancel implementation</button>}
      {error && <p role="alert" className="error">{error}</p>}
    </div>}
  </div>;
}
