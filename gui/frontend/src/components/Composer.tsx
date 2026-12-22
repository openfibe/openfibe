// Поле ввода диалога (задача 4.7): режим, модель, переключатель роя, подсказки «@» и «/»,
// черновик, очередь и индикатор контекста.
import { useCallback, useContext, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type ClipboardEvent, type DragEvent, type KeyboardEvent } from "react";
import { useBackend } from "../api/backend";
import type { chat } from "../api/models";
import type { SessionView } from "../chat/session";
import { lastTurn } from "../chat/tabs";
import { contextInfo, formatTokens } from "../chat/contextUse";
import { SLIDERS, paidCalls } from "../swarm/SwarmCard";
import { SEND_KEY, parseSendKey, usePref } from "../prefs";
import { EffortSelect, effortLevels, useCodexEfforts } from "./Effort";
import { GitNotice } from "./GitNotice";
import { HelpersNotice } from "./HelpersNotice";
import { SwarmRepository } from "./SwarmRepository";
import { useSwarmReady } from "./useSwarmReady";
import { TreeContext } from "./Worktree";
import { BranchLabel } from "../workspace/BranchLabel";
import { insert, rankFiles, rankSkills, trigger, type Trigger } from "../chat/suggest";
import { attachedImages, base64, canvasCodec, imageFiles, imageLimits, prepareImage, type Attached, type Codec } from "../chat/images";

// DRAFT_DELAY — пауза набора, после которой черновик уходит в ядро.
export const DRAFT_DELAY = 400;

const reason = (e: unknown) => (e instanceof Error ? e.message : String(e));

// NOT_AN_IMAGE — подсказка, когда перетащили не картинку.
export const NOT_AN_IMAGE = "Only images can be attached; mention project files with @";

export function Composer({ view, codec = canvasCodec, onOpenSettings }: { view: SessionView; codec?: Codec; onOpenSettings?: () => void }) {
  const backend = useBackend();
  const id = view.session.ID;
  const repo = view.session.Repo;
  const running = lastTurn(view)?.State === "running";
  // Метка ветки — у копии, где работает сеанс: своя копия чата или корень проекта.
  const workDir = useContext(TreeContext).root ?? repo;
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
  const targets = useMemo(() => chosen?.CodexModel != null && !chosen.Unavailable
    ? [{ name: model, model: chosen.CodexModel }] : [], [chosen, model]);
  const catalog = useCodexEfforts(repo, targets);
  const levels = effortLevels(chosen?.Efforts, catalog[model]);
  const paid = chosen ? chosen.Paid : !!view.agents[0]?.Paid;

  const perm = view.session.Permissions || "ask";
  const swarm = useSwarmReady(view);

  // Переключатель меняется сразу; ядро подтвердит событием session. Снимок роя этим
  // событием не обновляется, поэтому он — только для диалога без записанной цены.
  const current = view.session.Slider || view.swarm.Slider || "balanced";
  const [slider, setSlider] = useState(current);
  useEffect(() => setSlider(current), [current]);
  const pickSlider = (value: string) => {
    const was = slider;
    setSlider(value);
    backend.chat.SetSlider(id, value).catch((e) => {
      setSlider(was);
      fail(e);
    });
  };

  return (
    <>
      {swarm.ready.Needs === "git" && <GitNotice onCheck={swarm.check} />}
      <HelpersNotice view={view} paid={paid} onOpenSettings={onOpenSettings} />
      <div className="composer" aria-label="Message composer" role="group">
        <div className="composer-bar">
          <BranchLabel repo={workDir} sessionId={id} running={running} />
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
                  {modelMarks(m)}
                  {m.Unavailable ? ` — ${m.Unavailable}` : ""}
                </option>
              ))}
            </select>
            {paid && <span className="paid">paid</span>}
            {chosen?.WebSearch && <span className="search-mark">search</span>}
          </label>
          {(levels.length > 0 || view.session.Effort) && (
            <label className="chat-effort">
              Effort
              <EffortSelect label="Reasoning effort" levels={levels} value={view.session.Effort ?? ""}
                inherited={chosen?.ModeEffort?.[current]}
                onChange={(value) => backend.chat.SetEffort(id, model, value).catch(fail)} />
            </label>
          )}
          <div className="composer-policy">
            <label className="permissions">
              <span className="sr-only">Permissions</span>
              <select aria-label="Permissions" value={perm} onChange={(e) => backend.chat.SetPermissions(id, e.target.value).catch(fail)}>
                {PERMISSIONS.map((p) => {
                  const off = p.value === "sandbox" && !view.sandboxReady && perm !== "sandbox";
                  return (
                    <option key={p.value} value={p.value} disabled={off} title={off ? SANDBOX_MISSING : p.hint}>
                      {p.label}
                    </option>
                  );
                })}
              </select>
              {perm !== "ask" && <span className={perm === "allow" ? "perm-mark danger" : "perm-mark"}>{PERMISSIONS.find((p) => p.value === perm)?.mark}</span>}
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
          </div>
          <ContextMeter view={view} running={running} onError={fail} />
        </div>
        <Queue view={view} onError={fail} />
        <Input key={id} view={view} running={running} swarm={swarm.ready} onSwarmReady={swarm.set} codec={codec} onError={fail} onSent={() => setError("")} />
        {error && (
          <p role="alert" className="error">
            {error}
          </p>
        )}
      </div>
    </>
  );
}

