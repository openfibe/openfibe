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

// useOverview — сводка проекта dir; refresh перечитывает её. Сводка хранится
// вместе со своим каталогом и отдаётся только для текущего dir: ни в одном
// кадре панель не покажет (и не отправит в действия) сводку прежнего каталога.
// Ответ устаревшего запроса отбрасывается.
export function useOverview(dir: string, refreshKey: unknown = 0) {
  const backend = useBackend();
  const [state, setState] = useState<{ dir: string; result: OverviewResultLike | null; error: string }>({
    dir: "", result: null, error: "",
  });
  const seq = useRef(0);
  const refresh = useCallback(async () => {
    const my = ++seq.current;
    try {
      const r = (await backend.workspace.Overview(dir)) as unknown as OverviewResultLike;
      if (my === seq.current) setState({ dir, result: r, error: "" });
    } catch (e) {
      if (my === seq.current) setState({ dir, result: null, error: String(e) });
    }
  }, [backend, dir]);
  useEffect(() => {
    seq.current++; // ответ запроса прежнего каталога отбрасывается
  }, [dir]);
  useEffect(() => {
    if (dir) void refresh();
  }, [dir, refresh, refreshKey]);
  const own = state.dir === dir;
  return { result: own ? state.result : null, error: own ? state.error : "", refresh };
}
