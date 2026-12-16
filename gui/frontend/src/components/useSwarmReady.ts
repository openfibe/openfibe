// Готовность роя в проекте диалога (project-without-git, design §4): снимок из диалога,
// а поверх него ответ ядра — git и репозиторий меняются и вне приложения.
import { useCallback, useEffect, useRef, useState } from "react";
import { useBackend } from "../api/backend";
import type { chat } from "../api/models";
import type { SessionView } from "../chat/session";
import { lastTurn } from "../chat/tabs";

export function useSwarmReady(view: SessionView) {
  const backend = useBackend();
  const repo = view.session.Repo;
  const { Unavailable, Needs } = view.swarm;
  const [fresh, setFresh] = useState<chat.SwarmReady | null>(null);
  // Применяется ответ только на последний запрос.
  const asked = useRef(0);
  const set = useCallback((r: chat.SwarmReady) => {
    asked.current++;
    setFresh(r);
  }, []);
  const check = useCallback(async () => {
    const n = ++asked.current;
    const r = await backend.chat.SwarmReady(repo).catch(() => null);
    if (n === asked.current && r) setFresh(r);
  }, [backend, repo]);
  const turn = lastTurn(view);
  const running = turn?.State === "running";
  useEffect(() => {
    if (!running) void check();
    return () => {
      asked.current++;
    };
  }, [check, running, turn?.Number]);
  // Новый снимок диалога новее прежнего ответа.
  const snapshot = `${Needs}|${Unavailable}`;
  const seen = useRef(snapshot);
  useEffect(() => {
    if (seen.current === snapshot) return;
    seen.current = snapshot;
    setFresh(null);
  }, [snapshot]);
  return { ready: fresh ?? ({ Unavailable, Needs } as chat.SwarmReady), check, set };
}
