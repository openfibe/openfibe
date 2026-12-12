// Поле ввода диалога (задача 4.7): режим, модель, переключатель роя, подсказки «@» и «/»,
// черновик, очередь и индикатор контекста.
import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { useBackend } from "../api/backend";
import type { chat } from "../api/models";
import type { SessionView } from "../chat/session";
import { lastTurn } from "../chat/tabs";
import { contextInfo, formatTokens } from "../chat/contextUse";
import { SLIDERS, paidCalls } from "../swarm/SwarmCard";
import { SEND_KEY, parseSendKey, usePref } from "../prefs";
import { insert, rankFiles, rankSkills, trigger, type Trigger } from "../chat/suggest";

// DRAFT_DELAY — пауза набора, после которой черновик уходит в ядро.
export const DRAFT_DELAY = 400;

const reason = (e: unknown) => (e instanceof Error ? e.message : String(e));

export function Composer({ view }: { view: SessionView }) {
  const backend = useBackend();
  const id = view.session.ID;
  const repo = view.session.Repo;
  const running = lastTurn(view)?.State === "running";
  const [error, setError] = useState("");
  const fail = useCallback((e: unknown) => setError(reason(e)), []);

  // Список моделей проекта: пометка «paid» и причины недоступности.
  const [models, setModels] = useState<chat.ModelChoice[]>([]);
  useEffect(() => {
    let live = true;
    void backend.chat
      .Models(repo)
      .then((list) => live && setModels(list ?? []))
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [backend, repo]);
  const model = view.session.Model;
  const chosen = models.find((m) => m.Name === model);
  const paid = chosen ? chosen.Paid : !!view.agents[0]?.Paid;

  // Переключатель меняется сразу; ядро подтвердит событием session.
  const [slider, setSlider] = useState(view.swarm.Slider || view.session.Slider || "balanced");
  useEffect(() => setSlider(view.swarm.Slider || view.session.Slider || "balanced"), [view.swarm.Slider, view.session.Slider]);
  const pickSlider = (value: string) => {
    const was = slider;
    setSlider(value);
    backend.chat.SetSlider(id, value).catch((e) => {
      setSlider(was);
      fail(e);
    });
  };

  return (
    <div className="composer" aria-label="Message composer" role="group">
      <div className="composer-bar">
        <div role="radiogroup" aria-label="Mode" className="segmented">
          {[
            { value: "build", label: "Build" },
            { value: "plan", label: "Plan" },
          ].map((m) => (
            <label key={m.value}>
              <input
                type="radio"
                name={`mode-${id}`}
                checked={view.session.Mode === m.value}
                onChange={() => backend.chat.SetMode(id, m.value).catch(fail)}
              />
              {m.label}
            </label>
          ))}
        </div>
        <label className="model">
          <span className="sr-only">Model</span>
          <select aria-label="Model" value={model} onChange={(e) => backend.chat.SetModel(id, e.target.value).catch(fail)}>
            {!chosen && <option value={model}>{model || "No model"}</option>}
            {models.map((m) => (
              <option key={m.Name} value={m.Name} disabled={!!m.Unavailable} title={m.Unavailable || undefined}>
                {m.Name}
                {m.Paid ? " (paid)" : ""}
                {m.Unavailable ? ` — ${m.Unavailable}` : ""}
              </option>
            ))}
          </select>
          {paid && <span className="paid">paid</span>}
        </label>
        <div role="radiogroup" aria-label="Swarm price" className="segmented">
          {SLIDERS.map((s) => {
            const cap = view.swarm.Ceilings?.[s.value];
            return (
              <label key={s.value} title={cap === undefined ? undefined : `At most ${paidCalls(cap)} per swarm run`}>
                <input type="radio" name={`slider-${id}`} checked={slider === s.value} onChange={() => pickSlider(s.value)} />
                {s.label}
                {cap !== undefined && <span className="cap"> ≤{cap} paid</span>}
              </label>
            );
          })}
        </div>
        <ContextMeter view={view} running={running} onError={fail} />
      </div>
      <Queue view={view} onError={fail} />
      <Input key={id} view={view} running={running} swarm={view.swarm.Unavailable} onError={fail} onSent={() => setError("")} />
      {error && (
        <p role="alert" className="error">
          {error}
        </p>
      )}
    </div>
  );
}

function ContextMeter({ view, running, onError }: { view: SessionView; running: boolean; onError: (e: unknown) => void }) {
  const backend = useBackend();
  const [open, setOpen] = useState(false);
  const u = view.context;
  const info = contextInfo(u);
  const compactions = view.compactions.filter((c) => !c.RevertedBy).length;
  const paid = view.agents[0]?.Paid ?? false;
  const models = view.usage.Models ?? [];
  return (
    <div className="context">
      <button type="button" aria-expanded={open} aria-label={info.known ? `Context: ${info.label}` : info.label} onClick={() => setOpen(!open)}>
        {info.percent !== null && (
          <span className="meter" aria-hidden>
            <span className="fill" style={{ width: `${Math.min(info.percent, 100)}%` }} />
            {info.mark !== null && <span className="mark" style={{ left: `${info.mark * 100}%` }} />}
          </span>
        )}
        {info.label}
      </button>
      {u?.Compacting ? <span className="context-note">Compacting…</span> : info.soon && <span className="context-note">Compacting soon</span>}
      {open && (
        <div className="context-details" role="dialog" aria-label="Context details">
          <dl>
            <dt>Tokens</dt>
            <dd>{info.known ? formatTokens(u.Used) : "unknown"}</dd>
            <dt>Window</dt>
            <dd>{u?.Window > 0 ? formatTokens(u.Window) : "unknown"}</dd>
            <dt>Compacts at</dt>
            <dd>{u?.Threshold > 0 ? formatTokens(u.Threshold) : "unknown"}</dd>
            <dt>Compactions</dt>
            <dd>{compactions}</dd>
            <dt>Paid turns</dt>
            <dd>{view.usage.PaidTurns}</dd>
          </dl>
          {models.length > 0 && (
            <ul className="usage" aria-label="Tokens by model">
              {models.map((m) => (
                <li key={m.Model}>
                  {m.Model}
                  {m.Paid && (
                    <>
                      {" "}
                      <span className="paid">paid</span>
                    </>
                  )}
                  : {formatTokens(m.InputTokens)} in / {formatTokens(m.OutputTokens)} out
                </li>
              ))}
            </ul>
          )}
          <button type="button" disabled={running || u?.Compacting} onClick={() => backend.chat.Compact(view.session.ID).catch(onError)}>
            Compact now
          </button>
          {paid && <p className="context-note">Compacting with a paid model counts as a paid turn.</p>}
        </div>
      )}
    </div>
  );
}

function Queue({ view, onError }: { view: SessionView; onError: (e: unknown) => void }) {
  const backend = useBackend();
  if (view.queue.length === 0) return null;
  return (
    <ul className="queue" aria-label="Queued messages">
      {view.queue.map((q) => (
        <li key={q.id}>
          <span className="queued-text">{q.text}</span>
          <button type="button" aria-label={`Remove queued message: ${q.text}`} onClick={() => backend.chat.Unqueue(view.session.ID, q.id).catch(onError)}>
            Remove
          </button>
        </li>
      ))}
    </ul>
  );
}

type Choice = { value: string; label: string; detail?: string };

function Input({
  view,
  running,
  swarm,
  onError,
  onSent,
}: {
  view: SessionView;
  running: boolean;
  swarm: string; // почему рой не запустить; "" — можно
  onError: (e: unknown) => void;
  onSent: () => void;
}) {
  const backend = useBackend();
  const id = view.session.ID;
  const repo = view.session.Repo;
  const listId = useId();
  const area = useRef<HTMLTextAreaElement>(null);
  const [text, setText] = useState(view.session.Draft);
  // synced — черновик, который ядро уже знает; чужая смена (откат вернул текст) его меняет.
  const synced = useRef(view.session.Draft);
  const latest = useRef(text);
  latest.current = text;
  useEffect(() => {
    const draft = view.session.Draft;
    if (draft !== synced.current) {
      synced.current = draft;
      setText(draft);
    }
  }, [view.session.Draft]);

  const save = useCallback(
    (value: string) => {
      if (value === synced.current) return;
      synced.current = value;
      backend.chat.SetDraft(id, value).catch(onError);
    },
    [backend, id, onError],
  );
  useEffect(() => {
    const t = setTimeout(() => save(text), DRAFT_DELAY);
    return () => clearTimeout(t);
  }, [text, save]);
  // Уход со вкладки и закрытие окна не теряют набранное.
  useEffect(() => {
    const flush = () => save(latest.current);
    window.addEventListener("pagehide", flush);
    return () => {
      window.removeEventListener("pagehide", flush);
      flush();
    };
  }, [save]);

  // Подсказки.
  const [files, setFiles] = useState<string[] | null>(null);
  const [skills, setSkills] = useState<chat.SkillChoice[] | null>(null);
  const [caret, setCaret] = useState(0);
  const [active, setActive] = useState(0);
  const [closed, setClosed] = useState<string | null>(null);
  const t: Trigger | null = trigger(text.slice(0, caret));
  useEffect(() => {
    if (t?.kind === "file" && files === null) {
      setFiles([]);
      backend.chat.Files(repo).then((l) => setFiles(l ?? []), onError);
    }
    if (t?.kind === "skill" && skills === null) {
      setSkills([]);
      backend.chat.Skills(repo).then((l) => setSkills(l ?? []), onError);
    }
  }, [t?.kind, files, skills, backend, repo, onError]);
  const key = t ? `${t.kind}:${t.start}:${t.query}` : null;
  let choices: Choice[] = [];
  if (t && key !== closed) {
    choices =
      t.kind === "file"
        ? rankFiles(files ?? [], t.query).map((p) => ({ value: p, label: p }))
        : rankSkills(skills ?? [], t.query).map((s) => ({ value: s.Name, label: "/" + s.Name, detail: s.Description }));
  }
  const open = choices.length > 0;
  const pick = (c: Choice) => {
    if (!t) return;
    const next = insert(text, caret, t, c.value);
    setText(next.text);
    setCaret(next.caret);
    setActive(0);
    place.current = next.caret;
  };
  // Каретка за вставленным ставится сразу после отрисовки нового текста.
  const place = useRef<number | null>(null);
  useLayoutEffect(() => {
    if (place.current === null || !area.current) return;
    area.current.focus();
    area.current.setSelectionRange(place.current, place.current);
    place.current = null;
  });

  const [sending, setSending] = useState(false);
  // send отправляет текст сообщением или, по кнопке роя, предлагает его рою:
  // карточка прогона ждёт подтверждения.
  const send = async (toSwarm = false) => {
    const value = text;
    if (!value.trim() || sending) return;
    setSending(true);
    try {
      if (toSwarm) await backend.chat.ProposeSwarm(id, value);
      else await backend.chat.Send(id, value);
      setText("");
      setCaret(0);
      save("");
      onSent();
    } catch (e) {
      onError(e);
    } finally {
      setSending(false);
    }
  };

  const sendKey = usePref(SEND_KEY, parseSendKey);
  const onKey = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.nativeEvent.isComposing) return;
    if (open) {
      if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        e.preventDefault();
        const step = e.key === "ArrowDown" ? 1 : choices.length - 1;
        setActive((active + step) % choices.length);
        return;
      }
      if (e.key === "Enter" || e.key === "Tab") {
        e.preventDefault();
        pick(choices[Math.min(active, choices.length - 1)]);
        return;
      }
      if (e.key === "Escape") {
        e.preventDefault();
        setClosed(key);
        return;
      }
    }
    // Клавиша отправки из настроек: Enter или Cmd/Ctrl+Enter (тогда Enter — новая строка).
    if (e.key === "Enter" && !e.shiftKey && (sendKey === "enter" || e.metaKey || e.ctrlKey)) {
      e.preventDefault();
      void send();
    }
  };

  const track = () => setCaret(area.current?.selectionStart ?? 0);
  const current = open ? Math.min(active, choices.length - 1) : -1;
  return (
    <div className="input">
      <textarea
        ref={area}
        aria-label="Message"
        placeholder="Ask, or describe a task. @ adds a file, / picks a skill"
        value={text}
        rows={3}
        role="combobox"
        aria-expanded={open}
        aria-controls={listId}
        aria-autocomplete="list"
        aria-activedescendant={open ? `${listId}-${current}` : undefined}
        onChange={(e) => {
          setText(e.target.value);
          setCaret(e.target.selectionStart);
          setActive(0);
        }}
        onSelect={track}
        onClick={track}
        onKeyDown={onKey}
      />
      {open && (
        <ul id={listId} role="listbox" aria-label={t?.kind === "file" ? "Files" : "Skills"} className="suggest">
          {choices.map((c, i) => (
            <li
              key={c.value}
              id={`${listId}-${i}`}
              role="option"
              aria-selected={i === current}
              onMouseDown={(e) => {
                e.preventDefault();
                pick(c);
              }}
            >
              {c.label}
              {c.detail && <span className="detail"> — {c.detail}</span>}
            </li>
          ))}
        </ul>
      )}
      <div className="input-actions">
        <button type="button" disabled={!text.trim() || sending} onClick={() => void send()}>
          {running ? "Queue" : "Send"}
        </button>
        <button type="button" disabled={!text.trim() || sending || !!swarm} title={swarm || "Propose this task to the swarm; it starts after you confirm"} onClick={() => void send(true)}>
          Hand to swarm
        </button>
        {running && (
          <button type="button" onClick={() => backend.chat.Stop(id).catch(onError)}>
            Stop
          </button>
        )}
      </div>
    </div>
  );
}
