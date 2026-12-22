import { useEffect, useState } from "react";
import { useBackend } from "../api/backend";
import type { codex } from "../api/models";

export type CodexTarget = { name: string; model: string; program?: string };

// Один список на программу, даже когда несколько ролей используют разные модели Codex.
export function useCodexEfforts(repo: string, targets: CodexTarget[]) {
  const backend = useBackend();
  const [result, setResult] = useState<Record<string, string[]>>({});
  useEffect(() => {
    let live = true;
    const programs = new Map<string, Promise<codex.Model[] | null>>();
    setResult({});
    for (const { name, program = "", model } of targets) {
      let request = programs.get(program);
      if (!request) {
        request = backend.settings.CodexModels(repo, name).catch(() => null);
        programs.set(program, request);
      }
      void request.then((models) => {
        const levels = models?.find((m) => model ? m.ID === model : m.Default)?.Efforts;
        if (live && levels?.length) setResult((old) => ({ ...old, [name]: levels }));
      });
    }
    return () => { live = false; };
  }, [backend, repo, targets]);
  return result;
}

export function effortLevels(allowed?: string[] | null, advertised?: string[]) {
  return (allowed ?? []).filter((level) => !advertised || advertised.includes(level));
}

const title = (level: string) => level === "xhigh" ? "Extra high" : level[0].toUpperCase() + level.slice(1);

export function EffortSelect({ label, levels, value, inherited, onChange }: {
  label: string;
  levels: string[];
  value: string;
  inherited?: string;
  onChange: (level: string) => void;
}) {
  return (
    <select aria-label={label} value={value} onChange={(e) => onChange(e.target.value)}>
      <option value="">{inherited ? `Mode · ${title(inherited)}` : "Model default"}</option>
      {value && !levels.includes(value) && <option value={value} disabled>{title(value)} (unavailable)</option>}
      {levels.map((level) => <option key={level} value={level}>{title(level)}</option>)}
    </select>
  );
}
