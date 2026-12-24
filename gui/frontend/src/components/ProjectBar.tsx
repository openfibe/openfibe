// Проекты (спека «Проекты»): открытые сразу несколько, недавние, выбор каталога.
import { useTabDrag } from "./useTabDrag";
import { useCallback, useEffect, useState } from "react";
import { useBackend } from "../api/backend";
import type { app } from "../api/models";
import type { TabStatus } from "../chat/tabs";
import { STATUS_TEXT } from "./TabBar";
import { ProjectCaption } from "../workspace/ProjectCaption";

export interface ProjectBarProps {
  open: app.Project[];
  active: string;
  onMove?(from: number, to: number): void;
  onOpen(p: app.Project): void;
  onSelect(root: string): void;
  // onClose закрывает открытый проект (спека «Закрытие проекта»).
  onClose?(root: string): void;
  // status — состояние вкладок проекта; у активного проекта метки нет, его вкладки видны.
  status?(root: string): TabStatus;
  // version — меняется после действий с ветками и ворктри: подписи проектов перечитываются.
  version?: unknown;
}

const reason = (e: unknown) => (e instanceof Error ? e.message : String(e));

export function ProjectBar({
  open,
  active,
  onOpen,
  onSelect,
  onMove,
  onClose,
  status,
  version,
}: ProjectBarProps) {
  const backend = useBackend();
  const drag = useTabDrag(open.map((p) => p.Root), onMove);
  const [recent, setRecent] = useState<app.Project[]>([]);
  const [error, setError] = useState("");

  const refresh = useCallback(
    async () => setRecent((await backend.app.RecentProjects()) ?? []),
    [backend],
  );
  useEffect(() => {
    void refresh().catch((err) => setError(reason(err)));
  }, [refresh]);

  const openDir = async (dir: string) => {
    setError("");
    try {
      const p = await backend.app.OpenProject(dir);
      onOpen(p);
      await refresh();
    } catch (err) {
      setError(reason(err));
    }
  };

  const pick = async () => {
    const dir = await backend.dialogs.PickDirectory();
    if (dir) await openDir(dir);
  };

  const others = recent.filter((r) => !open.some((o) => o.Root === r.Root));
  return (
    <nav aria-label="Projects" className="projects">
      <button type="button" onClick={() => void pick()}>
        Open project…
      </button>
      {others.length > 0 && (
        <select
          aria-label="Recent projects"
          value=""
          onChange={(e) => e.target.value && void openDir(e.target.value)}
        >
          <option value="">Recent…</option>
          {others.map((r) => (
            <option key={r.Root} value={r.Root}>
              {r.Root}
            </option>
          ))}
        </select>
      )}
      {open.map((p) => {
        const st = p.Root !== active && status ? status(p.Root) : "idle";
        return (
          <span key={p.Root} className="project">
            <button
              type="button"
              {...drag(p.Root)}
              aria-pressed={p.Root === active}
              title={p.Root}
              onClick={() => onSelect(p.Root)}
            >
              {p.Name}
            </button>
            <ProjectCaption root={p.Root} version={version} />
            {st !== "idle" && (
              <span
                className={`project-status status-${st}`}
                role="img"
                aria-label={STATUS_TEXT[st]}
                title={STATUS_TEXT[st]}
              />
            )}
            {onClose && (
              <button
                type="button"
                className="close"
                aria-label={`Close project ${p.Name}`}
                title={`Close ${p.Name}`}
                onClick={() => onClose(p.Root)}
              >
                ×
              </button>
            )}
          </span>
        );
      })}
      {error && <span role="alert">{error}</span>}
    </nav>
  );
}
