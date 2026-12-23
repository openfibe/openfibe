import { useContext, useEffect, useState } from "react";
import { useBackend } from "../api/backend";
import type { chat, history } from "../api/models";
import type { SessionView } from "../chat/session";
import { TreeContext, treeChanged } from "./Worktree";

function Branches({ title, list }: { title: string; list: history.CleanupBranch[] | null }) {
  if (!list?.length) return null;
  return <section>
    <strong>{title}</strong>
    <ul>{list.map((b) => <li key={b.Name}>
      <code>{b.Name} {b.SHA}</code> {b.Reason}
      <button type="button" onClick={() => void navigator.clipboard.writeText(b.Name)}>Copy name</button>
    </li>)}</ul>
  </section>;
}

function CleanupDetails({ plan }: { plan: history.Cleanup }) {
  return <>
    <p>Chat copy {plan.Removed ? "removed" : "to remove"} · <code>{plan.Path}</code></p>
    <p>Source · <code>{plan.Source}</code></p>
    <p>Target · <code>{plan.Target} {plan.TargetSHA}</code></p>
    <p>{plan.Method === "patch" ? "Committed patch · all branches will be kept" : "Git merge"}</p>
    <p>Reports · <code>{plan.Archive}</code></p>
    <Branches title="Deleted" list={plan.Deleted} />
    <Branches title={plan.Error ? "Remaining" : "Delete local branches"} list={plan.Delete} />
    <Branches title="Keep" list={plan.Keep} />
    {plan.Error && <p className="error" role="alert">{plan.Error}</p>}
  </>;
}

export function OpenSpecInstallation({ id = "", saved, onAllow }: { id?: string; saved?: history.CLITrust | null; onAllow?: (digest: string) => void }) {
  const { chat: api } = useBackend();
  const [bin, setBin] = useState("");
  const [node, setNode] = useState("");
  const [cli, setCLI] = useState<history.CLITrust>();
  const [trusted, setTrusted] = useState(saved);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    setTrusted(saved);
    const refresh = () => {
      api.ArchiveCLI("", "", "", "").then(value => {
        if (live && value?.Digest) setTrusted(value);
      }, e => { if (live) setError(String(e)); });
    };
    refresh();
    window.addEventListener("focus", refresh);
    return () => { live = false; window.removeEventListener("focus", refresh); };
  }, [id, api, saved]);
  const act = async (call: () => Promise<void>) => {
    setBusy(true);
    setError("");
    try { await call(); }
    catch (e) { setError(String(e)); }
    finally { setBusy(false); }
  };
  return <fieldset disabled={busy}>
    <legend>OpenSpec installation for all chats</legend>
    <label>OpenSpec executable <input value={bin} placeholder="Absolute path" onChange={e => { setBin(e.target.value); setCLI(undefined); }}/></label>
    <label>Node executable for npm <input value={node} placeholder="Absolute path" onChange={e => { setNode(e.target.value); setCLI(undefined); }}/></label>
    <button disabled={busy || !bin} onClick={() => act(async () => setCLI(await api.ArchiveCLI(id, bin, node, "")))}>Inspect installation</button>
    {(cli || trusted) && <p>{(cli || trusted)?.Path} · {(cli || trusted)?.Version} · {(cli || trusted)?.Interpreter} · {(cli || trusted)?.Digest}</p>}
    {cli && <button disabled={busy} onClick={() => act(async () => { setTrusted(await api.ArchiveCLI(id, bin, node, cli.Digest)); setCLI(undefined); })}>Trust this installation</button>}

    {trusted && onAllow && <button disabled={!!cli} onClick={() => onAllow(trusted.Digest)}>Allow validation and archive</button>}
    {error && <p role="alert" className="error">{error}</p>}
  </fieldset>;
}

