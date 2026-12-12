// Окно приложения: проекты, вкладки диалогов, история, экран окружения.
import { useEffect, useMemo, useState, useSyncExternalStore } from "react";
import { useBackend } from "./api/backend";
import type { app } from "./api/models";
import { TabsModel } from "./chat/tabs";
import { EnvScreen } from "./components/EnvScreen";
import { HistoryPanel } from "./components/HistoryPanel";
import { ProjectBar } from "./components/ProjectBar";
import { TabBar, baseName } from "./components/TabBar";
import { ChatView } from "./components/ChatView";

// WORKSPACE — ключ состояния окна с открытыми проектами.
export const WORKSPACE = "workspace";

interface Workspace {
  projects: app.Project[];
  active: string;
}

export function App() {
  const backend = useBackend();
  const model = useMemo(() => new TabsModel(backend), [backend]);
  const tabs = useSyncExternalStore(model.subscribe, model.snapshot);
  const [ws, setWs] = useState<Workspace | null>(null);
  const [showEnv, setShowEnv] = useState(false);
  const [historyVersion, setHistoryVersion] = useState(0);
  const [error, setError] = useState("");

  useEffect(() => {
    void backend.app
      .UIState(WORKSPACE)
      .then((raw) => setWs((raw as Workspace | null) ?? { projects: [], active: "" }))
      .catch(() => setWs({ projects: [], active: "" }));
    void model.restore().catch((err) => setError(String(err)));
    return () => model.dispose();
  }, [backend, model]);

  const save = (next: Workspace) => {
    setWs(next);
    void backend.app.SetUIState(WORKSPACE, next);
  };

  // Активный проект следует за активной вкладкой.
  const activeTab = tabs.tabs.find((t) => t.id === tabs.active);
  const tabRepo = activeTab?.view?.session.Repo ?? "";
  useEffect(() => {
    if (!ws || !tabRepo || ws.active === tabRepo) return;
    const projects = ws.projects.some((p) => p.Root === tabRepo) ? ws.projects : [...ws.projects, { Root: tabRepo, Name: baseName(tabRepo) }];
    save({ projects, active: tabRepo });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tabRepo]);

  if (!ws) return <main className="app" />;
  const project = ws.projects.find((p) => p.Root === ws.active);

  const newChat = async () => {
    if (!project) return;
    try {
      await model.create(project.Root);
      setHistoryVersion((v) => v + 1);
    } catch (err) {
      setError(String(err));
    }
  };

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
      <TabBar
        tabs={tabs.tabs}
        active={tabs.active}
        running={(id) => model.running(id)}
        onActivate={(id) => model.activate(id)}
        onClose={(id, stop) => void model.close(id, stop).catch((err) => setError(String(err)))}
        onNew={() => void newChat()}
      />
      {(error || tabs.error) && <p role="alert">{error || tabs.error}</p>}
      <div className="body">
        {project && (
          <aside className="sidebar">
            <HistoryPanel
              repo={project.Root}
              version={historyVersion + tabs.tabs.length}
              onOpen={(id) => model.open(id)}
              onDeleted={(id) => model.forget(id)}
            />
          </aside>
        )}
        <div className="center">
          {showEnv || !project ? (
            <EnvScreen repo={project?.Root ?? ""} />
          ) : activeTab?.view ? (
            <ChatView view={activeTab.view} onFork={(id) => model.open(id)} />
          ) : (
            <p className="empty">Open a chat from the history or start a new one with +.</p>
          )}
        </div>
      </div>
    </main>
  );
}
