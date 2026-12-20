// Подпись «репозиторий · ветка» у проекта-ворктри в полосе проектов; у основного
// ворктри и вне репозитория её нет. Обновляется вместе с меткой ветки: по окончании
// хода и прогона и после действий панели (version из контекста окна).
import { useEffect } from "react";
import { useBackend } from "../api/backend";
import { useOverview } from "./context";
import { projectCaption } from "./labels";

export function ProjectCaption({ root, version }: { root: string; version?: unknown }) {
  const backend = useBackend();
  const { result, refresh } = useOverview(root, version);
  useEffect(() => backend.subscribe((ev) => {
    if (ev.Kind === "run" || (ev.Kind === "turn" && ev.Turn && ev.Turn.State !== "running")) void refresh();
  }), [backend, refresh]);
  const text = projectCaption(result?.Refusal ? null : result?.Overview);
  if (!text) return null;
  return <span className="project-caption" title={text}>{text}</span>;
}
