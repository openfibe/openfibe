// Поведение, вид и данные (спека app-settings «Поведение, вид и данные»): тема,
// шрифт, клавиша отправки, уведомления и редактор — в ui_state; режим новых
// диалогов и срок снимков — в app.yaml; где лежат данные и удаление данных проекта.
import { useCallback, useEffect, useState } from "react";
import { useBackend } from "../api/backend";
import type { app } from "../api/models";
import {
  DEFAULT_FONT_SIZE,
  EDITOR,
  FONT_SIZE,
  FONT_SIZES,
  NOTIFICATIONS,
  SEND_KEY,
  parseFontSize,
  parseOn,
  parseSendKey,
  parseText,
  savePref,
  usePref,
} from "../prefs";
import { parseTheme, THEME } from "../theme";
import { delKey, errText, setKey, type Edit } from "./SettingsScreen";

const MIN_DAYS = 30;
const MAX_DAYS = 36500; // config.MaxSnapshotDays
const DEFAULT_DAYS = 30;

export function BehaviorSection({ s, saveApp }: { s: app.Settings; saveApp: (edits: Edit[]) => Promise<boolean> }) {
  const backend = useBackend();
  const theme = usePref(THEME, parseTheme);
  const font = usePref(FONT_SIZE, parseFontSize);
  const sendKey = usePref(SEND_KEY, parseSendKey);
  const notify = usePref(NOTIFICATIONS, parseOn);
  const editor = usePref(EDITOR, parseText);
  const [editorDraft, setEditorDraft] = useState<string | null>(null);
  const [editorNote, setEditorNote] = useState("");
  const [error, setError] = useState("");
  const savedDays = String(s.App.SnapshotDays || DEFAULT_DAYS);
  const [days, setDays] = useState(savedDays);

  const pref = (key: string, value: unknown) => {
    setError("");
    savePref(backend, key, value).catch((err) => setError(errText(err)));
  };
  const saveEditor = async () => {
    const v = (editorDraft ?? editor).trim();
    try {
      await backend.settings.CheckEditor(v);
    } catch (err) {
      setEditorNote(errText(err));
      return;
    }
    try {
      await savePref(backend, EDITOR, v);
      setEditorNote("Saved.");
    } catch (err) {
      setEditorNote(errText(err));
    }
  };
  const daysOK = /^[0-9]+$/.test(days.trim()) && Number(days.trim()) >= MIN_DAYS && Number(days.trim()) <= MAX_DAYS;
  const sizes: number[] = [];
  for (let n = FONT_SIZES[0]; n <= FONT_SIZES[1]; n++) sizes.push(n);

  return (
    <section aria-label="Appearance and behavior" className="settings-behavior">
      <h3>Appearance and behavior</h3>
      {error && <p className="error">{error}</p>}
      <label>
        Theme{" "}
        <select value={theme} onChange={(e) => pref(THEME, e.target.value)}>
          <option value="system">As the system</option>
          <option value="light">Light</option>
          <option value="dark">Dark</option>
        </select>
      </label>
      <label>
        Font size{" "}
        <select value={String(font)} onChange={(e) => pref(FONT_SIZE, Number(e.target.value))}>
          {sizes.map((n) => (
            <option key={n} value={String(n)}>
              {n === DEFAULT_FONT_SIZE ? `${n} (default)` : n}
            </option>
          ))}
        </select>
      </label>
      <label>
        Send with{" "}
        <select value={sendKey} onChange={(e) => pref(SEND_KEY, e.target.value)}>
          <option value="enter">Enter (Shift+Enter for a new line)</option>
          <option value="mod-enter">Cmd/Ctrl+Enter (Enter for a new line)</option>
        </select>
      </label>
      <label>
        New chats start in{" "}
        <select
          value={s.App.NewChatMode || "build"}
          onChange={(e) => void saveApp([e.target.value === "plan" ? setKey(["new_chat_mode"], "plan") : delKey(["new_chat_mode"])])}
        >
          <option value="build">Build</option>
          <option value="plan">Plan</option>
        </select>
      </label>
      <label>
        <input type="checkbox" checked={notify} onChange={() => pref(NOTIFICATIONS, !notify)} /> Notifications
      </label>
      <div className="row">
        <label>
          External editor{" "}
          <input value={editorDraft ?? editor} placeholder="the system editor" onChange={(e) => setEditorDraft(e.target.value)} />
        </label>
        <button type="button" onClick={() => void saveEditor()}>
          Save editor
        </button>
      </div>
      {editorNote && <p className={editorNote === "Saved." ? "muted" : "error"}>{editorNote}</p>}
      <div className="row">
        <label>
          Keep snapshots, days <input inputMode="numeric" value={days} onChange={(e) => setDays(e.target.value)} />
        </label>
        <button
          type="button"
          disabled={!daysOK || days.trim() === savedDays}
          onClick={() => {
            const n = Number(days.trim());
            void saveApp([n === DEFAULT_DAYS ? delKey(["snapshot_days"]) : setKey(["snapshot_days"], n)]);
          }}
        >
          Save snapshot period
        </button>
      </div>
      {!daysOK && <p className="error">
          From {MIN_DAYS} to {MAX_DAYS} days.
        </p>}
      <p className="muted">The app never asks for or stores credentials: Claude models run through your installed claude program.</p>
    </section>
  );
}

