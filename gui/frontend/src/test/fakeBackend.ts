// Подделка Backend для тестов: методы — vi.fn с ответами по умолчанию,
// события посылает тест.
import { vi } from "vitest";
import type { Backend } from "../api/backend";
import type { ChatEvent } from "../api/models";

export interface FakeBackend extends Backend {
  emit(ev: ChatEvent): void;
  openChat(id: string): void;
}

type Section = Record<string, (...args: never[]) => Promise<unknown>>;

function section(over: Record<string, unknown>): Section {
  return new Proxy({} as Section, {
    get(target, key: string) {
      if (!(key in target)) {
        target[key] = (key in over ? over[key] : vi.fn(async () => undefined)) as Section[string];
      }
      return target[key];
    },
  });
}

export function fakeBackend(over: {
  chat?: Record<string, unknown>;
  app?: Record<string, unknown>;
  files?: Record<string, unknown>;
  diagrams?: Record<string, unknown>;
  runs?: Record<string, unknown>;
  settings?: Record<string, unknown>;
  workspace?: Record<string, unknown>;
  dialogs?: Record<string, unknown>;
} = {}): FakeBackend {
  const subs = new Set<(ev: ChatEvent) => void>();
  const opens = new Set<(id: string) => void>();
  return {
    chat: section(over.chat ?? {}) as unknown as Backend["chat"],
    app: section(over.app ?? {}) as unknown as Backend["app"],
    files: section(over.files ?? {}) as unknown as Backend["files"],
    diagrams: section(over.diagrams ?? {}) as unknown as Backend["diagrams"],
    runs: section(over.runs ?? {}) as unknown as Backend["runs"],
    settings: section(over.settings ?? {}) as unknown as Backend["settings"],
    workspace: section(over.workspace ?? {}) as unknown as Backend["workspace"],
    dialogs: section(over.dialogs ?? {}) as unknown as Backend["dialogs"],
    subscribe(fn) {
      subs.add(fn);
      return () => subs.delete(fn);
    },
    emit(ev) {
      subs.forEach((fn) => fn(ev));
    },
    onOpenChat(fn) {
      opens.add(fn);
      return () => opens.delete(fn);
    },
    openChat(id) {
      opens.forEach((fn) => fn(id));
    },
  };
}
