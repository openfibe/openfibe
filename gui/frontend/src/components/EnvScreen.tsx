// Экран окружения (спека «Проверка окружения»): что готово и как исправить.
import { useCallback, useEffect, useState } from "react";
import { useBackend } from "../api/backend";
import type { app } from "../api/models";
import { isMac } from "../shortcuts";

export function EnvScreen({ repo }: { repo: string }) {
  const backend = useBackend();
  const [report, setReport] = useState<app.EnvReport | null>(null);
  const [error, setError] = useState("");

  const check = useCallback(async () => {
    setError("");
    try {
      setReport(await backend.app.CheckEnv(repo));
    } catch (err) {
      setError(String(err));
    }
  }, [backend, repo]);

  useEffect(() => {
    void check();
  }, [check]);

  const create = async () => {
    setError("");
    try {
      await backend.app.CreateProfiles();
    } catch (err) {
      setError(String(err));
    }
    await check();
  };

  if (!report) return <section aria-label="Environment">{error || "Checking the environment…"}</section>;
  const items = report.Items ?? [];
  const noProfiles = items.some((it) => it.Name === "profiles" && !it.OK && it.Detail.startsWith("no config"));
  return (
    <section aria-label="Environment" className="env">
      <h2>Environment</h2>
      <ul>
        {items.map((it) => (
          <li key={it.Name} className={it.OK ? "ok" : "missing"}>
            <strong>{it.Name}</strong> <span>{it.OK ? "ready" : "missing"}</span>
            <div>{it.Detail}</div>
            {it.Fix && <div className="fix">{it.Fix}</div>}
          </li>
        ))}
      </ul>
      <p>
        {report.PATH.FromShell
          ? "Programs are found with the PATH of your login shell."
          : `Programs are found with a fallback PATH: ${report.PATH.Reason}.`}
      </p>
      {noProfiles && (
        <button type="button" onClick={() => void create()}>
          Create config from example
        </button>
      )}
      {isMac() && items.some((it) => it.Name === "git" && !it.OK) && (
        <button type="button" onClick={() => void backend.app.InstallGit().catch((err) => setError(String(err)))}>
          Install git
        </button>
      )}
      <button type="button" onClick={() => void check()}>
        Check again
      </button>
      {error && <p role="alert">{error}</p>}
    </section>
  );
}
