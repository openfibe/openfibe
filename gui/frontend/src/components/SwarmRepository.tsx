// Окно «рою нужен git» (desktop-app «Репозиторий для роя»): зачем, что войдёт в первый
// коммит и что нет. До согласия в папке ничего не создаётся.
import { useEffect, useState } from "react";
import { useBackend } from "../api/backend";
import type { chat, gitx } from "../api/models";

// MAX_ROWS — сколько путей показывается сразу; остальные — по кнопке.
const MAX_ROWS = 200;

const WHY: Record<string, string> = {
  secret: "may hold secrets",
  dependencies: "dependencies or a cache",
  large: "larger than 10 MiB",
  repository: "a separate git repository",
};

const reason = (e: unknown) => (e instanceof Error ? e.message : String(e));

export function SwarmRepository({
  repo,
  onCreated,
  onCancel,
}: {
  repo: string;
  onCreated: (r: chat.SwarmReady) => void;
  onCancel: () => void;
}) {
  const backend = useBackend();
  const [plan, setPlan] = useState<gitx.FirstCommit | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    let live = true;
    backend.chat.SwarmBase(repo).then(
      (p) => live && setPlan(p),
      (e) => live && setError(reason(e)),
    );
    return () => {
      live = false;
    };
  }, [backend, repo]);

  const files = plan?.Files ?? [];
  const left = plan?.Left ?? [];
  const fresh = plan?.State === "outside";
  const create = async () => {
    setBusy(true);
    setError("");
    try {
      onCreated(await backend.chat.CreateSwarmBase(repo, files));
    } catch (e) {
      setError(reason(e));
      // Отказ бывает и из-за списка, изменившегося после показа: согласие — на новый.
      setPlan(await backend.chat.SwarmBase(repo).catch(() => null));
      setBusy(false);
    }
  };
  return (
    <div role="alertdialog" aria-label="The swarm needs git" className="dialog swarm-repository">
      <p>
        <strong>The swarm needs git.</strong> Every candidate works in its own copy of the project, and the result comes as a separate
        branch, so your files stay as they are until you apply it.
      </p>
      {!plan && !error && <p>Reading the folder…</p>}
      {plan && (
        <>
          <p>
            {fresh ? (
              <>
                “{repo}” has no git repository yet. OpenFibe can create it and save{" "}
              </>
            ) : (
              <>The repository in “{repo}” has no commits yet. OpenFibe can save </>
            )}
            {files.length > 0 ? `${files.length} ${files.length === 1 ? "file" : "files"} as the first commit:` : "an empty first commit: there are no files to save."}
          </p>
          {files.length > 0 && <Paths label="Files in the first commit" rows={files.map((f) => [f, ""])} />}
          {left.length > 0 && (
            <>
              <p>Left out, the swarm will not see them:</p>
              <Paths label="Left out" rows={left.map((l) => [l.Path, WHY[l.Reason] ?? l.Reason])} />
            </>
          )}
        </>
      )}
      {error && (
        <p role="alert" className="error">
          {error}
        </p>
      )}
      <button type="button" disabled={busy || !plan} onClick={() => void create()}>
        {busy ? "Creating…" : plan && !fresh ? "Create first commit" : "Create repository"}
      </button>
      <button type="button" autoFocus disabled={busy} onClick={onCancel}>
        Cancel
      </button>
    </div>
  );
}

function Paths({ label, rows }: { label: string; rows: [string, string][] }) {
  const [all, setAll] = useState(false);
  return (
    <ul aria-label={label}>
      {(all ? rows : rows.slice(0, MAX_ROWS)).map(([path, why]) => (
        <li key={path}>
          {path}
          {why && <span className="state"> — {why}</span>}
        </li>
      ))}
      {!all && rows.length > MAX_ROWS && (
        <li>
          <button type="button" onClick={() => setAll(true)}>
            Show all {rows.length}
          </button>
        </li>
      )}
    </ul>
  );
}
