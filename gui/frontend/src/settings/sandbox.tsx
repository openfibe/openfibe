// Подбор песочницы (settings-autofill, design §4): программа контейнеров и скачанный
// образ под язык проекта находятся сами, пользователь только включает песочницу.
import { useEffect, useState } from "react";
import { useBackend } from "../api/backend";
import type { app } from "../api/models";
import { errText, setKey, type Edit } from "./SettingsScreen";

export type Sandbox = {
  options: app.SandboxOptions | null; // null — программа контейнеров ещё не ответила
  // prepare записывает найденный образ, если своего нет; false — запись не удалась.
  prepare: () => Promise<boolean>;
};

export function useSandbox(repo: string, s: app.Settings | null, saveGlobal: (edits: Edit[]) => Promise<boolean>): Sandbox {
  const backend = useBackend();
  const [options, setOptions] = useState<app.SandboxOptions | null>(null);
  const ask = async (): Promise<app.SandboxOptions | null> => {
    try {
      return (await backend.settings.SandboxOptions(repo)) ?? null;
    } catch (err) {
      return { Runtimes: null, Runtime: "", Images: null, Image: "", Pull: "", Problem: errText(err) };
    }
  };
  useEffect(() => setOptions(null), [repo]);
  // Экран перечитан (Reload или запись) — образы могли измениться.
  useEffect(() => {
    if (!s) return;
    let live = true;
    void ask().then((o) => live && setOptions(o));
    return () => {
      live = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [backend, repo, s]);

  const prepare = async () => {
    const own = s?.Config.Global.Values?.sandbox;
    if (own?.image) return true;
    const o = options ?? (await ask());
    if (!o?.Image) return true; // включить можно, о нехватке образа скажет SandboxProblem
    const edits = [setKey(["sandbox", "image"], o.Image)];
    // Без ключа runtime fibe берёт docker.
    if (!own?.runtime && o.Runtime !== "docker") edits.push(setKey(["sandbox", "runtime"], o.Runtime));
    return saveGlobal(edits);
  };
  return { options, prepare };
}

// SandboxProblem — почему включённая песочница без образа не заработает и что сделать.
export function SandboxProblem({ sandbox: { options: o, prepare }, what }: { sandbox: Sandbox; what: string }) {
  if (!o) return null;
  return (
    <p className="warning">
      {what} cannot start: no container image is set.{" "}
      {o.Problem ? (
        o.Problem
      ) : o.Image ? (
        <button type="button" onClick={() => void prepare()}>
          Use {o.Image}
        </button>
      ) : o.Pull ? (
        <>
          Run <code>{o.Pull}</code> in a terminal, then press Reload.
        </>
      ) : (
        "Choose an image under Swarm runs that has the project's tools."
      )}
    </p>
  );
}
