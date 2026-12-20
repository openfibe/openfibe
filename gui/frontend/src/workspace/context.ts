// Действия окна над проектами, нужные панели ворктри глубоко в дереве:
// открыть каталог как проект (или переключиться на уже открытый) и начать в нём сеанс.
import { createContext, useCallback, useContext, useEffect, useRef, useState } from "react";
import { useBackend } from "../api/backend";
import type { OverviewResultLike } from "./types";

export interface ProjectActions {
  openProject(dir: string): Promise<void>;
  newSession(dir: string): Promise<void>;
  // openSession — открыть сеанс id во вкладке.
  openSession(id: string): void;
  // changed — сообщить окну, что ветки или ворктри изменились (обновить подписи проектов).
  changed(): void;
}

export const ProjectActionsContext = createContext<ProjectActions>({
  openProject: async () => undefined,
  newSession: async () => undefined,
  openSession: () => undefined,
  changed: () => undefined,
});

export function useProjectActions(): ProjectActions {
  return useContext(ProjectActionsContext);
}

// useOverview — сводка проекта dir; refresh перечитывает её. Ответ устаревшего
// запроса (dir сменился) отбрасывается.
export function useOverview(dir: string, refreshKey: unknown = 0) {
  const backend = useBackend();
  const [result, setResult] = useState<OverviewResultLike | null>(null);
  const [error, setError] = useState<string>("");
  const seq = useRef(0);
  const refresh = useCallback(async () => {
    const my = ++seq.current;
    try {
      const r = (await backend.workspace.Overview(dir)) as unknown as OverviewResultLike;
      if (my === seq.current) {
        setResult(r);
        setError("");
      }
    } catch (e) {
      if (my === seq.current) setError(String(e));
    }
  }, [backend, dir]);
  // Сводка прежнего каталога не показывается для нового.
  useEffect(() => {
    seq.current++; // ответ запроса прежнего каталога отбрасывается
    setResult(null);
    setError("");
  }, [dir]);
  useEffect(() => {
    if (dir) void refresh();
  }, [dir, refresh, refreshKey]);
  return { result, error, refresh };
}
