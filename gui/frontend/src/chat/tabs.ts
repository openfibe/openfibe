// Вкладки диалогов (спека «Вкладки диалогов»): у каждой открытой вкладки своя
// синхронизация, поэтому состояние фоновой вкладки видно сразу. Порядок и
// активная вкладка сохраняются в состоянии окна и возвращаются после перезапуска.
import type { Backend } from "../api/backend";
import type { history } from "../api/models";
import { SessionSync, type SessionView } from "./session";

// TABS — ключ состояния окна со вкладками.
export const TABS = "tabs";

export interface SavedTabs {
  open: string[];
  active: string;
  // last — последняя активная вкладка каждого проекта (desktop-app «Вкладки проекта»).
  last?: Record<string, string>;
}

export type TabStatus = "idle" | "running" | "waiting" | "unread" | "error";

export interface Tab {
  id: string;
  view: SessionView | null;
  status: TabStatus;
}

export interface TabsSnapshot {
  tabs: Tab[];
  active: string;
  error: string;
}

export function lastTurn(v: SessionView): history.Turn | undefined {
  return v.turns.reduce<history.Turn | undefined>(
    (a, t) => (!a || t.Number > a.Number ? t : a),
    undefined,
  );
}

function lastMessage(v: SessionView): number {
  return v.messages.reduce((m, x) => Math.max(m, x.ID), 0);
}

// tabStatus — что показать на вкладке: ждёт человека важнее идущего хода,
// ошибка — последний ход упал, непрочитанное — ответ пришёл, пока вкладка
// была неактивной.
// projectStatus — самое важное состояние вкладок проекта root для его кнопки
// в полосе проектов: ждёт ответа, ошибка, работает, новый ответ.
export function projectStatus(tabs: Tab[], root: string): TabStatus {
  const st = new Set(
    tabs.filter((t) => t.view?.session.Repo === root).map((t) => t.status),
  );
  for (const s of ["waiting", "error", "running", "unread"] as const)
    if (st.has(s)) return s;
  return "idle";
}

export function tabStatus(
  v: SessionView | null,
  seen: number | undefined,
): TabStatus {
  if (!v) return "idle";
  if (v.pending.length > 0) return "waiting";
  const t = lastTurn(v);
  if (t?.State === "running") return "running";
  if (t?.State === "failed") return "error";
  if (seen !== undefined && lastMessage(v) > seen) return "unread";
  return "idle";
}

export class TabsModel {
  private order: string[] = [];
  private pendingCreates = new Set<string>();
  private active = "";
  private syncs = new Map<string, SessionSync>();
  private views = new Map<string, SessionView | null>();
  // seen — последнее сообщение, которое видел пользователь; у активной вкладки
  // двигается само.
  private seen = new Map<string, number>();
  // last — последняя активная вкладка проекта: к ней возвращает showProject.
  private last = new Map<string, string>();
  private error = "";
  private listeners = new Set<() => void>();
  private snap: TabsSnapshot = { tabs: [], active: "", error: "" };

  constructor(private readonly backend: Backend) {}

  subscribe = (fn: () => void): (() => void) => {
    this.listeners.add(fn);
    return () => this.listeners.delete(fn);
  };

  snapshot = (): TabsSnapshot => this.snap;

  // restore открывает вкладки прошлого запуска; удалённые диалоги отпадают.
  async restore(): Promise<void> {
    const saved = ((await this.backend.app.UIState(
      TABS,
    )) as SavedTabs | null) ?? { open: [], active: "" };
    for (const id of saved.open ?? []) this.attach(id);
    for (const [root, id] of Object.entries(saved.last ?? {}))
      this.last.set(root, id);
    // Пустая активная — окно стояло в проекте без вкладок: так и остаётся.
    this.active =
      saved.active === "" || this.order.includes(saved.active)
        ? saved.active
        : (this.order[0] ?? "");
    this.changed(false);
  }

  // open показывает диалог во вкладке (новой — справа) и делает её активной.
  open(id: string): void {
    if (!this.syncs.has(id)) this.attach(id);
    this.activate(id);
  }

  creating(repo: string): boolean {
    return this.pendingCreates.has(repo);
  }

  // create начинает диалог в проекте repo и открывает его.
  async create(repo: string): Promise<string> {
    this.pendingCreates.add(repo);
    this.changed(false);
    try {
      const x = await this.backend.chat.Create(repo);
      this.open(x.ID);
      return x.ID;
    } finally {
      this.pendingCreates.delete(repo);
      this.changed(false);
    }
  }

  activate(id: string): void {
    if (!this.syncs.has(id)) return;
    this.active = id;
    this.remember(id);
    this.markSeen(id);
    this.changed(true);
  }

