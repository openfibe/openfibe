// Окно приложения: проекты, экран окружения; вкладки диалогов и панели — дальше.
import { useEffect, useState } from "react";
import { useBackend } from "./api/backend";
import type { app } from "./api/models";
import { EnvScreen } from "./components/EnvScreen";
import { ProjectBar } from "./components/ProjectBar";

// WORKSPACE — ключ состояния окна с открытыми проектами.
export const WORKSPACE = "workspace";

interface Workspace {
  projects: app.Project[];
  active: string;
}

export function App() {
  const backend = useBackend();
  const [ws, setWs] = useState<Workspace | null>(null);
  const [showEnv, setShowEnv] = useState(false);

  useEffect(() => {
    void backend.app
      .UIState(WORKSPACE)
      .then((raw) => setWs((raw as Workspace | null) ?? { projects: [], active: "" }))
      .catch(() => setWs({ projects: [], active: "" }));
  }, [backend]);

  const save = (next: Workspace) => {
    setWs(next);
    void backend.app.SetUIState(WORKSPACE, next);
  };

  if (!ws) return <main className="app" />;
  const project = ws.projects.find((p) => p.Root === ws.active);
  return (
    <main className="app">
      <header>
        <ProjectBar
          open={ws.projects}
          active={ws.active}
          onOpen={(p) =>
            save({ projects: ws.projects.some((x) => x.Root === p.Root) ? ws.projects : [...ws.projects, p], active: p.Root })
          }
          onSelect={(root) => save({ ...ws, active: root })}
        />
        <button type="button" aria-pressed={showEnv} onClick={() => setShowEnv(!showEnv)}>
          Environment
        </button>
      </header>
      {(showEnv || !project) && <EnvScreen repo={project?.Root ?? ""} />}
    </main>
  );
}
