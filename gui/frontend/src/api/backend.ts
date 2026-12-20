// Backend — всё, что окно зовёт у Go: диалоги, приложение, системные окна,
// события. Компоненты берут его из контекста, тесты подставляют подделку.
import { createContext, useContext } from "react";
import * as ChatAPI from "../../bindings/github.com/openfibe/openfibe/gui/internal/app/chatapi";
import * as AppAPI from "../../bindings/github.com/openfibe/openfibe/gui/internal/app/appapi";
import * as FilesAPI from "../../bindings/github.com/openfibe/openfibe/gui/internal/app/filesapi";
import * as RunsAPI from "../../bindings/github.com/openfibe/openfibe/gui/internal/app/runsapi";
import * as SettingsAPI from "../../bindings/github.com/openfibe/openfibe/gui/internal/app/settingsapi";
import * as DiagramAPI from "../../bindings/github.com/openfibe/openfibe/gui/internal/app/diagramapi";
import * as WorkspaceAPI from "../../bindings/github.com/openfibe/openfibe/gui/internal/app/workspaceapi";
import * as Dialogs from "../../bindings/github.com/openfibe/openfibe/gui/dialogs";
import { subscribeChat, subscribeOpenChat } from "./chat";
import type { ChatEvent } from "./models";

type Fn<F> = F extends (...args: infer A) => PromiseLike<infer R> ? (...args: A) => Promise<R> : never;
type Api<M> = { [K in keyof M]: Fn<M[K]> };

export interface Backend {
  chat: Api<typeof ChatAPI>;
  app: Api<typeof AppAPI>;
  files: Api<typeof FilesAPI>;
  diagrams: Api<typeof DiagramAPI>;
  runs: Api<typeof RunsAPI>;
  settings: Api<typeof SettingsAPI>;
  workspace: Api<typeof WorkspaceAPI>;
  dialogs: Api<typeof Dialogs>;
  subscribe(fn: (ev: ChatEvent) => void): () => void;
  onOpenChat(fn: (id: string) => void): () => void;
}

export const wailsBackend: Backend = {
  chat: ChatAPI as unknown as Api<typeof ChatAPI>,
  app: AppAPI as unknown as Api<typeof AppAPI>,
  files: FilesAPI as unknown as Api<typeof FilesAPI>,
  diagrams: DiagramAPI as unknown as Api<typeof DiagramAPI>,
  runs: RunsAPI as unknown as Api<typeof RunsAPI>,
  settings: SettingsAPI as unknown as Api<typeof SettingsAPI>,
  workspace: WorkspaceAPI as unknown as Api<typeof WorkspaceAPI>,
  dialogs: Dialogs as unknown as Api<typeof Dialogs>,
  subscribe: subscribeChat,
  onOpenChat: subscribeOpenChat,
};

export const BackendContext = createContext<Backend>(wailsBackend);

export function useBackend(): Backend {
  return useContext(BackendContext);
}
