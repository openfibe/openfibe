// Проекты (спека «Проекты»): открытые сразу несколько, недавние, выбор каталога.
import { useCallback, useEffect, useState } from "react";
import { useBackend } from "../api/backend";
import type { app } from "../api/models";

export interface ProjectBarProps {
  open: app.Project[];
  active: string;
  onOpen(p: app.Project): void;
  onSelect(root: string): void;
}

export function ProjectBar({ open, active, onOpen, onSelect }: ProjectBarProps) {
  const backend = useBackend();
  const [recent, setRecent] = useState<app.Project[]>([]);
  const [error, setError] = useState("");

  const refresh = useCallback(async () => setRecent((await backend.app.RecentProjects()) ?? []), [backend]);
  useEffect(() => {
    void refresh().catch((err) => setError(String(err)));
  }, [refresh]);

  const openDir = async (dir: string) => {
    setError("");
    try {
      const p = await backend.app.OpenProject(dir);
      onOpen(p);
      await refresh();
    } catch (err) {
      setError(String(err));
    }
  };

  const pick = async () => {
    const dir = await backend.dialogs.PickDirectory();
    if (dir) await openDir(dir);
  };

  const others = recent.filter((r) => !open.some((o) => o.Root === r.Root));
  return (
    <nav aria-label="Projects" className="projects">
      {open.map((p) => (
        <button key={p.Root} type="button" aria-pressed={p.Root === active} title={p.Root} onClick={() => onSelect(p.Root)}>
          {p.Name}
        </button>
      ))}
      <button type="button" onClick={() => void pick()}>
        Open project…
      </button>
      {others.length > 0 && (
        <select aria-label="Recent projects" value="" onChange={(e) => e.target.value && void openDir(e.target.value)}>
          <option value="">Recent…</option>
          {others.map((r) => (
            <option key={r.Root} value={r.Root}>
              {r.Root}
            </option>
          ))}
        </select>
      )}
      {error && <span role="alert">{error}</span>}
    </nav>
  );
}
