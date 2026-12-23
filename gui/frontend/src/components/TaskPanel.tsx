import { useCallback, useEffect, useRef, useState } from "react";
import { useBackend } from "../api/backend";
import type { chat } from "../api/models";
import type { SessionView } from "../chat/session";
import { lastTurn } from "../chat/tabs";

const reason = (e: unknown) => e instanceof Error ? e.message : String(e);
const label = (status: string) => status === "Complete" ? "required stages passed" : status;

// Один снимок для поля ввода и панели агентов. Запоздалые ответы
// не должны возвращать прежний статус или задачу другой вкладки.
export function useTaskPanel(view: SessionView | null | undefined, root: string | null, version: unknown) {
  const backend = useBackend();
  const id = view?.session.ID;
  const [state, setState] = useState<{ id: string; data?: chat.TaskPanel; error?: string }>();
  const [expanded, setExpanded] = useState<string>();
  const counter = useRef(0);
  const current = useRef(id);
  const refresh = useCallback(() => {
    if (!id || id !== current.current) return;
    const n = ++counter.current;
    backend.chat.TaskPanel(id).then(
      (data) => { if (counter.current === n) setState({ id, data }); },
      (e) => { if (counter.current === n) setState({ id, error: reason(e) }); },
    );
  }, [id, backend]);
  const turn = view && lastTurn(view);
  useEffect(() => {
    current.current = id;
    refresh();
    window.addEventListener("focus", refresh);
    return () => { counter.current++; window.removeEventListener("focus", refresh); };
  }, [refresh, id, root, version, turn?.Number, turn?.State, view?.taskVersion, view?.revert?.State, view?.session.Mode, view?.session.Model]);
  const open = !!id && expanded === id;
  return {
    data: state?.id === id ? state?.data : undefined, error: state?.id === id ? state?.error : undefined,
    open, refresh, toggle: () => { if (!open) refresh(); setExpanded(open ? undefined : id); },
  };
}

export type PanelState = ReturnType<typeof useTaskPanel>;

function Sources({ id }: { id: string }) {
  const backend = useBackend();
  const [snapshot, setSnapshot] = useState<chat.InstructionSnapshot>();
  const [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    const read = () => {
      backend.chat.Instructions(id).then(
        (s) => { if (live) { setSnapshot(s); setError(""); } },
        (e) => { if (live) setError(reason(e)); },
      );
    };
    read();
    window.addEventListener("focus", read);
    return () => { live = false; window.removeEventListener("focus", read); };
  }, [backend, id]);
  return <details>
    <summary>Instruction sources {snapshot?.Incomplete && "· incomplete"}</summary>
    {error && <p className="error">{error}</p>}
    {snapshot?.Warnings?.map((w) => <p key={w}>{w}</p>)}
    {snapshot?.Sources?.map((s, i) => <div key={i} title={s.Hash}>
      {s.Name || s.Kind} · {s.State} · {s.Bytes} of {s.FullSize} bytes {s.Error}
    </div>)}
    {snapshot?.Skills?.map((s) => <div key={s.Name}>{s.Name} · {s.Declared && "declared"} {s.Loaded && "loaded"}</div>)}
  </details>;
}

type Action = (fn: () => Promise<void>) => void;

function TaskEditor({ data, id, disabled, act }: { data: chat.TaskPanel; id: string; disabled: boolean; act: Action }) {
  const api = useBackend().chat;
  const active = data.Active;
  const [draft, set] = useState(active);
  const creating = !draft.Ref.TaskID;
  const targetChanged = !creating && (draft.LocalReview !== active.LocalReview || draft.RemoteURL !== active.RemoteURL || draft.Branch !== active.Branch);
  const field = (key: "Title" | "RemoteURL" | "Branch" | "BaseSHA", text: string) => (
    <label>{text}<input value={draft[key]} onChange={(e) => set({ ...draft, [key]: e.target.value })} /></label>
  );
  return <form onSubmit={(e) => {
    e.preventDefault();
    act(() => api.SaveTask(id, { ...draft, AllowExternal: !targetChanged && draft.AllowExternal, Paths: draft.Paths?.filter(Boolean) ?? [] }));
  }}>
    <fieldset disabled={disabled}>
      <div className="task-line">
        <select aria-label="Active task" value={active.Ref.TaskID} onChange={(e) => {
          const task = Number(e.target.value);
          act(() => api.SelectTask(id, task));
        }}>
          <option value={0}>No active task</option>
          {data.Tasks?.map((t) => <option key={t.ID} value={t.ID} disabled={!!t.FinalStatus}>
            {t.Title}{t.FinalStatus && " · closed · " + label(t.FinalStatus)}
          </option>)}
        </select>
        {active.Ref.TaskID > 0 && <button type="button" onClick={() => set(creating ? active : {
          LocalReview: false, Title: "", Ref: { TaskID: 0, Version: 0 }, Profile: "", Paths: [], RemoteURL: "", Branch: "", BaseSHA: "", AllowExternal: false,
        })}>{creating ? "Cancel" : "New task"}</button>}
      </div>
      {creating && field("Title", "New task title")}
      <label>Stage profile
        <select value={draft.Profile} onChange={(e) => set({ ...draft, Profile: e.target.value })}>
          <option value="">No assessment</option>
          {data.Profiles?.map((name) => <option key={name}>{name}</option>)}
        </select>
      </label>
      {!data.Profiles?.length && <div className="muted">Define stage_profiles in app.yaml to require checks.</div>}
      <label>Commit paths · one per line, . for the whole project
        <textarea rows={2} value={draft.Paths?.join("\n") ?? ""} onChange={(e) => set({ ...draft, Paths: e.target.value.split("\n") })}/>
      </label>
      <div className="task-line">
        {field("BaseSHA", "Base commit")}
        <button type="button" onClick={() => set({ ...draft, BaseSHA: "HEAD" })}>Use HEAD</button>
      </div>
      <label>Review target
        <select value={draft.LocalReview ? "local" : "published"} onChange={(e) => set({ ...draft, LocalReview: e.target.value === "local", AllowExternal: false })}>
          <option value="published">Published branch</option>
          <option value="local">Local commit</option>
        </select>
      </label>
      {!draft.LocalReview && <div className="task-line">{field("RemoteURL", "Review server URL")}{field("Branch", "Remote branch")}</div>}
      <label className="task-permission">
        <input type="checkbox" checked={draft.AllowExternal && !targetChanged} disabled={targetChanged || (!draft.LocalReview && (!draft.RemoteURL || !draft.Branch))}
          onChange={(e) => set({ ...draft, AllowExternal: e.target.checked })} />
        {draft.LocalReview ? "Send the local commit diff to both external reviewers without pushing" : "Allow external review of this task’s code for this server and branch"}
      </label>
      {targetChanged && <div>Save the new destination before authorizing external review.</div>}
      <div className="task-line">
        <button className="task-save" disabled={!draft.Title.trim()}>{creating ? "Create task" : "Save policy"}</button>
        {!creating && <button type="button" onClick={() => act(() => api.CloseTask(id, active.Ref))}>Close task</button>}
      </div>
    </fieldset>
  </form>;
}

