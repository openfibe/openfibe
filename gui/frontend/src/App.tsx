// Окно приложения: проекты, вкладки диалогов, история, экран окружения.
import { useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { useBackend } from "./api/backend";
import type { app } from "./api/models";
import { TabsModel } from "./chat/tabs";
import { EnvScreen } from "./components/EnvScreen";
import { HistoryPanel } from "./components/HistoryPanel";
import { ProjectBar } from "./components/ProjectBar";
import { TabBar, baseName, type TabBarHandle } from "./components/TabBar";
import { ChatView } from "./components/ChatView";
import { AGENTS_PANEL, AgentsPanel, workingAgents } from "./components/AgentsPanel";
import { applyTheme, parseTheme, THEME } from "./theme";
import { FileTree } from "./files/FileTree";
import { QuickOpen, SearchPanel } from "./files/Search";
import { Viewer, type OpenAt } from "./files/Viewer";
import { ChangesPanel } from "./changes/ChangesPanel";
import { DiffPane } from "./changes/DiffPane";
import type { chat } from "./api/models";
import { focusWaiting, isMac, shortcut } from "./shortcuts";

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
  const [agentsOpen, setAgentsOpen] = useState(true);
  const [side, setSide] = useState<"history" | "files" | "search" | "changes">("history");
  const [opened, setOpened] = useState<OpenAt | null>(null);
  const [quick, setQuick] = useState(false);
  const nonce = useRef(0);
  const [diff, setDiff] = useState<chat.FileDiff | null>(null);
  const openFile = (path: string, line?: number) => {
    setDiff(null);
    setOpened({ path, line, nonce: ++nonce.current });
  };
  const openDiff = (f: chat.FileDiff | null) => {
    if (f) setOpened(null);
    setDiff(f);
  };

  useEffect(() => {
    void backend.app
      .UIState(WORKSPACE)
      .then((raw) => setWs((raw as Workspace | null) ?? { projects: [], active: "" }))
      .catch(() => setWs({ projects: [], active: "" }));
    void model.restore().catch((err) => setError(String(err)));
    // Щелчок по системному уведомлению открывает вкладку его диалога.
    const offOpen = backend.onOpenChat((id) => model.open(id));
    return () => {
      offOpen();
      model.dispose();
    };
  }, [backend, model]);

  useEffect(() => {
    let live = true;
    backend.app.UIState(AGENTS_PANEL).then(
      (raw) => live && setAgentsOpen(raw !== false),
      () => {},
    );
    return () => {
      live = false;
    };
  }, [backend]);

  useEffect(() => {
    let off = applyTheme("system");
    let live = true;
    backend.app.UIState(THEME).then(
      (raw) => {
        if (!live) return;
        off();
        off = applyTheme(parseTheme(raw));
      },
      () => {},
    );
    return () => {
      live = false;
      off();
    };
  }, [backend]);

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

  // Сочетания клавиш: обработчик видит текущие вкладки через ref.
  const bar = useRef<TabBarHandle>(null);
  const keys = useRef<(e: KeyboardEvent) => void>(() => {});
  useEffect(() => {
    const mac = isMac();
    const on = (e: KeyboardEvent) => {
      if (shortcut(e, mac)) keys.current(e);
    };
    window.addEventListener("keydown", on);
    return () => window.removeEventListener("keydown", on);
  }, []);

  // Файл и диф другого проекта не остаются открытыми.
  const activeRoot = ws?.active ?? "";
  useEffect(() => {
    setOpened(null);
    setDiff(null);
    setQuick(false);
  }, [activeRoot]);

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

  // Число работающих агентов — на кнопке скрытой панели.
  const agentsHidden = !agentsOpen && activeTab?.view ? workingAgents(activeTab.view) : 0;

  keys.current = (e) => {
    const s = shortcut(e, isMac());
    if (!s) return;
    const ids = tabs.tabs.map((t) => t.id);
    const at = ids.indexOf(tabs.active);
    e.preventDefault();
    switch (s.kind) {
      case "new":
        void newChat();
        break;
      case "close":
        if (tabs.active) bar.current?.requestClose(tabs.active);
        break;
      case "tab": {
        const id = s.index < 0 ? ids[ids.length - 1] : ids[s.index];
        if (id) model.activate(id);
        break;
      }
      case "next":
      case "prev":
        if (ids.length > 0) model.activate(ids[(at + (s.kind === "next" ? 1 : ids.length - 1) + ids.length) % ids.length]);
        break;
      case "stop":
        if (tabs.active && model.running(tabs.active)) void backend.chat.Stop(tabs.active).catch((err) => setError(String(err)));
        break;
      case "waiting":
        focusWaiting();
        break;
      case "quickOpen":
        if (project) setQuick(true);
        break;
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
        <button
          type="button"
          aria-pressed={agentsOpen}
          onClick={() => {
            setAgentsOpen(!agentsOpen);
            void backend.app.SetUIState(AGENTS_PANEL, !agentsOpen);
          }}
        >
          {agentsHidden > 0 ? `Agents (${agentsHidden} working)` : "Agents"}
        </button>
      </header>
      <TabBar
        ref={bar}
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
            <nav className="side-tabs">
              {(["history", "files", "search", "changes"] as const).map((v) => (
                <button key={v} type="button" aria-pressed={side === v} onClick={() => setSide(v)}>
                  {{ history: "History", files: "Files", search: "Search", changes: "Changes" }[v]}
                </button>
              ))}
            </nav>
            {side === "history" && (
              <HistoryPanel
                repo={project.Root}
                version={historyVersion + tabs.tabs.length}
                onOpen={(id) => model.open(id)}
                onDeleted={(id) => model.forget(id)}
              />
            )}
            {side === "files" && <FileTree key={project.Root} repo={project.Root} onOpen={(p) => openFile(p)} />}
            {side === "search" && <SearchPanel key={project.Root} repo={project.Root} onOpen={openFile} />}
            {side === "changes" && (
              <ChangesPanel
                key={project.Root}
                repo={project.Root}
                chat={activeTab?.view?.session.Repo === project.Root ? activeTab.id : null}
                selected={diff?.Path ?? null}
                onSelect={openDiff}
              />
            )}
          </aside>
        )}
        <div className="center">
          {showEnv || !project ? (
            <EnvScreen repo={project?.Root ?? ""} />
          ) : activeTab?.view ? (
            <ChatView view={activeTab.view} onFork={(id) => model.open(id)} onOpenFile={openFile} />
          ) : (
            <p className="empty">Open a chat from the history or start a new one with +.</p>
          )}
        </div>
        {project && !showEnv && (opened || diff || (agentsOpen && activeTab?.view)) && (
          <div className="right">
            {opened && <Viewer repo={project.Root} at={opened} onClose={() => setOpened(null)} onOpenFile={openFile} />}
            {!opened && diff && <DiffPane file={diff} onOpenFile={openFile} onClose={() => setDiff(null)} />}
            {agentsOpen && activeTab?.view && <AgentsPanel key={activeTab.id} view={activeTab.view} />}
          </div>
        )}
      </div>
      {quick && project && <QuickOpen repo={project.Root} onOpen={(p) => openFile(p)} onClose={() => setQuick(false)} />}
    </main>
  );
}
