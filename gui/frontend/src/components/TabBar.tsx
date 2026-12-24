// Полоса вкладок диалогов с названием, состоянием и кнопкой закрытия.
import { useTabDrag } from "./useTabDrag";
import { CarryBadge } from "./CarryBadge";
import { useEffect, useImperativeHandle, useRef, useState, type Ref } from "react";
import type { Tab, TabStatus } from "../chat/tabs";

export const STATUS_TEXT: Record<TabStatus, string> = {
  idle: "",
  running: "working",
  waiting: "waiting for you",
  unread: "new reply",
  error: "error",
};

export function baseName(path: string): string {
  const parts = path.split(/[\\/]/).filter(Boolean);
  return parts[parts.length - 1] ?? path;
}

export interface TabBarProps {
  tabs: Tab[];
  active: string;
  running(id: string): boolean;
  onActivate(id: string): void;
  onClose(id: string, stop: boolean): void;
  onMove?(from: number, to: number): void;
  creating?: boolean;
  onNew(): void;
  ref?: Ref<TabBarHandle>;
}

// TabBarHandle — закрытие вкладки с клавиатуры тем же путём, что кнопкой.
export interface TabBarHandle {
  requestClose(id: string): void;
}

export function TabBar({ tabs, active, running, onActivate, onClose, onMove, creating, onNew, ref }: TabBarProps) {
  const drag = useTabDrag(tabs.map(t => t.id), onMove);
  const [asking, setAsking] = useState("");
  const close = (id: string) => {
    if (running(id)) setAsking(id);
    else onClose(id, false);
  };
  useImperativeHandle(ref, () => ({ requestClose: close }));
  const asked = tabs.find((t) => t.id === asking);
  // Активная вкладка, ушедшая за край прокручиваемой полосы, прокручивается в вид.
  const list = useRef<HTMLDivElement>(null);
  useEffect(() => {
    list.current?.querySelector<HTMLElement>('[aria-selected="true"]')?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
  }, [active, tabs.length]);
  return (
    <div className="tabbar">
      <div role="tablist" aria-label="Chats" ref={list}>
        {tabs.map((t) => {
          const title = t.view?.session.Title || "New chat";
          return (
            <div key={t.id} className={`tab status-${t.status}${t.id === active ? " active" : ""}`}>
              <button
                type="button"
                role="tab"
                {...drag(t.id)}
                aria-selected={t.id === active}
                title={t.view?.session.Repo}
                onClick={() => onActivate(t.id)}
              >
                <span className="tab-title">{title}</span>
                <CarryBadge progress={t.view?.follow} waiting={t.status === "waiting" || t.view?.swarm.Runs?.some(run => run.State === "proposed")} />
                {t.status !== "idle" && <span className="tab-status">{STATUS_TEXT[t.status]}</span>}
              </button>
              <button type="button" aria-label={`Close ${title}`} onClick={() => close(t.id)}>
                ×
              </button>
            </div>
          );
        })}
      </div>
      <button type="button" aria-label="New chat" disabled={creating} aria-busy={creating} title={creating ? "Creating chat…" : "New chat"} onClick={onNew}>
        {creating ? "…" : "+"}
      </button>
      {asked && (
        <div role="alertdialog" aria-label="Close a working chat" className="dialog">
          <p>“{asked.view?.session.Title || "New chat"}” is still working. Stop the turn or keep it running in the background?</p>
          <button
            type="button"
            onClick={() => {
              setAsking("");
              onClose(asked.id, true);
            }}
          >
            Stop the turn
          </button>
          <button
            type="button"
            autoFocus
            onClick={() => {
              setAsking("");
              onClose(asked.id, false);
            }}
          >
            Keep it running
          </button>
          <button type="button" onClick={() => setAsking("")}>
            Cancel
          </button>
        </div>
      )}
    </div>
  );
}