// size — байты для человека.
export function size(n: number): string {
  if (n < 1024) return `${n} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let v = n / 1024;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v.toFixed(1)} ${units[i]}`;
}

export function DataSection({ repo }: { repo: string }) {
  const backend = useBackend();
  const [d, setD] = useState<app.DataInfo | null>(null);
  const [error, setError] = useState("");
  const [confirm, setConfirm] = useState(false);

  const load = useCallback(async () => {
    try {
      setD(await backend.settings.Data(repo));
    } catch (err) {
      setError(errText(err));
    }
  }, [backend, repo]);
  useEffect(() => {
    void load();
  }, [load]);

  const remove = async () => {
    setConfirm(false);
    setError("");
    try {
      await backend.settings.DeleteProjectData(repo);
    } catch (err) {
      setError(errText(err));
    }
    await load();
  };

  const rows: [string, app.DataPath | undefined][] = [
    ["Chats", d?.Sessions],
    ["Snapshots", d?.Snapshots],
    ["fibe journal", d?.Journal],
  ];
  const chats = d?.Project.Chats ?? 0;
  return (
    <section aria-label="Data" className="settings-data">
      <h3>Data</h3>
      {error && <p className="error">{error}</p>}
      {d ? (
        <dl>
          {rows.map(([name, p]) => (
            <div key={name}>
              <dt>{name}</dt>
              <dd>
                <code>{p?.Path}</code> <span>{size(p?.Bytes ?? 0)}</span>
              </dd>
            </div>
          ))}
        </dl>
      ) : (
        !error && <p className="muted">Reading…</p>
      )}
      {repo && d && (
        <>
          <p>
            This project: {chats} {chats === 1 ? "chat" : "chats"}, {size(d.Project.SnapshotBytes)} of snapshots.
          </p>
          {confirm ? (
            <div className="confirm">
              <span>
                Delete {chats} {chats === 1 ? "chat" : "chats"} of {repo} and their snapshots? The project's files, .fibe/runs and the fibe journal stay.
              </span>{" "}
              <button type="button" onClick={() => void remove()}>
                Delete chats and snapshots
              </button>{" "}
              <button type="button" onClick={() => setConfirm(false)}>
                Keep
              </button>
            </div>
          ) : (
            <button type="button" disabled={chats === 0 && d.Project.SnapshotBytes === 0} onClick={() => setConfirm(true)}>
              Delete this project's chats and snapshots…
            </button>
          )}
        </>
      )}
    </section>
  );
}
