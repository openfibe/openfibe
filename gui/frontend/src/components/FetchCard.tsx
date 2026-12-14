// Карточка чтения страницы по адресу, который составила модель (chat-web).
import { useState } from "react";
import type { FetchPayload, chat } from "../api/models";

export interface FetchCardProps {
  card: number;
  fetch: FetchPayload;
  onDecide(card: number, d: chat.Decision): Promise<void>;
}

export function FetchCard({ card, fetch, onDecide }: FetchCardProps) {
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
  return (
    <div className="card permission" role="group" aria-label="Read this page?" data-waiting>
      <p>Read this page? The address did not come from you, a tool or a search.</p>
      <pre>{fetch.url}</pre>
      <p className="note">Site: {fetch.site}</p>
      <button type="button" disabled={busy} onClick={() => void decide({ allow: true, always: false, comment: "" })}>
        Once
      </button>
      <button type="button" disabled={busy} onClick={() => void decide({ allow: true, always: true, comment: "" })}>
        Always for {fetch.site}
      </button>
      <input aria-label="Why not (optional)" placeholder="Why not (optional)" value={comment} onChange={(e) => setComment(e.target.value)} />
      <button type="button" disabled={busy} onClick={() => void decide({ allow: false, always: false, comment: comment.trim() })}>
        Reject
      </button>
      {error && <p role="alert">{error}</p>}
    </div>
  );
}