// PERMISSIONS — режимы разрешений диалога (chat-permissions): что делать с
// командой не из списка и адресом без источника.
const PERMISSIONS = [
  { value: "ask", label: "Ask", mark: "", hint: "Ask before commands outside the list and unknown addresses" },
  { value: "allow", label: "Allow all", mark: "allow all", hint: "Run any command and read any address without asking" },
  { value: "deny", label: "Deny", mark: "deny", hint: "Refuse anything that would need your approval, without asking" },
  { value: "sandbox", label: "Sandbox", mark: "sandbox", hint: "Run commands outside the list in the sandbox: no network, read-only copy, secrets hidden" },
];

// SANDBOX_MISSING — почему режим Sandbox недоступен.
export const SANDBOX_MISSING = "Needs the sandbox section in the global config (Settings, Swarm runs)";

// modelMarks — пометки модели в списке: платная, с поиском (chat-web).
function modelMarks(m: chat.ModelChoice): string {
  const marks = [m.Paid && "paid", m.WebSearch && "search"].filter(Boolean);
  return marks.length > 0 ? ` (${marks.join(", ")})` : "";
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
                  {m.Searches > 0 && `, ${m.Searches} web ${m.Searches === 1 ? "search" : "searches"}`}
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
          <span className="queued-text" title={q.text}>{q.text}</span>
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
  onSwarmReady,
  codec,
  onError,
  onSent,
}: {
  view: SessionView;
  running: boolean;
  swarm: chat.SwarmReady; // почему рой не запустить и чего из git не хватает
  onSwarmReady: (r: chat.SwarmReady) => void;
  codec: Codec;
  onError: (e: unknown) => void;
  onSent: () => void;
}) {
  const backend = useBackend();
  const id = view.session.ID;
  const repo = view.session.Repo;
  // Подсказки «@» и «/» — из копии чата: ход читает файлы и навыки там же.
  const { tree, root: treeRoot, loading } = useContext(TreeContext);
  const root = treeRoot ?? repo;
  const needsCopy = loading || tree?.State === "choose";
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
  const generation = useRef(0);
  useLayoutEffect(() => {
    setFiles(null);
    setSkills(null);
    return () => {
      generation.current++;
    };
  }, [root]);
  useEffect(() => {
    const n = generation.current;
    const failed = (err: unknown) => {
      if (n === generation.current) onError(err);
    };
    if (t?.kind === "file" && files === null) {
      setFiles([]);
      backend.chat.Files(root).then((l) => {
        if (n === generation.current) setFiles(l ?? []);
      }, failed);
    }
    if (t?.kind === "skill" && skills === null) {
      setSkills([]);
      backend.chat.Skills(root).then((l) => {
        if (n === generation.current) setSkills(l ?? []);
      }, failed);
    }
  }, [t?.kind, files, skills, backend, root, onError]);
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

  // Картинки поля (chat-images): живут по диалогу, пока открыто окно.
  const [images, setImagesState] = useState<Attached[]>(() => attachedImages.get(id) ?? []);
  const setImages = (next: Attached[]) => {
    attachedImages.set(id, next);
    setImagesState(next);
  };
  const [hint, setHint] = useState("");
  const addFiles = async (files: File[]) => {
    try {
      const limits = await imageLimits(() => backend.chat.ImageLimits());
      const added: Attached[] = [];
      for (const f of files) {
        const blob = await prepareImage(f, limits, codec);
        let name = f.name || "pasted image";
        if (blob !== f) name = name.replace(/\.[^.]*$/, "") + (blob.type === "image/png" ? ".png" : ".jpg");
        added.push({ key: `${Date.now()}-${Math.random()}`, name, mediaType: blob.type, data: await base64(blob) });
      }
      const next = [...(attachedImages.get(id) ?? []), ...added];
      if (next.length > limits.MaxCount) throw new Error(`at most ${limits.MaxCount} images per message`);
      setImages(next);
    } catch (e) {
      onError(e);
    }
  };
  const onPaste = (e: ClipboardEvent) => {
    const { images: found } = imageFiles(e.clipboardData?.files);
    if (found.length === 0) return;
    e.preventDefault();
    void addFiles(found);
  };
  const onDrop = (e: DragEvent) => {
    const { images: found, others } = imageFiles(e.dataTransfer?.files);
    if (found.length === 0 && others.length === 0) return;
    e.preventDefault();
    setHint(others.length > 0 ? NOT_AN_IMAGE : "");
    if (found.length > 0) void addFiles(found);
  };

  const [sending, setSending] = useState(false);
  const [route, setRoute] = useState("auto");
  const selectable = view.session.Mode === "build" && !["active", "paused"].includes(view.follow?.State ?? "");
  // Рою не хватает репозитория или коммита: кнопка объясняет и предлагает создать.
  const creatable = swarm.Needs === "repository" || swarm.Needs === "commit";
  const [creating, setCreating] = useState(false);
  // send отправляет текст сообщением или, по кнопке роя, предлагает его рою:
  // карточка прогона ждёт подтверждения. Рой картинок не берёт.
  const send = async (toSwarm = false) => {
    const value = text;
    if (needsCopy || (!value.trim() && images.length === 0) || sending || (toSwarm && images.length > 0)) return;
    setSending(true);
    try {
      if (toSwarm) await backend.chat.ProposeSwarm(id, value);
      else {
        const input = images.map((im) => ({ Name: im.name, Data: im.data }));
        if (selectable && route !== "auto") await backend.chat.SendRouted(id, route, value, input);
        else await backend.chat.Send(id, value, input);
        setRoute("auto");
      }
      setText("");
      setCaret(0);
      save("");
      setImages([]);
      setHint("");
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
    <div
      className="input"
      onDragOver={(e) => {
        if (e.dataTransfer?.types?.includes("Files")) e.preventDefault();
      }}
      onDrop={onDrop}
    >
      {images.length > 0 && (
        <ul className="attached" aria-label="Attached images">
          {images.map((im) => (
            <li key={im.key}>
              <img src={`data:${im.mediaType};base64,${im.data}`} alt={im.name} />
              <button type="button" aria-label={`Remove image ${im.name}`} onClick={() => setImages(images.filter((x) => x.key !== im.key))}>
                ×
              </button>
            </li>
          ))}
        </ul>
      )}
      {hint && (
        <p className="note" role="status">
          {hint}
        </p>
      )}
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
        onPaste={onPaste}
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
      {creating && (
        <SwarmRepository
          repo={repo}
          onCancel={() => setCreating(false)}
          onCreated={(r) => {
            setCreating(false);
            onSwarmReady(r);
          }}
        />
      )}
      {selectable && (
        <select className="execution-route" aria-label="Execution" value={route} onChange={e => setRoute(e.target.value)} disabled={sending}>
          <option value="auto">Auto · may use paid</option>
          <option value="local">Local · 0 paid</option>
          <option value="chat">Chat · selected model</option>
        </select>
      )}
      <div className="input-actions">
        <button type="button" disabled={needsCopy || (!text.trim() && images.length === 0) || sending} onClick={() => void send()}>
          {running ? "Queue" : "Send"}
        </button>
        <details className="action-menu" onKeyDown={e => {
          if (e.key === "Escape") e.currentTarget.open = false;
        }}>
          <summary aria-label="More actions" title="More actions">+</summary>
        <button
          type="button"
          disabled={needsCopy || !text.trim() || sending || (!!swarm.Unavailable && !creatable) || images.length > 0}
          title={images.length > 0 ? "The swarm takes text only; remove the images to hand the task to the swarm" : swarm.Unavailable || "Propose this task to the swarm; it starts after you confirm"}
          onClick={e => {
            e.currentTarget.closest("details")!.open = false;
            if (creatable) setCreating(true);
            else void send(true);
          }}
        >
          Propose swarm run
        </button>

        </details>
        {running && (
          <button type="button" onClick={() => backend.chat.Stop(id).catch(onError)}>
            Stop
          </button>
        )}
      </div>
    </div>
  );
}
