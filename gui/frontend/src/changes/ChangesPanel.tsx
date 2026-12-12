// Список изменений (desktop-app «Просмотр изменений»): незакоммиченное в рабочей
// копии или сделанное текущим диалогом. Обновляется, пока окно видно.
import { useCallback, useEffect, useRef, useState } from "react";
import { usePoll } from "../api/usePoll";
import { useBackend } from "../api/backend";
import type { chat } from "../api/models";
import { DiffStat } from "../components/DiffView";

// CHANGES_POLL — как часто список перечитывается: дешевле не выйдет, git diff на каждый раз.
export const CHANGES_POLL = 2000;

type Source = "working" | "chat";

// same — открытый диф не устарел: у большого дифа меняется только счёт строк.
const same = (a: chat.FileDiff | null, b: chat.FileDiff | null) =>
  a?.Patch === b?.Patch && a?.Added === b?.Added && a?.Removed === b?.Removed && a?.Large === b?.Large;

export function ChangesPanel({
  repo,
  chat: chatId,
  selected,
  onSelect,
}: {
  repo: string;
  chat: string | null;
  selected: string | null;
  onSelect: (file: chat.FileDiff | null) => void;
}) {
  const backend = useBackend();
  const [mode, setMode] = useState<Source>("working");
  const source: Source = chatId ? mode : "working";
  const fetch = useCallback(
    () => (source === "chat" && chatId ? backend.chat.SessionChanges(chatId) : backend.chat.WorkingChanges(repo)),
    [backend, repo, chatId, source],
  );
  const { value: changes, error, refresh } = usePoll(fetch, CHANGES_POLL);
  const sel = useRef({ selected, onSelect, shown: null as chat.FileDiff | null });
  sel.current.selected = selected;
  sel.current.onSelect = onSelect;

  // Открытый диф идёт за списком: изменился — обновляется, пропал — закрывается.
  useEffect(() => {
    if (!changes) return;
    const s = sel.current;
    const f = (changes.Files ?? []).find((x) => x.Path === s.selected) ?? null;
    if (!same(f, s.shown)) {
      if (s.shown !== null || f === null) s.onSelect(f);
      s.shown = f;
    }
  }, [changes]);

  const pick = (f: chat.FileDiff) => {
    sel.current.shown = f;
    onSelect(f);
  };

  const files = changes?.Files ?? [];
  return (
    <div className="changes">
      <div className="changes-bar">
        <span className="segmented">
          {(["working", "chat"] as const).map((v) => (
            <button key={v} type="button" aria-pressed={source === v} disabled={v === "chat" && !chatId} onClick={() => setMode(v)}>
              {v === "working" ? "Working copy" : "This chat"}
            </button>
          ))}
        </span>
        <button type="button" aria-label="Refresh changes" title="Refresh changes" onClick={refresh}>
          ↻
        </button>
      </div>
      {error && (
        <p role="alert" className="notice error">
          {error}
        </p>
      )}
      {changes?.Unavailable ? (
        <p className="notice">{changes.Unavailable}</p>
      ) : changes && files.length === 0 ? (
        <p className="empty">No changes</p>
      ) : (
        <ul className="changes-list">
          {files.map((f) => (
            <li key={f.Path}>
              <button type="button" aria-current={f.Path === selected} onClick={() => pick(f)} title={f.Path}>
                <span className="change-path">{f.Path}</span> <DiffStat file={f} />
              </button>
            </li>
          ))}
        </ul>
      )}
      {(changes?.Omitted ?? 0) > 0 && <p className="notice">{changes?.Omitted} more files not shown</p>}
    </div>
  );
}
