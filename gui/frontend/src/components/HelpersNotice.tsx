// Полоса над полем ввода: платная модель работает без дешёвых помощников — почему и
// что сделать (warn-unavailable-helpers).
import { useCallback, useEffect, useRef, useState } from "react";
import { useBackend } from "../api/backend";
import type { SessionView } from "../chat/session";
import { lastTurn } from "../chat/tabs";
import { forgetFixed, hideCauses, isHidden, warningOf, type Warning } from "../chat/helpers";

export function HelpersNotice({ view, paid, onOpenSettings }: { view: SessionView; paid: boolean; onOpenSettings?: () => void }) {
  const backend = useBackend();
  const { ID: id, Repo: repo, Mode: mode, Model: model, Slider: slider } = view.session;
  const [warning, setWarning] = useState<Warning | null>(null);
  const [busy, setBusy] = useState(false);
  // Применяется ответ только на последний запрос.
  const asked = useRef(0);
  const check = useCallback(() => {
    const n = ++asked.current;
    const last = () => n === asked.current;
    setBusy(true);
    backend.chat
      .Helpers(id)
      .then(
        (h) => {
          if (!last()) return;
          const w = h ? warningOf(h) : null;
          if (h) forgetFixed(repo, w, mode === "plan");
          setWarning(w);
        },
        () => last() && setWarning(null),
      )
      .finally(() => last() && setBusy(false));
  }, [backend, id, repo, mode]);
  // Режим, модель и цена — из события session: до него ядро отвечало бы по прежним.
  const turn = lastTurn(view);
  const running = turn?.State === "running";
  useEffect(() => {
    if (paid) check();
    return () => {
      asked.current++;
    };
  }, [check, paid, model, slider, turn?.Number, running]);

  if (!paid || !warning || isHidden(repo, warning)) return null;
  return (
    <div role="status" aria-label="Helpers unavailable" className="helpers-notice">
      <p className="warning">{warning.text}</p>
      <div className="helpers-actions">
        <button type="button" disabled={busy} onClick={check}>
          {busy ? "Checking…" : "Check again"}
        </button>
        {warning.settings && onOpenSettings && (
          <button type="button" onClick={onOpenSettings}>
            Open Settings
          </button>
        )}
        <button
          type="button"
          onClick={() => {
            hideCauses(repo, warning);
            setWarning(null);
          }}
        >
          Hide
        </button>
      </div>
    </div>
  );
}
