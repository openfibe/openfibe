// Полоса над полем ввода: программы git нет (desktop-app «Git не установлен»).
import { useState } from "react";
import { useBackend } from "../api/backend";
import { isMac } from "../shortcuts";

const reason = (e: unknown) => (e instanceof Error ? e.message : String(e));

export function GitNotice({ onCheck }: { onCheck: () => Promise<void> }) {
  const backend = useBackend();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const check = async () => {
    setBusy(true);
    setError("");
    await onCheck();
    setBusy(false);
  };
  return (
    <div role="status" aria-label="Git is not installed" className="helpers-notice">
      <p className="warning">
        OpenFibe needs git to edit files: it keeps the copies that let you roll edits back, and the swarm works through it. Until git is
        installed, the chat can only read files.
        {!isMac() && (
          <>
            {" "}
            Install it with <code>sudo apt install git</code> or <code>sudo dnf install git</code>, then check again.
          </>
        )}
      </p>
      <div className="helpers-actions">
        {isMac() && (
          <button type="button" onClick={() => void backend.app.InstallGit().catch((e) => setError(reason(e)))}>
            Install git
          </button>
        )}
        <button type="button" disabled={busy} onClick={() => void check()}>
          {busy ? "Checking…" : "Check again"}
        </button>
      </div>
      {error && (
        <p role="alert" className="error">
          {error}
        </p>
      )}
    </div>
  );
}
