// Лента диалога: сообщения, рассуждения, инструменты; прокрутка следует за
// ответом, только пока пользователь внизу.
import { useLayoutEffect, useRef, useState } from "react";
import type { FeedItem } from "../feed/items";
import { Markdown, type OpenFile } from "./Markdown";
import { ToolCall } from "./ToolCall";

// NEAR_BOTTOM — насколько выше конца ещё считается «внизу», пикселей.
const NEAR_BOTTOM = 40;

export function Feed({ items, notices = [], onOpenFile }: { items: FeedItem[]; notices?: string[]; onOpenFile?: OpenFile }) {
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
        {items.map((it) => {
          switch (it.kind) {
            case "user":
              return (
                <div key={it.key} className="msg user">
                  <Markdown text={it.text} onOpenFile={onOpenFile} />
                </div>
              );
            case "text":
              return (
                <div key={it.key} className={`msg assistant${it.streaming ? " streaming" : ""}`}>
                  <Markdown text={it.text} onOpenFile={onOpenFile} />
                </div>
              );
            case "thinking":
              return (
                <details key={it.key} className="thinking">
                  <summary>{it.streaming ? "Thinking…" : "Thinking"}</summary>
                  <pre>{it.text}</pre>
                </details>
              );
            case "tool":
              return <ToolCall key={it.key} item={it} onOpenFile={onOpenFile} />;
            case "card":
              return (
                <p key={it.key} className="notice">
                  Waiting for your decision ({it.card.Kind}).
                </p>
              );
          }
        })}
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
