// Подписи прогонов: длительность и гейт кандидата.
import type { runs } from "../api/models";

export function duration(sec: number): string {
  const s = Math.round(sec);
  if (s < 60) return `${s} s`;
  if (s < 3600) return `${Math.floor(s / 60)} min ${s % 60} s`;
  return `${Math.floor(s / 3600)} h ${Math.floor((s % 3600) / 60)} min`;
}

type Result = runs.Candidate["Result"];

export function gate(r: Result): string {
  if (r.dq) return String(r.dq);
  if (r.gate_passed) return "passed";
  if (r.gate_interrupted) return "interrupted";
  if (r.timed_out) return "timed out";
  return "failed";
}
