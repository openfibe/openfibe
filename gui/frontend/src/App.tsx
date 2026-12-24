// Окно приложения: проекты, вкладки диалогов, история, экран окружения.
import {
  useEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import { useBackend } from "./api/backend";
import type { app } from "./api/models";
import { lastTurn, projectStatus, TabsModel } from "./chat/tabs";
import { EnvScreen } from "./components/EnvScreen";
import { SettingsScreen } from "./settings/SettingsScreen";
import { HistoryPanel } from "./components/HistoryPanel";
import { ProjectBar } from "./components/ProjectBar";
import { ProjectActionsContext, type ProjectActions } from "./workspace/context";
import { TabBar, baseName, type TabBarHandle } from "./components/TabBar";
import { useTaskPanel } from "./components/TaskPanel";
import { RightPanel } from "./components/RightPanel";
import { ChatView } from "./components/ChatView";
import { runRoot } from "./swarm/SwarmCard";
import { TreeContext, TreesPanel, useActiveTree } from "./components/Worktree";
import {
  AGENTS_PANEL,
  AgentsPanel,
  workingAgents,
} from "./components/AgentsPanel";
import { applyTheme, parseTheme, THEME } from "./theme";
import { FONT_SIZE, parseFontSize, usePref } from "./prefs";
import { FileTree } from "./files/FileTree";
import {
  SIDEBAR_WIDTH,
  SidebarResizer,
  clampWidth,
  maxWidth,
} from "./components/SidebarResizer";
import { QuickOpen, SearchPanel } from "./files/Search";
import { Viewer, type OpenAt } from "./files/Viewer";
import { ChangesPanel } from "./changes/ChangesPanel";
import { DiffPane } from "./changes/DiffPane";
import type { chat } from "./api/models";
import { RunsPanel } from "./runs/RunsPanel";
import { RunView } from "./runs/RunView";
import { JournalView } from "./runs/JournalView";

type Pane =
  | { kind: "file"; at: OpenAt }
  | { kind: "diff"; file: chat.FileDiff }
  | { kind: "run"; id: string; show?: string; nonce: number }
  | { kind: "journal" };
import { focusWaiting, isMac, shortcut } from "./shortcuts";

// WORKSPACE — ключ состояния окна с открытыми проектами.
export const WORKSPACE = "workspace";

interface Workspace {
  projects: app.Project[];
  active: string;
}

// isLiveRun — прогон роя ещё не кончился: стоит в очереди, пробует набор или идёт.
const isLiveRun = (state: string) => state === "queued" || state === "trying" || state === "running";

// liveRuns — прогоны роя диалога, которые ещё не кончились: их отменяет
// «Stop and close» при закрытии проекта.
function liveRuns(model: TabsModel, id: string) {
  return (model.view(id)?.swarm.Runs ?? []).filter((r) => isLiveRun(r.State));
}

export function App() {
  const backend = useBackend();
  const model = useMemo(() => new TabsModel(backend), [backend]);
  const tabs = useSyncExternalStore(model.subscribe, model.snapshot);
  const [ws, setWs] = useState<Workspace | null>(null);
  // Центр окна: диалог, экран окружения или настройки.
  const [screenKind, setScreen] = useState<"chat" | "env" | "settings">("chat");
  const showEnv = screenKind === "env";
  const showSettings = screenKind === "settings";
  const [historyVersion, setHistoryVersion] = useState(0);
  const [error, setError] = useState("");
  const [agentsOpen, setAgentsOpen] = useState(true);
  // Ширина левой панели: сохранённая (null — умолчание), ширина во время
  // перетаскивания (null — его нет) и ширина окна для пределов. Сохранённая
  // меняется только законченным изменением: сужение окна и щелчок её не трогают.
  const [sidebarSaved, setSidebarSaved] = useState<unknown>(null);
  const [sidebarDrag, setSidebarDrag] = useState<number | null>(null);
  const [winWidth, setWinWidth] = useState(() => window.innerWidth);
  const [side, setSide] = useState<
    "history" | "files" | "search" | "changes" | "runs" | "copies"
  >("history");
  // Правая колонка показывает одно: файл, диф, прогон или сводку журнала.
  const [pane, setPane] = useState<Pane | null>(null);
  const [quick, setQuick] = useState(false);
  // wsVersion — меняется после действий с ветками и ворктри: подписи проектов перечитываются.
  const [wsVersion, setWsVersion] = useState(0);
  // closing — проект, о закрытии которого спрашивают (в нём идёт работа).
  const [closing, setClosing] = useState("");
  const nonce = useRef(0);
  // Всё, что показывается в диалоге или в его правой колонке, возвращает к диалогу.
  const toChat = () => setScreen("chat");
  const openFile = (path: string, line?: number) => {
    toChat();
    setPane({ kind: "file", at: { path, line, nonce: ++nonce.current } });
  };
  // Диф, ставший не нужным (null), закрывается, только если он и показан.
  const openDiff = (f: chat.FileDiff | null) => {
    if (f) toChat();
    setPane((p) =>
      f ? { kind: "diff", file: f } : p?.kind === "diff" ? null : p,
    );
  };
  const closePane = () => setPane(null);
  // Прогон открывается заново на каждый щелчок: show выбирает кандидата снова.
  const openRun = (id: string, show?: string) => {
    toChat();
    setPane({ kind: "run", id, show, nonce: ++nonce.current });
  };

  useEffect(() => {
    void backend.app
      .UIState(WORKSPACE)
      .then((raw) =>
        setWs((raw as Workspace | null) ?? { projects: [], active: "" }),
      )
      .catch(() => setWs({ projects: [], active: "" }));
    void model.restore().catch((err) => setError(String(err)));
    // Щелчок по системному уведомлению открывает вкладку его диалога.
    const offOpen = backend.onOpenChat((id) => {
      setScreen("chat");
      model.open(id);
    });
    return () => {
      offOpen();
      model.dispose();
    };
  }, [backend, model]);

  useEffect(() => {
    let live = true;
    backend.app.UIState(SIDEBAR_WIDTH).then(
      (raw) => live && setSidebarSaved(raw),
      () => {},
    );
    const onResize = () => setWinWidth(window.innerWidth);
    window.addEventListener("resize", onResize);
    return () => {
      live = false;
      window.removeEventListener("resize", onResize);
    };
  }, [backend]);
  const sidebarWidth = clampWidth(sidebarDrag ?? sidebarSaved, winWidth);
  const resizeSidebar = (w: number, commit: boolean) => {
    const next = clampWidth(w, winWidth);
    if (!commit) return setSidebarDrag(next);
    setSidebarDrag(null);
    setSidebarSaved(next);
    void backend.app.SetUIState(SIDEBAR_WIDTH, next);
  };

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

  // Тема и размер шрифта — из ui_state; экран настроек меняет их сразу (prefs.ts).
  const theme = usePref(THEME, parseTheme);
  useEffect(() => applyTheme(theme), [theme]);
  const fontSize = usePref(FONT_SIZE, parseFontSize);
  useEffect(() => {
    document.documentElement.style.fontSize = `${fontSize}px`;
  }, [fontSize]);

  // wsRef — последнее состояние для закрытия проекта после ожидания остановок.
  const wsRef = useRef(ws);
  wsRef.current = ws;
  const save = (next: Workspace) => {
    wsRef.current = next;
    setWs(next);
    void backend.app.SetUIState(WORKSPACE, next);
  };
  // showProject делает проект активным вместе с его запомненной вкладкой;
  // открытый заново (add) встаёт в полосу справа. Одна дорога для выбора,
  // открытия и недавних проектов: иначе центр показал бы диалог прежнего.
  const showProject = (root: string, add?: app.Project) => {
    const cur = wsRef.current;
    if (!cur) return;
    const projects =
      add && !cur.projects.some((x) => x.Root === add.Root)
        ? [...cur.projects, add]
        : cur.projects;
    save({ projects, active: root });
    model.showProject(root);
  };

  // stopRun останавливает прогон; отказ остановить прогон, который уже кончился
  // (пока был открыт вопрос), — не ошибка: проверяется по свежему состоянию.
  const stopRun = async (id: string, runID: number) => {
    try {
      await backend.chat.StopSwarm(id, runID);
    } catch (err) {
      const st = await backend.chat.Open(id).catch(() => null);
      const r = st?.Swarm?.Runs?.find((x) => x.ID === runID);
      if (r && !isLiveRun(r.State)) return;
      throw err;
    }
  };

  // closeProject закрывает проект root (спека «Закрытие проекта»): stop — сначала
  // остановить ходы и прогоны его вкладок; ошибка остановки ничего не закрывает.
  // workspace пишется до закрытия вкладок: иначе эффект «проект следует за
  // вкладкой» вернул бы закрываемый проект в полосу. Закрыт активный — активным
  // становится сосед по полосе со своей вкладкой («Активный проект после закрытия»).
  const closeProject = async (root: string, stop: boolean) => {
    setClosing("");
    const ids = model.inProject(root);
    if (stop) {
      const calls: Promise<unknown>[] = [];
      for (const id of ids) {
        if (model.running(id)) calls.push(backend.chat.Stop(id));
        for (const r of liveRuns(model, id))
          calls.push(stopRun(id, r.ID));
      }
      try {
        await Promise.all(calls);
      } catch (err) {
        setError(String(err));
        return;
      }
    }
    const cur = wsRef.current;
    if (!cur) return;
    const at = cur.projects.findIndex((p) => p.Root === root);
    const rest = cur.projects.filter((p) => p.Root !== root);
    const active =
      cur.active !== root
        ? cur.active
        : (rest[at]?.Root ?? rest[at - 1]?.Root ?? "");
    save({ projects: rest, active });
    for (const id of ids) await model.close(id, false);
    if (cur.active === root) model.showProject(active);
  };
  const requestCloseProject = (root: string) => {
    setError("");
    const working = model
      .inProject(root)
      .some((id) => model.running(id) || liveRuns(model, id).length > 0);
    if (working) setClosing(root);
    else void closeProject(root, false);
  };

  // Активный проект следует за активной вкладкой.
  const activeTab = tabs.tabs.find((t) => t.id === tabs.active);
  const tabRepo = activeTab?.view?.session.Repo ?? "";
  // Файлы, поиск и изменения — из копии активного чата; ход мог её создать.
  const turn = activeTab?.view && lastTurn(activeTab.view);
  const activeTree = useActiveTree(backend, activeTab?.view?.session.ID ?? null, `${turn?.Number}:${turn?.State}:${wsVersion}`);
  const treeRoot = activeTree.root;
  const taskPanel = useTaskPanel(activeTab?.view, treeRoot, wsVersion);
  useEffect(() => {
    if (!ws || !tabRepo || ws.active === tabRepo) return;
    const projects = ws.projects.some((p) => p.Root === tabRepo)
      ? ws.projects
      : [...ws.projects, { Root: tabRepo, Name: baseName(tabRepo) }];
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
    setPane(null);
    setQuick(false);
  }, [activeRoot, treeRoot]);

  if (!ws) return <main className="app" />;
  const project = ws.projects.find((p) => p.Root === ws.active);
  // Корень файлов окна: копия чата активной вкладки этого проекта, иначе папка проекта.
  const root = project && tabRepo === project.Root && treeRoot ? treeRoot : (project?.Root ?? "");
  const report = pane?.kind === "run" ? activeTab?.view?.swarm.Runs?.find((run) => run.TaskID === pane.id) : undefined;
  const reportRoot = report ? runRoot(report, tabRepo) : root;
  // Полоса вкладок — только вкладки активного проекта (desktop-app «Вкладки проекта»).
  const visible = tabs.tabs.filter((t) => t.view?.session.Repo === ws.active);

  const newChat = async (repo = project?.Root) => {
    if (!repo || model.creating(repo)) return;
    setError("");
    try {
      await model.create(repo);
      toChat();
      setHistoryVersion((v) => v + 1);
    } catch (err) {
      setError(String(err));
    }
  };

  // Действия панели ворктри: открыть каталог как проект (или переключиться на
  // открытый) и начать в нём сеанс — той же дорогой, что выбор в полосе проектов.
  const projectActions: ProjectActions = {
    openProject: async (dir) => {
      try {
        const p = await backend.app.OpenProject(dir);
        showProject(p.Root, p);
        toChat();
      } catch (err) {
        setError(String(err));
      }
    },
    newSession: async (dir) => {
      try {
        const p = await backend.app.OpenProject(dir);
        showProject(p.Root, p);
        await newChat(p.Root);
      } catch (err) {
        setError(String(err));
      }
    },
    openSession: (id) => {
      toChat();
      model.open(id);
    },
    changed: () => setWsVersion((v) => v + 1),
  };

  // Число работающих агентов — на кнопке скрытой панели.
  const agentsHidden =
    !agentsOpen && activeTab?.view ? workingAgents(activeTab.view) : 0;

  keys.current = (e) => {
    const s = shortcut(e, isMac());
    if (!s) return;
    const ids = visible.map((t) => t.id);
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
        if (id) {
          toChat();
          model.activate(id);
        }
        break;
      }
      case "next":
      case "prev":
        if (ids.length > 0) {
          toChat();
          model.activate(
            ids[
              (at + (s.kind === "next" ? 1 : ids.length - 1) + ids.length) %
                ids.length
            ],
          );
        }
        break;
      case "stop":
        if (tabs.active && model.running(tabs.active))
          void backend.chat
            .Stop(tabs.active)
            .catch((err) => setError(String(err)));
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
    <ProjectActionsContext.Provider value={projectActions}>
    <main className={`app${isMac() ? " mac" : ""}`}>
      {/* Заголовок окна: открытие проекта, проекты и настройки справа; пустое место тянет окно. */}
      <header className="titlebar">
        <ProjectBar
          open={ws.projects}
          onMove={(from, to) => {
            const projects = [...ws.projects];
            projects.splice(to, 0, ...projects.splice(from, 1));
            save({ ...ws, projects });
          }}
          active={ws.active}
          onOpen={(p) => showProject(p.Root, p)}
          onSelect={(root) => showProject(root)}
          onClose={requestCloseProject}
          status={(root) => projectStatus(tabs.tabs, root)}
          version={wsVersion}
        />
        {screenKind !== "chat" && (
          <button
            type="button"
            className="back"
            onClick={() => setScreen("chat")}
          >
            ← Back to chats
          </button>
        )}
        <div className="title-actions">
          <button
            type="button"
            className="icon"
            aria-label="Settings"
            title="Settings"
            aria-pressed={showSettings}
            onClick={() => setScreen(showSettings ? "chat" : "settings")}
          >
            <svg width="15" height="15" viewBox="0 0 16 16" aria-hidden="true">
              <path
                d="M6.8 1.5h2.4l.4 1.9 1.3.6 1.7-1 1.7 1.7-1 1.7.6 1.3 1.9.4v2.4l-1.9.4-.6 1.3 1 1.7-1.7 1.7-1.7-1-1.3.6-.4 1.9H6.8l-.4-1.9-1.3-.6-1.7 1-1.7-1.7 1-1.7-.6-1.3-1.9-.4V6.8l1.9-.4.6-1.3-1-1.7 1.7-1.7 1.7 1 1.3-.6z"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.2"
                strokeLinejoin="round"
              />
              <circle
                cx="8"
                cy="8"
                r="2.2"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.2"
              />
            </svg>
          </button>
        </div>
      </header>
      {closing && (
        <CloseProjectDialog
          name={
            ws.projects.find((p) => p.Root === closing)?.Name ??
            baseName(closing)
          }
          chats={
            model
              .inProject(closing)
              .filter(
                (id) => model.running(id) || liveRuns(model, id).length > 0,
              ).length
          }
          onStop={() => void closeProject(closing, true)}
          onKeep={() => void closeProject(closing, false)}
          onCancel={() => setClosing("")}
        />
      )}
      {(error || tabs.error) && <p role="alert">{error || tabs.error}</p>}
      <div className="body">
        {project && !showSettings && (
          <aside className="sidebar" style={{ flexBasis: `${sidebarWidth}px` }}>
            <nav className="side-tabs">
              {(["history", "files", "search", "changes", "runs", "copies"] as const).map(
                (v) => (
                  <button
                    key={v}
                    type="button"
                    aria-pressed={side === v}
                    onClick={() => setSide(v)}
                  >
                    {
                      {
                        history: "History",
                        files: "Files",
                        search: "Search",
                        changes: "Changes",
                        runs: "Runs",
                        copies: "Copies",
                      }[v]
                    }
                  </button>
                ),
              )}
            </nav>
            {side === "history" && (
              <HistoryPanel
                tabs={tabs.tabs}
                repo={project.Root}
                version={`${historyVersion}|${tabs.tabs.map((t) => `${t.id}:${t.view?.session.Title ?? ""}`).join(",")}`}
                onOpen={(id) => {
                  toChat();
                  model.open(id);
                }}
                onDeleted={(id) => model.forget(id)}
              />
            )}
            {side === "files" && (
              <FileTree
                key={root}
                repo={root}
                onOpen={(p) => openFile(p)}
              />
            )}
            {side === "search" && (
              <SearchPanel
                key={root}
                repo={root}
                onOpen={openFile}
              />
            )}
            {side === "changes" && (
              <ChangesPanel
                key={root}
                repo={root}
                chat={
                  activeTab?.view?.session.Repo === project.Root
                    ? activeTab.id
                    : null
                }
                selected={pane?.kind === "diff" ? pane.file.Path : null}
                onSelect={openDiff}
              />
            )}
            {side === "copies" && (
              <TreesPanel
                key={project.Root}
                repo={project.Root}
                version={historyVersion}
                onOpen={(id) => {
                  toChat();
                  model.open(id);
                }}
              />
            )}
            {side === "runs" && (
              <RunsPanel
                key={root}
                repo={root}
                selected={pane?.kind === "run" ? pane.id : null}
                onOpen={(id) => openRun(id)}
                onJournal={() => {
                  toChat();
                  setPane({ kind: "journal" });
                }}
              />
            )}
          </aside>
        )}
        {project && !showSettings && (
          <SidebarResizer
            width={sidebarWidth}
            max={maxWidth(winWidth)}
            onChange={resizeSidebar}
            onCancel={() => setSidebarDrag(null)}
          />
        )}
        {/* Правее левой панели: строка вкладок активного проекта и рабочая область под ней. */}
        <div className="main">
        <div className="tabsrow">
          <TabBar
            ref={bar}
            tabs={visible}
            onMove={(from, to) => model.move(visible[from].id, to, ws.active)}
            active={tabs.active}
            running={(id) => model.running(id)}
            onActivate={(id) => {
              toChat();
              model.activate(id);
            }}
            onClose={(id, stop) =>
              void model.close(id, stop).catch((err) => setError(String(err)))
            }
            creating={model.creating(ws.active)}
            onNew={() => void newChat()}
          />
          {activeTab?.view && screenKind === "chat" && (
            <button type="button" className="agents-toggle" aria-pressed={taskPanel.open} onClick={taskPanel.toggle}>Tasks</button>
          )}
          <button
            type="button"
            className="agents-toggle"
            aria-pressed={agentsOpen}
            onClick={() => {
              setAgentsOpen(!agentsOpen);
              void backend.app.SetUIState(AGENTS_PANEL, !agentsOpen);
            }}
          >
            {agentsHidden > 0 ? `Agents (${agentsHidden} working)` : "Agents"}
          </button>
        </div>
        <div className="workspace">
        <div className="center">
          {showSettings ? (
            <SettingsScreen session={activeTab?.view?.session} repo={project?.Root ?? ""} onEnvironment={() => setScreen("env")} />
          ) : showEnv || !project ? (
            <EnvScreen repo={project?.Root ?? ""} />
          ) : activeTab?.view ? (
            <TreeContext.Provider value={activeTree}>
              <ChatView
                taskPanel={taskPanel}
                onOpenSettings={() => setScreen("settings")}
                view={activeTab.view}
                onFork={(id) => model.open(id)}
                onOpenFile={openFile}
                onOpenRun={openRun}
              />
            </TreeContext.Provider>
          ) : (
            <p className="empty">
              Open a chat from the history or start a new one with +.
            </p>
          )}
        </div>
        {project &&
          screenKind === "chat" &&
          (pane || (agentsOpen && activeTab?.view)) && (
            <RightPanel
              preview={!!pane}
              agents={agentsOpen && activeTab?.view && (
                <AgentsPanel task={taskPanel.data} key={activeTab.id} view={activeTab.view} onOpenRun={openRun} />
              )}
            >
              {pane?.kind === "file" && (
                <Viewer
                  repo={root}
                  at={pane.at}
                  onClose={closePane}
                  onOpenFile={openFile}
                />
              )}
              {pane?.kind === "diff" && (
                <DiffPane
                  file={pane.file}
                  onOpenFile={openFile}
                  onClose={closePane}
                />
              )}
              {pane?.kind === "run" && (
                <RunView
                  key={pane.nonce}
                  repo={reportRoot}
                  id={pane.id}
                  show={pane.show}
                  onClose={closePane}
                />
              )}
              {pane?.kind === "journal" && (
                <JournalView repo={project.Root} onClose={closePane} />
              )}
            </RightPanel>
          )}
        </div>
        </div>
      </div>
      {quick && project && (
        <QuickOpen
          repo={root}
          onOpen={(p) => openFile(p)}
          onClose={() => setQuick(false)}
        />
      )}
    </main>
    </ProjectActionsContext.Provider>
  );
}

// CloseProjectDialog — вопрос при закрытии проекта, в вкладках которого идёт
// работа: тот же выбор, что у вкладки с идущим ходом.
function CloseProjectDialog(props: {
  name: string;
  chats: number;
  onStop(): void;
  onKeep(): void;
  onCancel(): void;
}) {
  return (
    <div
      role="alertdialog"
      aria-label="Close a working project"
      className="dialog"
    >
      <p>
        “{props.name}” still has work going on
        {props.chats > 0
          ? `: ${props.chats} ${props.chats === 1 ? "chat" : "chats"}`
          : ""}
        . Stop it or keep it running in the background?
      </p>
      <button type="button" onClick={props.onStop}>
        Stop and close
      </button>
      <button type="button" autoFocus onClick={props.onKeep}>
        Keep them running
      </button>
      <button type="button" onClick={props.onCancel}>
        Cancel
      </button>
    </div>
  );
}
