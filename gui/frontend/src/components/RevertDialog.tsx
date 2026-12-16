// Окно отката (задача 4.8, session-rollback): вид отката, список файлов с дифом,
// чужие правки только явным выбором, итог с повтором и отменой.
import { useEffect, useState } from "react";
import { useBackend } from "../api/backend";
import type { chat, history } from "../api/models";
import type { SessionView } from "../chat/session";
import { splitPatch } from "../feed/patch";
import { DiffView } from "./DiffView";

type Kind = "all" | "files" | "dialog";

const KINDS: { value: Kind; label: string }[] = [
  { value: "all", label: "Files and chat" },
  { value: "files", label: "Only files" },
  { value: "dialog", label: "Only chat" },
];

// Чьи правки у пути и почему он не вернётся без явного выбора.
const FOREIGN: Record<string, string> = {
  changed_after: "changed by someone else after this chat",
  changed_between: "changed by someone else between this chat's edits",
  unknown: "the snapshot after an action is missing: who changed it is unknown",
};

const reason = (e: unknown) => (e instanceof Error ? e.message : String(e));

// commandsAfter — после сообщения были команды терминала: их игнорируемые файлы не вернутся.
export function commandsAfter(view: SessionView, message: number): boolean {
  return view.messages.some(
    (m) =>
      m.ID > message &&
      !m.RevertedBy &&
      Array.isArray(m.Content) &&
      (m.Content as { type?: string; name?: string }[]).some((b) => b.type === "tool_use" && b.name === "terminal"),
  );
}

export function RevertDialog({ view, message, onClose }: { view: SessionView; message: number; onClose: () => void }) {
  const backend = useBackend();
  const id = view.session.ID;
  const [preview, setPreview] = useState<chat.RevertPreview | null>(null);
  const [error, setError] = useState("");
  const [kind, setKind] = useState<Kind>("all");
  const [overwrite, setOverwrite] = useState<Set<string>>(new Set());
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<chat.RevertResult | null>(null);

  useEffect(() => {
    let live = true;
    backend.chat.PreviewRevert(id, message).then(
      (p) => {
        if (!live) return;
        setPreview(p);
        if (p.Unavailable) setKind("dialog");
      },
      (e) => live && setError(reason(e)),
    );
    return () => {
      live = false;
    };
  }, [backend, id, message]);

  const run = async (call: () => Promise<chat.RevertResult>) => {
    setBusy(true);
    setError("");
    try {
      setResult(await call());
    } catch (e) {
      setError(reason(e));
    } finally {
      setBusy(false);
    }
  };

  const files = preview?.Files ?? [];
  const clean = files.filter((f) => f.State === "clean");
  const foreign = files.filter((f) => f.State !== "clean");
  const diffs = preview ? splitPatch(preview.Patch) : [];
  const withFiles = kind !== "dialog";

  return (
    <div role="dialog" aria-modal="true" aria-label="Revert" className="revert-dialog">
      {result ? (
        <RevertOutcome
          result={result}
          busy={busy}
          onRetry={() => void run(() => backend.chat.RetryRevert(id))}
          onUndo={() => void run(() => backend.chat.Unrevert(id, []))}
        />
      ) : (
        <>
          <fieldset>
            <legend>Revert to the state before this message</legend>
            {KINDS.map((k) => (
              <label key={k.value}>
                <input
                  type="radio"
                  name="revert-kind"
                  checked={kind === k.value}
                  disabled={k.value !== "dialog" && !!preview?.Unavailable}
                  onChange={() => setKind(k.value)}
                />
                {k.label}
              </label>
            ))}
          </fieldset>
          {!preview && !error && <p>Reading the snapshots…</p>}
          {preview?.Unavailable && <p className="warning">Files cannot be reverted: {preview.Unavailable}</p>}
          {kind === "dialog" && <p>Files stay as they are. The message goes back to the input field.</p>}
          {kind === "files" && <p>The messages stay. The model learns which files came back.</p>}
          {kind === "all" && <p>Later turns leave the chat. The message goes back to the input field.</p>}
          {preview && withFiles && (
            <>
              {preview.HeadMoved && (
                <p className="warning">Commits made after this message stay, and HEAD does not move.</p>
              )}
              {commandsAfter(view, message) && (
                <p className="warning">
                  Ignored files, new files over 10 MiB, separate git repositories and, in a folder without git, secrets and dependency folders
                  that commands changed are not reverted.
                </p>
              )}
              {files.length === 0 && <p>This chat changed no files after this message.</p>}
              {clean.length > 0 && (
                <section aria-label="Files to revert">
                  <h3>Files to revert</h3>
                  <ul>
                    {clean.map((f) => (
                      <li key={f.Path}>{f.Path}</li>
                    ))}
                  </ul>
                </section>
              )}
              {foreign.length > 0 && (
                <section aria-label="Changed by someone else">
                  <h3>Left as they are unless you choose</h3>
                  <ul>
                    {foreign.map((f) => (
                      <li key={f.Path}>
                        <label>
                          <input
                            type="checkbox"
                            checked={overwrite.has(f.Path)}
                            onChange={(e) => {
                              const next = new Set(overwrite);
                              if (e.target.checked) next.add(f.Path);
                              else next.delete(f.Path);
                              setOverwrite(next);
                            }}
                          />
                          Overwrite {f.Path}
                        </label>{" "}
                        <span className="state">— {FOREIGN[f.State] ?? f.State}</span>
                      </li>
                    ))}
                  </ul>
                </section>
              )}
              {diffs.map((d) => (
                <DiffView key={d.Path} file={d} />
              ))}
            </>
          )}
          <div className="buttons">
            <button
              type="button"
              disabled={busy || !preview}
              onClick={() =>
                void run(() =>
                  backend.chat.Revert(
                    id,
                    message,
                    kind as history.RevertKind,
                    withFiles ? (preview?.Files ?? []) : [],
                    withFiles ? [...overwrite] : [],
                  ),
                )
              }
            >
              Revert
            </button>
            <button type="button" onClick={onClose}>
              Cancel
            </button>
          </div>
        </>
      )}
      {error && (
        <p role="alert" className="error">
          {error}
        </p>
      )}
      {result && (
        <button type="button" onClick={onClose}>
          Close
        </button>
      )}
    </div>
  );
}