export function Carry({ view }: { view: SessionView }) {
  const { chat: api } = useBackend();
  const { tree } = useContext(TreeContext);
  const id = view.session.ID;
  const f = view.follow;
  const [form, setForm] = useState<chat.FollowOptions>();
  const [plan, setPlan] = useState<history.Cleanup>();
  const [result, setResult] = useState<history.Cleanup>();
  const [change, setChange] = useState("");
  const [profile, setProfile] = useState("");
  const [limit, setLimit] = useState(40);
  const [selected, setSelected] = useState(0);
  const [editing, setEditing] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [merge, setMerge] = useState<chat.ArchiveMerge>();
  const active = f?.State === "active";
  const done = f?.State === "done";
  const last = result ?? view.cleanup;
  const act = async (call: () => Promise<void>) => {
    setBusy(true);
    setError("");
    try { await call(); }
    catch (e) { setError(e instanceof Error ? e.message : String(e)); }
    finally { setBusy(false); }
  };
  const setup = () => act(async () => {
    const options = await api.FollowOptions(id);
    setChange(options.Changes?.[0] ?? "");
    setProfile(options.Default);
    setLimit(Math.max(40, options.Minimum));
    setSelected(0);
    setForm(options);
  });
  const cleanup = (token = "") => act(async () => {
    setPlan(undefined);
    const next = await api.CleanupCopy(id, token);
    if (!token) return setPlan(next);
    setResult(next);
    if (next.Removed) treeChanged(await api.Worktree(id, "summary", "", null));
  });
  const control = (action: string) => act(async () => {
    await api.ControlFollow(id, action, limit);
    setEditing(false);
  });
  const input = <label>Paid call limit <input aria-label="Paid call limit" type="number" min={form?.Minimum ?? 1} step={1}
    value={limit || ""} onChange={(e) => setLimit(Number(e.target.value))} /></label>;
  if (!f?.State && tree?.State !== "ready") return null;
  return <div className="worktree-bar carry" aria-label="Carry to end">
    {!f?.State && !form && <button disabled={busy} onClick={setup}>Carry to end</button>}
    {form && <form className="worktree-dialog" onSubmit={(e) => {
      e.preventDefault();
      void act(async () => { await api.EnableFollow(id, change, limit, profile, selected); setForm(undefined); window.dispatchEvent(new Event("spec-requested")); });
    }}>
      <strong>Carry to end</strong>
      <p>Choose a committed change with open tasks in this chat copy. The chat may apply winners and commit to its own branch.</p>
      <label>Change <select value={change} onChange={(e) => setChange(e.target.value)}>
        {!change && <option value="">No open changes</option>}
        {form.Changes?.map((name) => <option key={name}>{name}</option>)}
      </select></label>
      <label>Paid recovery profile <select value={profile} onChange={(e) => setProfile(e.target.value)}>
        <option value="">Select a profile</option>
        {form.Profiles?.map((name) => <option key={name}>{name}</option>)}
      </select></label>
      {input}
      <p>After NEEDS_HUMAN, {profile || "the selected profile"} can edit this copy directly. Each recovery turn uses one paid call. The limit includes chat and swarm calls. Minimum {form.Minimum}.</p>
      {!!form.Ready?.length && <label>Use an existing winner <select value={selected} onChange={(e) => setSelected(Number(e.target.value))}>
        <option value={0}>None</option>
        {form.Ready.map((n) => <option key={n} value={n}>Run #{n}</option>)}
      </select></label>}
      <button type="submit" disabled={busy || !change || !profile || !Number.isInteger(limit) || limit < form.Minimum}>Start</button>
      <button type="button" disabled={busy} onClick={() => { setForm(undefined); setError(""); }}>Cancel</button>
    </form>}
    {f?.State && <>
      <strong>{f.Change}</strong> {f.Closed}/{f.Total} · {f.Spent} of {f.Limit} paid
      {!!f.Reserved && <span>{f.Reserved} reserved</span>}
      <span>{f.Phase} {f.State} {f.Code} {f.Waiting || f.Reason}</span>
      {active && !!view.pending.length && <span>Waiting for your decision</span>}
      {!!f.Ignored?.length && <span>Uncommitted: {f.Ignored.join(", ")}</span>}
      {!done && <>
        <button disabled={busy} onClick={() => control(active ? "pause" : "resume")}>{active ? "Pause" : "Resume"}</button>
        {editing ? <>{input}<button disabled={busy || !Number.isInteger(limit)} onClick={() => control("limit")}>Save limit</button></>
          : <button onClick={() => { setLimit(f.Limit); setEditing(true); }}>Change limit</button>}
        <button disabled={busy} onClick={() => control("off")}>Turn off</button>
      </>}
      {f.Phase === "archive" && !done && !active && <section className="worktree-dialog">
        <p>Validate and archive {f.Change} with a trusted OpenSpec installation in an isolated folder.</p>
        <OpenSpecInstallation id={id} saved={f.CLI} onAllow={busy ? undefined : digest => control("archive:" + digest)} />
      </section>}
      {done && f.Archive && !last?.Removed && <>
        <p>Reviewed {f.Archive.Approved} · Archive {f.Archive.Commit}</p>
        <button disabled={busy} onClick={() => act(async () => setMerge(await api.MergeArchive(id, "")))}>Preview local merge</button>
        {merge && <section role="dialog" aria-label="Local fast-forward" className="worktree-dialog">
          <p>Branch {merge.Branch} · current {merge.Current} · expected {merge.Expected}</p>
          <p>Reviewed {merge.Approved} · archive {merge.Commit}</p>
          {merge.Reason && <p>{merge.Reason}</p>}
          {merge.Merged ? <p>Local branch updated</p> : merge.Token && <button disabled={busy} onClick={() => act(async () => {
            setMerge(undefined);
            setMerge(await api.MergeArchive(id, merge.Token));
          })}>Confirm fast-forward</button>}
          <button disabled={busy} onClick={() => setMerge(undefined)}>Close</button>
        </section>}
      </>}
      {done && !last?.Complete && !plan && <button disabled={busy} onClick={() => cleanup()}>
        {last?.Error || error ? "Review cleanup again" : "Finish and clean up"}
      </button>}
    </>}
    {last?.ID && !plan && <details open={!!last.Error}>
      <summary>{last.Complete ? "Cleanup complete" : "Cleanup interrupted"}</summary>
      <CleanupDetails plan={last} />
    </details>}
    {plan && <div className="worktree-dialog" role="dialog" aria-label="Finish and clean up">
      <CleanupDetails plan={plan} />
      <p>You cannot continue in this copy. Chat history, draft and reports will remain available.</p>
      <button disabled={busy} onClick={() => cleanup(plan.Token)}>Confirm cleanup</button>
      <button disabled={busy} onClick={() => setPlan(undefined)}>Cancel</button>
    </div>}
    {error && <span role="alert" className="error">{error}</span>}
  </div>;
}
