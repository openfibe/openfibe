// Прогоны проекта из .fibe/runs (desktop-app «Прогоны»): и из диалога, и из
// терминала. Список перечитывается, пока окно видно: прогон из терминала
// появляется сам.
import { useCallback } from "react";
import { usePoll } from "../api/usePoll";
import { useBackend } from "../api/backend";

// RUNS_POLL — как часто перечитывается список прогонов.
export const RUNS_POLL = 5000;

export function RunsPanel({
  repo,
  selected,
  onOpen,
  onJournal,
}: {
  repo: string;
  selected: string | null;
  onOpen: (id: string) => void;
  onJournal: () => void;
}) {
  const backend = useBackend();
  const fetch = useCallback(() => backend.runs.List(repo).then((l) => l ?? []), [backend, repo]);
  const { value: items, error, refresh } = usePoll(fetch, RUNS_POLL);

  return (
    <div className="runs">
      <div className="changes-bar">
        <button type="button" onClick={onJournal}>
          Journal summary
        </button>
        <button type="button" aria-label="Refresh runs" title="Refresh runs" onClick={refresh}>
          ↻
        </button>
      </div>
      {error && (
        <p role="alert" className="notice error">
          {error}
        </p>
      )}
      {items && items.length === 0 && <p className="empty">No runs in .fibe/runs</p>}
      <ul className="runs-list">
        {(items ?? []).map((it) => (
          <li key={it.ID}>
            <button type="button" aria-current={it.ID === selected} onClick={() => onOpen(it.ID)} title={it.ID}>
              <span className="run-task">{it.Task || it.ID}</span>
              <span className="run-meta">
                {it.Broken ? <span className="badge error">broken</span> : <span className="badge">{it.Status}</span>}
                {it.EntryMode === "do" && <span className="muted"> fibe do</span>}
                {it.Task && <span className="muted"> {it.ID}</span>}
              </span>
              {it.Broken && <span className="notice">{it.Broken}</span>}
            </button>
          </li>
        ))}
      </ul>
    </div>
  );
}