// RevertOutcome — что возвращено, что оставлено и что не записалось.
export function RevertOutcome({
  result,
  busy,
  onRetry,
  onUndo,
}: {
  result: chat.RevertResult;
  busy: boolean;
  onRetry: () => void;
  onUndo: () => void;
}) {
  const r = result.Revert;
  const undone = r.State === "undone";
  return (
    <div className="revert-outcome" aria-label="Revert result" role="status">
      <p>{undone ? "The revert is undone." : r.State === "applying" ? "The revert did not finish." : "Reverted."}</p>
      {(result.Written ?? []).length > 0 && (
        <p>
          {undone ? "Restored" : "Reverted"}: {(result.Written ?? []).join(", ")}
        </p>
      )}
      {(result.Kept ?? []).length > 0 && (
        <p>Left as they are, changed by someone else: {(result.Kept ?? []).join(", ")}</p>
      )}
      {(result.Failed ?? []).length > 0 && (
        <ul aria-label="Not written">
          {(result.Failed ?? []).map((f) => (
            <li key={f.Path}>
              {f.Path}: {f.Error}
            </li>
          ))}
        </ul>
      )}
      {r.State === "applying" && (
        <button type="button" disabled={busy} onClick={onRetry}>
          Retry
        </button>
      )}
      {(r.State === "applying" || r.State === "done") && (
        <button type="button" disabled={busy} onClick={onUndo}>
          Undo the revert
        </button>
      )}
    </div>
  );
}

// RevertBar — плашка над полем ввода, пока последний откат можно отменить или довести.
export function RevertBar({ view, locked }: { view: SessionView; locked: string }) {
  const backend = useBackend();
  const id = view.session.ID;
  const r = view.revert;
  const [result, setResult] = useState<chat.RevertResult | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const run = (call: () => Promise<chat.RevertResult>) => {
    setBusy(true);
    setError("");
    call()
      .then(setResult, (e) => setError(reason(e)))
      .finally(() => setBusy(false));
  };
  const retry = () => run(() => backend.chat.RetryRevert(id));
  const undo = () => run(() => backend.chat.Unrevert(id, []));
  const alert = error && (
    <p role="alert" className="error">
      {error}
    </p>
  );
  if (result) {
    return (
      <div className="revert-bar">
        <RevertOutcome result={result} busy={busy || !!locked} onRetry={retry} onUndo={undo} />
        <button type="button" onClick={() => setResult(null)}>
          Dismiss
        </button>
        {alert}
      </div>
    );
  }
  if (!r || (r.State !== "done" && r.State !== "applying")) return null;
  return (
    <div className="revert-bar" role="status" aria-label="Last revert">
      {r.State === "applying" ? "The revert did not finish." : "Reverted. You can undo it until the next message."}
      {r.State === "applying" && (
        <button type="button" disabled={busy || !!locked} title={locked || undefined} onClick={retry}>
          Retry
        </button>
      )}
      <button type="button" disabled={busy || !!locked} title={locked || undefined} onClick={undo}>
        Undo the revert
      </button>
      {alert}
    </div>
  );
}
