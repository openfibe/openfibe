import type { history } from "../api/models";

export function CarryBadge({ progress, waiting }: {
  progress?: history.CarryProgress | null;
  waiting?: boolean;
}) {
  if (!progress?.State) return null;
  const { State, Closed, Total } = progress;
  const decision = waiting || progress.NeedsDecision;
  const valid = Total > 0 && Closed >= 0 && Closed <= Total && ["active", "paused", "done"].includes(State);
  const status = !valid ? "unknown" : decision && State !== "done" ? "attention" : State;
  const label = status === "attention" ? "Needs attention" :
    status === "active" ? "Auto" : status === "paused" ? "Paused" : status === "done" ? "Done" : "Unknown";
  return <span className={`carry-badge carry-${status}`} title={`Carry to end · ${label}`}>
    {label}{label !== "Unknown" && ` ${Closed}/${Total}`}
  </span>;
}
