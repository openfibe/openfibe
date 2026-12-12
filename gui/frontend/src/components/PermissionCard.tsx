// Карточка разрешения на команду не из белого списка.
import { useState } from "react";
import type { CommandPayload, chat } from "../api/models";

export interface PermissionCardProps {
  card: number;
  command: CommandPayload;
  onDecide(card: number, d: chat.Decision): Promise<void>;
}

export function PermissionCard({ card, command, onDecide }: PermissionCardProps) {
  const [comment, setComment] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const decide = async (d: chat.Decision) => {
    setBusy(true);
    setError("");
    try {
      await onDecide(card, d);
    } catch (err) {
      setError(String(err));
      setBusy(false);
    }
  };
  const secrets = command.secrets ?? [];
  return (
    <div className="card permission" role="group" aria-label="Run this command?" data-waiting>
      <p>Run this command?</p>
      <pre>{command.command}</pre>
      {secrets.length > 0 && (
        <p className="warning">
          The command names secret files: {secrets.join(", ")}. If you allow it, its output goes to the model.
        </p>
      )}
      <button type="button" disabled={busy} onClick={() => void decide({ allow: true, always: false, comment: "" })}>
        Allow
      </button>
      <button type="button" disabled={busy} onClick={() => void decide({ allow: true, always: true, comment: "" })}>
        Always allow in this chat
      </button>
      <input aria-label="Why not (optional)" placeholder="Why not (optional)" value={comment} onChange={(e) => setComment(e.target.value)} />
      <button type="button" disabled={busy} onClick={() => void decide({ allow: false, always: false, comment: comment.trim() })}>
        Deny
      </button>
      {error && <p role="alert">{error}</p>}
    </div>
  );
}
