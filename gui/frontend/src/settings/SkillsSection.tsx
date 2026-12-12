// Скиллы (спека app-settings «Скиллы»): найденные скиллы с источником и
// предупреждениями. Шелл-вставки разрешаются только глобальному скиллу и только
// после показа команд; само правило держит ядро (skills.Discover), экран его называет.
import { useCallback, useEffect, useState } from "react";
import { useBackend } from "../api/backend";
import type { app } from "../api/models";
import type * as skills from "../../bindings/github.com/openfibe/openfibe/internal/core/skills/models";
import { delKey, errText, setKey, type Edit } from "./SettingsScreen";

const GLOBAL = "global";

export function SkillsSection({ s, repo, saveGlobal }: { s: app.Settings; repo: string; saveGlobal: (edits: Edit[]) => Promise<boolean> }) {
  const backend = useBackend();
  const [cat, setCat] = useState<skills.Catalog | null>(null);
  const [error, setError] = useState("");
  const [asking, setAsking] = useState("");
  const allowed = s.Config.Global.Values?.skills?.allow_shell ?? [];

  // Смена проекта перемонтирует раздел (экран перечитывается): ответ прежнего
  // проекта сюда не попадёт.
  const load = useCallback(async () => {
    try {
      setCat(await backend.settings.Skills(repo));
      setError("");
    } catch (err) {
      setError(errText(err));
    }
  }, [backend, repo]);

  useEffect(() => {
    void load();
  }, [load]);

  const write = async (next: string[]) => {
    setAsking("");
    await saveGlobal([next.length ? setKey(["skills", "allow_shell"], next) : delKey(["skills", "allow_shell"])]);
    await load();
  };

  return (
    <section aria-label="Skills" className="settings-skills">
      <h3>Skills</h3>
      {error && <p className="error">{error}</p>}
      <ul>
        {(cat?.skills ?? []).map((sk) => {
          const global = sk.root === GLOBAL;
          const cmds = sk.shell_commands ?? [];
          return (
            <li key={sk.dir} aria-label={sk.name}>
              <div>
                <strong>{sk.name}</strong> {sk.description && <span className="muted">{sk.description}</span>}
              </div>
              <div className="muted">
                {global ? "Global skill" : "Project skill"} · {sk.dir}
              </div>
              {sk.shell_cmds > 0 && !global && <div className="muted">Shell inserts stay disabled: only global skills may run them.</div>}
              {sk.shell_cmds > 0 && global && sk.shell_allowed && (
                <div>
                  <span>Shell inserts run: {cmds.join(", ")}</span>{" "}
                  <button type="button" onClick={() => void write(allowed.filter((n) => n !== sk.name))}>
                    Disallow shell inserts
                  </button>
                </div>
              )}
              {sk.shell_cmds > 0 && global && !sk.shell_allowed && asking !== sk.name && (
                <button type="button" onClick={() => setAsking(sk.name)}>
                  Allow shell inserts…
                </button>
              )}
              {asking === sk.name && (
                <div className="confirm-block">
                  <p>These commands will run each time the skill is used:</p>
                  <ul>
                    {cmds.map((c, i) => (
                      <li key={i}>
                        <code>{c}</code>
                      </li>
                    ))}
                  </ul>
                  <button type="button" onClick={() => void write([...allowed, sk.name])}>
                    Allow these commands
                  </button>{" "}
                  <button type="button" onClick={() => setAsking("")}>
                    Cancel
                  </button>
                </div>
              )}
            </li>
          );
        })}
      </ul>
      {(cat?.shadowed ?? []).map((x) => (
        <p key={x.dir} className="warning">
          {x.dir} is hidden by {x.by}
        </p>
      ))}
      {(cat?.problems ?? []).map((x) => (
        <p key={x.dir} className="warning">
          {x.dir}: {x.error}
        </p>
      ))}
      {(cat?.unknown_allow_shell ?? []).map((n) => (
        <p key={n} className="warning">
          allow_shell names {n}, but no global skill has that name.
        </p>
      ))}
    </section>
  );
}
