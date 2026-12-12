// Сводка журнала прогонов проекта — та же таблица, что печатает fibe report:
// строки форматирует ядро.
import { useEffect, useState } from "react";
import { useBackend } from "../api/backend";
import type { app } from "../api/models";

export function JournalView({ repo, onClose }: { repo: string; onClose: () => void }) {
  const backend = useBackend();
  const [sum, setSum] = useState<app.JournalSummary | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    backend.runs.Summary(repo).then(
      (s) => live && setSum(s),
      (err) => live && setError(String(err)),
    );
    return () => {
      live = false;
    };
  }, [backend, repo]);
  return (
    <section className="run-view" aria-label="Journal">
      <header className="viewer-head">
        <span className="viewer-path">Journal summary</span>
        <button type="button" aria-label="Close journal summary" onClick={onClose}>
          ×
        </button>
      </header>
      <div className="viewer-scroll">
        {error && (
          <p role="alert" className="notice error">
            {error}
          </p>
        )}
        {sum && (sum.Rows ?? []).length === 0 && <p className="empty">The journal has no runs of this project yet</p>}
        {sum && (sum.Rows ?? []).length > 0 && (
          <>
            <p className="muted">Sufficiency threshold N ≥ {sum.MinN}</p>
            <table aria-label="Journal summary" className="grid">
              <thead>
                <tr>
                  {(sum.Columns ?? []).map((c) => (
                    <th key={c}>{c}</th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {(sum.Rows ?? []).map((r, i) => (
                  <tr key={i}>
                    {(r ?? []).map((v, j) => (
                      <td key={j}>{v}</td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </>
        )}
      </div>
    </section>
  );
}
