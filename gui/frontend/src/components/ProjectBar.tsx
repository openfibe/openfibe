// Проекты (спека «Проекты»): открытые сразу несколько, недавние, выбор каталога.
import { useCallback, useEffect, useState } from "react";
import { useBackend } from "../api/backend";
import type { app } from "../api/models";
import type { TabStatus } from "../chat/tabs";
import { STATUS_TEXT } from "./TabBar";

export interface ProjectBarProps {
  open: app.Project[];
  active: string;
  onOpen(p: app.Project): void;
  onSelect(root: string): void;
  // onClose закрывает открытый проект (спека «Закрытие проекта»).
  onClose?(root: string): void;
  // status — состояние вкладок проекта; у активного проекта метки нет, его вкладки видны.
  status?(root: string): TabStatus;
}

const reason = (e: unknown) => (e instanceof Error ? e.message : String(e));

export function ProjectBar({
  open,
  active,
  onOpen,
  onSelect,
  onClose,
  status,
}: ProjectBarProps) {
  const backend = useBackend();
  const [recent, setRecent] = useState<app.Project[]>([]);
  const [error, setError] = useState("");
  // outside — выбранный каталог вне git: окно спрашивает, создать ли в нём репозиторий.
  const [outside, setOutside] = useState("");
  const [creating, setCreating] = useState(false);

  const refresh = useCallback(
    async () => setRecent((await backend.app.RecentProjects()) ?? []),
    [backend],
  );
  useEffect(() => {
    void refresh().catch((err) => setError(reason(err)));
  }, [refresh]);

  const openDir = async (dir: string) => {
    setError("");
    setOutside("");
    try {
      const p = await backend.app.OpenProject(dir);
      onOpen(p);
      await refresh();
    } catch (err) {
      // Сбой самой проверки ничего не добавляет к причине отказа.
      const can = await backend.app.CanCreateRepository(dir).catch(() => false);
      if (can) setOutside(dir);
      else setError(reason(err));
    }
  };

  const create = async () => {
    setCreating(true);
    try {
      onOpen(await backend.app.CreateRepository(outside));
      await refresh();
    } catch (err) {
      setError(reason(err));
    } finally {
      setCreating(false);
      setOutside("");
    }
  };

  const pick = async () => {
    const dir = await backend.dialogs.PickDirectory();
    if (dir) await openDir(dir);
  };

  const others = recent.filter((r) => !open.some((o) => o.Root === r.Root));
  return (
    <nav aria-label="Projects" className="projects">
      {open.map((p) => {
        const st = p.Root !== active && status ? status(p.Root) : "idle";
        return (
          <span key={p.Root} className="project">
            <button
              type="button"
              aria-pressed={p.Root === active}
              title={p.Root}
              onClick={() => onSelect(p.Root)}
            >
              {p.Name}
            </button>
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
      {error && <span role="alert">{error}</span>}
      {outside && (
        <div
          role="alertdialog"
          aria-label="Create a git repository"
          className="dialog"
        >
          <p>
            “{outside}” is not a git repository, and OpenFibe works only in one.
            Create it here? It starts with an empty commit; files already in the
            folder stay as they are, uncommitted.
          </p>
          <button
            type="button"
            autoFocus
            disabled={creating}
            onClick={() => void create()}
          >
            Create repository
          </button>
          <button
            type="button"
            disabled={creating}
            onClick={() => setOutside("")}
          >
            Cancel
          </button>
        </div>
      )}
    </nav>
  );
}