  // showProject делает активной вкладку проекта root: запомненную, иначе первую
  // его вкладку, иначе никакую.
  showProject(root: string): void {
    const kept = this.last.get(root);
    const id =
      kept && this.repoOf(kept) === root
        ? kept
        : (this.inProject(root)[0] ?? "");
    this.active = id;
    if (id) this.markSeen(id);
    this.changed(true);
  }

  // running — в диалоге идёт ход (закрытие вкладки должно спросить).
  running(id: string): boolean {
    const v = this.views.get(id);
    return !!v && lastTurn(v)?.State === "running";
  }

  // inProject — вкладки диалогов проекта root; вкладка без загруженного
  // диалога проекта не знает и сюда не попадает.
  inProject(root: string): string[] {
    return this.order.filter((id) => this.views.get(id)?.session.Repo === root);
  }

  // view — состояние диалога вкладки; null — ещё не загружено.
  view(id: string): SessionView | null {
    return this.views.get(id) ?? null;
  }

  // close закрывает вкладку; stop — остановить идущий ход. Диалог не удаляется.
  async close(id: string, stop = false): Promise<void> {
    if (stop) await this.backend.chat.Stop(id);
    this.detach(id);
    this.changed(true);
  }

  // move ставит вкладку id на место to.
  move(id: string, to: number, repo?: string): void {
    const order = repo === undefined ? [...this.order] : this.inProject(repo);
    const i = order.indexOf(id);
    if (i < 0 || i === to) return;
    order.splice(i, 1);
    order.splice(Math.max(0, Math.min(to, order.length)), 0, id);
    // Заполняем только позиции текущего проекта, не сдвигая чужие вкладки.
    let next = 0;
    this.order = repo === undefined ? order : this.order.map((key) =>
      this.view(key)?.session.Repo === repo ? order[next++] : key,
    );
    this.changed(true);
  }

  // forget убирает вкладку удалённого диалога.
  forget(id: string): void {
    if (!this.syncs.has(id)) return;
    this.detach(id);
    this.changed(true);
  }

  dispose(): void {
    this.syncs.forEach((s) => s.close());
    this.syncs.clear();
  }

  private attach(id: string): void {
    if (this.syncs.has(id)) return;
    this.order.push(id);
    this.views.set(id, null);
    const sync = new SessionSync(
      id,
      {
        open: (x) => this.backend.chat.Open(x),
        subscribe: this.backend.subscribe,
      },
      (v) => this.update(id, v),
      (err) => this.failed(id, err),
    );
    this.syncs.set(id, sync);
  }

  // detach убирает вкладку; закрытую активную сменяет соседняя вкладка того же
  // проекта (справа, без неё слева), без них — никакая. Вкладка без загруженного
  // диалога проекта не знает: её сменяет соседняя вкладка окна, как прежде.
  private detach(id: string): void {
    const repo = this.repoOf(id);
    const i = this.order.indexOf(id);
    const rest = this.order.filter((x) => x !== id);
    if (this.active === id) {
      const same = (x: string) => repo === undefined || this.repoOf(x) === repo;
      const right = rest.slice(i).find(same);
      const left = rest.slice(0, i).reverse().find(same);
      this.active = right ?? left ?? "";
    }
    this.syncs.get(id)?.close();
    this.syncs.delete(id);
    this.views.delete(id);
    this.seen.delete(id);
    this.order = rest;
    if (this.active) {
      this.remember(this.active);
      this.markSeen(this.active);
    }
  }

  private repoOf(id: string): string | undefined {
    return this.views.get(id)?.session.Repo;
  }

  private remember(id: string): void {
    const repo = this.repoOf(id);
    if (repo) this.last.set(repo, id);
  }

  private update(id: string, v: SessionView): void {
    if (v.deleted) {
      this.forget(id);
      return;
    }
    const first = this.views.get(id) == null;
    this.views.set(id, v);
    // Открытое из прошлого запуска прочитано; дальше непрочитанное копится.
    if (first && !this.seen.has(id)) this.seen.set(id, lastMessage(v));
    if (id === this.active) {
      this.markSeen(id);
      if (first) this.remember(id);
    }
    this.changed(false);
  }

  private failed(id: string, err: unknown): void {
    const text = String(err);
    // Диалог удалён в другом месте: вкладка отпадает.
    if (/not found/i.test(text)) {
      this.forget(id);
      return;
    }
    this.error = text;
    this.changed(false);
  }

  private markSeen(id: string): void {
    const v = this.views.get(id);
    if (v) this.seen.set(id, lastMessage(v));
  }

  private changed(save: boolean): void {
    this.snap = {
      tabs: this.order.map((id) => {
        const view = this.views.get(id) ?? null;
        return { id, view, status: tabStatus(view, this.seen.get(id)) };
      }),
      active: this.active,
      error: this.error,
    };
    this.listeners.forEach((fn) => fn());
    if (save)
      void this.backend.app.SetUIState(TABS, {
        open: this.order,
        active: this.active,
        last: Object.fromEntries(this.last),
      } satisfies SavedTabs);
  }
}
