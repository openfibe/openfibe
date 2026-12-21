// Лента диалога: сообщения, рассуждения, инструменты; прокрутка следует за
// ответом, только пока пользователь внизу.
import { Component, useContext, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { MessageActionsContext } from "../chat/actions";
import type { FeedItem } from "../feed/items";
import type { SessionView } from "../chat/session";
import { SwarmCard, type OpenRun } from "../swarm/SwarmCard";
import { LocalCard } from "./LocalCard";
import { Markdown, type OpenFile } from "./Markdown";
import { ImageStrip } from "./ChatImage";
import { ToolCall } from "./ToolCall";
import { Sources, WebSearch } from "./WebSearch";

// NEAR_BOTTOM — насколько выше конца ещё считается «внизу», пикселей.
const NEAR_BOTTOM = 40;

export function Feed({
  items,
  notices = [],
  view,
  onOpenFile,
  onOpenRun,
}: {
  items: FeedItem[];
  notices?: string[];
  view?: SessionView; // для карточек прогонов роя
  onOpenFile?: OpenFile;
  onOpenRun?: OpenRun;
}) {
  const box = useRef<HTMLDivElement>(null);
  const [atBottom, setAtBottom] = useState(true);
  const [behind, setBehind] = useState(false);

  // Новое содержимое: внизу — прокрутить к концу, выше — предложить перейти.
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    if (atBottom) el.scrollTop = el.scrollHeight;
    else setBehind(true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [items, notices]);

  const onScroll = () => {
    const el = box.current!;
    const bottom = el.scrollHeight - el.scrollTop - el.clientHeight <= NEAR_BOTTOM;
    setAtBottom(bottom);
    if (bottom) setBehind(false);
  };

  const jump = () => {
    const el = box.current!;
    el.scrollTop = el.scrollHeight;
    setAtBottom(true);
    setBehind(false);
  };

  return (
    <div className="feed-wrap">
      <div className="feed" ref={box} onScroll={onScroll} role="log" aria-label="Chat feed">
        {items.map((it) => (
          <ItemBoundary key={it.key}>
            <Item it={it} view={view} onOpenFile={onOpenFile} onOpenRun={onOpenRun} />
          </ItemBoundary>
        ))}
        {notices.map((n, i) => (
          <p key={`notice-${i}`} className="notice">
            {n}
          </p>
        ))}
      </div>
      {behind && (
        <button type="button" className="jump" onClick={jump}>
          Jump to latest
        </button>
      )}
    </div>
  );
}

function MessageTools({ message }: { message: number }) {
  const actions = useContext(MessageActionsContext);
  if (!actions) return null;
  return (
    <div className="msg-tools">
      <button type="button" disabled={!!actions.locked} title={actions.locked || undefined} onClick={() => actions.revert(message)}>
        Revert…
      </button>
      <button type="button" onClick={() => actions.fork(message)}>
        Fork
      </button>
    </div>
  );
}

// Item — отдельный компонент, чтобы ошибку в разборе элемента ловила его граница.
function Item({ it, view, onOpenFile, onOpenRun }: { it: FeedItem; view?: SessionView; onOpenFile?: OpenFile; onOpenRun?: OpenRun }) {
  switch (it.kind) {
    case "local":
      return view ? <LocalCard attempt={it.attempt} id={view.session.ID} /> : null;
    case "failure":
      return <p className="notice error" role="alert" style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>{it.text}</p>;
    case "user":
      return (
        <div className="msg user">
          {it.text && <Markdown text={it.text} onOpenFile={onOpenFile} breaks />}
          {it.images && <ImageStrip session={view?.session.ID ?? ""} images={it.images} />}
          <MessageTools message={it.message} />
        </div>
      );
    case "text":
      return (
        <div className={`msg assistant${it.streaming ? " streaming" : ""}`}>
          <Markdown text={it.text} onOpenFile={onOpenFile} />
          {it.sources && <Sources sources={it.sources} />}
        </div>
      );
    case "search":
      return <WebSearch item={it} />;
    case "thinking":
      return (
        <details className="thinking">
          <summary>{it.streaming ? "Thinking…" : "Thinking"}</summary>
          <pre>{it.text}</pre>
        </details>
      );
    case "tool":
      return <ToolCall item={it} onOpenFile={onOpenFile} session={view?.session.ID ?? ""} />;
    case "card":
      return <p className="notice">Waiting for your decision ({it.card.Kind}).</p>;
    case "run":
      return view ? <SwarmCard run={it.run} view={view} onOpenRun={onOpenRun} /> : null;
  }
}

// ItemBoundary — ошибка отрисовки одного элемента не снимает ленту и окно:
// вместо элемента — строка с причиной.
// Признак — отдельный флаг: у ошибки может не быть текста. Новый элемент — новый key и новая граница.
class ItemBoundary extends Component<{ children: ReactNode }, { failed: boolean; error: string }> {
  state = { failed: false, error: "" };

  static getDerivedStateFromError(e: unknown) {
    return { failed: true, error: (e instanceof Error ? e.message : String(e)) || "unknown error" };
  }

  render() {
    if (this.state.failed) return <p className="notice error">This item cannot be shown: {this.state.error}</p>;
    return this.props.children;
  }
}