export function TaskBar({ panel, view }: { panel: PanelState; view: SessionView }) {
  const { data, open, toggle, refresh } = panel;
  const api = useBackend().chat;
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const id = view.session.ID;
  const active = data?.Active;
  const ready = data?.Ready;
  const pendingStage = ready?.Stages?.find((s) => s.Status === ready.Status && s.Status !== "Complete");
  const busy = pending || !!data?.Busy || lastTurn(view)?.State === "running";
  const act: Action = async (fn) => {
    setPending(true);
    setError("");
    try { await fn(); } catch (e) { setError(reason(e)); }
    finally { setPending(false); refresh(); }
  };
  if (!open && !active?.Ref.TaskID && !panel.error) return null;
  return <section className="task-bar" aria-label="Task readiness">
    <button className="task-head" aria-expanded={open} onClick={toggle}>
      <strong>{active?.Title || "Tasks"}</strong>
      {ready && <span data-status={ready.Status}>{label(ready.Status)}{!open && pendingStage && " · " + pendingStage.ID}</span>}
      <span>{open ? "▾" : "▸"}</span>
    </button>
    {(error || panel.error) && <div role="alert" className="error">{error || panel.error}</div>}
    {open && <div className="task-content">
      {data && ready && active && <>
        {!!active.Ref.TaskID && <>
          <div className="muted">Policy {active.Ref.Version} · {active.Profile || "disabled"} · HEAD {ready.HeadSHA || "unavailable"}</div>
          {ready.Reasons?.map((r) => <div className="task-reason" key={r}>{r}</div>)}
          {ready.Stages?.map((s) => <article key={s.ID}>
            <b>{s.ID}</b> · {label(s.Status)}
            {s.Command && <div>
              <code>{s.Command.join(" ")}</code> in {s.Dir || "."} · {s.TimeoutMin ? s.TimeoutMin + " min" : "default timeout"}
              {!!s.AttemptID && <div>{s.Outcome} {s.ExitCode != null && "· exit " + s.ExitCode} {["exit", "timeout", "cancelled"].includes(s.Outcome) && (s.Sandbox ? "· sandbox" : "· host")}</div>}
            </div>}
            {!!s.Limit && <>
              <div>{s.Calls} of {s.Limit} paid reviews{active.LocalReview ? " · local commit diff" : " · last remote check " + (s.PushChecked || "never")}</div>
              {s.PushSHA && <code>{s.PushSHA}</code>}
              {s.Reviewers?.map((r) => <div key={r.Name}>{r.Name} · {r.Model} · {r.State} {r.Reason}</div>)}
              {s.Reports?.flatMap((r) => r.Findings?.map((f, i) => <div key={r.Reviewer + i}>{r.Reviewer} · {f.severity} · {f.file} {f.line} {f.text}</div>) ?? [])}
              <div className="task-line">
                {!active.LocalReview && <button disabled={busy} onClick={() => act(() => api.ReviewTask(id, active.Ref, s.ID, true))}>Check push</button>}
                <button disabled={busy} onClick={() => act(() => api.ReviewTask(id, active.Ref, s.ID, false))}>Run review</button>
                {s.Reviewers?.some((r) => r.State === "running") && <button onClick={() => void api.Stop(id).catch((e) => setError(reason(e)))}>Stop review</button>}
              </div>
            </>}
          </article>)}
          {ready.Warnings?.map((w) => <div key={w} className="muted">{w}</div>)}
          {ready.ExternalChanges && <div>Changes outside OpenFibe detected</div>}
          {!!ready.Authors?.length && <div>Authors · {ready.Authors.map((a) => a.Source + " " + (a.Family || "unknown")).join(", ")}</div>}
          {!!ready.UncommittedOutside?.length && <div>Uncommitted outside scope · {ready.UncommittedOutside.join(", ")}</div>}
          <div>Changed checks · {[ready.ChecksUnavailable, ready.ChangedChecks?.join(", ")].filter(Boolean).join(" · ") || "none"}</div>
        </>}
        <TaskEditor key={active.Ref.TaskID + "/" + active.Ref.Version} id={id} data={data} disabled={busy} act={act}/>
      </>}
      <Sources key={view.session.Model + view.session.Mode + view.messages.length} id={id}/>
    </div>}
  </section>;
}
