// Метка ветки у поля ввода: ветка или короткий SHA и число изменений; по нажатию —
// панель веток и ворктри. Обновляется по окончании хода и прогона и после действий.
import { useEffect, useRef, useState } from "react";
import { useBackend } from "../api/backend";
import { useOverview, useProjectActions } from "./context";
import { branchLabel, changesText } from "./labels";
import { WorkspacePanel } from "./WorkspacePanel";

export interface BranchLabelProps {
  repo: string;
  sessionId: string;
  running: boolean;
}

export function BranchLabel({ repo, sessionId, running }: BranchLabelProps) {
  const backend = useBackend();
  const actions = useProjectActions();
  const { result, refresh } = useOverview(repo);
  const [open, setOpen] = useState(false);
  const wasRunning = useRef(running);

  // Конец хода этого сеанса — перечитать метку.
  useEffect(() => {
    if (wasRunning.current && !running) void refresh();
    wasRunning.current = running;
  }, [running, refresh]);

  // Конец прогона роя этого сеанса — тоже.
  useEffect(() => backend.subscribe((ev) => {
    if (ev.Kind === "run" && ev.SessionID === sessionId) void refresh();
  }), [backend, sessionId, refresh]);

  const label = branchLabel(result?.Refusal ? null : result?.Overview);
  if (!label) return null;
  const changes = changesText(label.changes);
  return (
    <span className="branch-label">
      <button type="button" aria-expanded={open} aria-label={`Branch ${label.text}`}
        title="Branches and worktrees"
        onClick={() => {
          if (!open) void refresh();
          setOpen(!open);
        }}>
        <span className="branch-name">{label.text}</span>
        {changes && <span className="branch-changes">{changes}</span>}
        <span className="branch-caret" aria-hidden="true">▾</span>
      </button>
      {open && result && (
        <WorkspacePanel dir={repo} overview={result.Overview} onChanged={() => {
          void refresh();
          actions.changed();
        }} />
      )}
    </span>
  );
}
