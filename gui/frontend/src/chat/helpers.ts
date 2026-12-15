// Предупреждение о недоступных помощниках (warn-unavailable-helpers, design §4):
// текст по готовности поиска и роя и скрытые причины по проектам.
import type { chat } from "../api/models";

export interface Cause {
  key: string; // по нему причина скрывается и узнаётся снова
  texts: string[];
  explore: boolean; // названа поиском
}

export interface Warning {
  causes: Cause[];
  text: string;
  settings: boolean; // причину исправляют в настройках
}

const trim = (address: string) => address.replace(/\/+$/, "");
const sentence = (s: string) => {
  const t = s.trim();
  return t.charAt(0).toUpperCase() + t.slice(1) + (/[.!?]$/.test(t) ? "" : ".");
};

// defaultText — что не так с default_local.
function defaultText(h: chat.Helpers): string {
  switch (h.DefaultProblem as string) {
    case "missing":
      return `default_local names ${h.DefaultLocal}, but there is no such profile.`;
    case "unusable":
      return `default_local names ${h.DefaultLocal}, which is not a free local model server with an address.`;
    default:
      return "default_local is not set.";
  }
}

// causeOf — причина помощника; null — он готов или не настроен вовсе.
function causeOf(h: chat.Helpers, x: chat.Helper, explore: boolean): Cause | null {
  const problem = x.Problem as string;
  const cause = (texts: string[], ...id: string[]): Cause => ({ key: [problem, ...id].join("|"), texts, explore });
  switch (problem) {
    case "":
    case "unset":
      return null;
    case "unreachable":
      return cause([`The local model server ${trim(x.Address)} does not answer. Start it, then check again.`], trim(x.Address));
    case "not_chosen":
      return cause([defaultText(h), "There is no single local profile to use instead."], h.DefaultProblem, h.DefaultLocal);
    case "missing":
      return cause(
        [x.Profile === h.DefaultLocal ? defaultText(h) : `The swarm needs the profile ${x.Profile}, but there is no such profile.`],
        x.Profile,
      );
    case "unusable":
      return cause([x.Profile === h.DefaultLocal ? defaultText(h) : `The swarm profile ${x.Profile} has no server address.`], x.Profile);
    default: // config, project: причина — сам текст ядра
      return cause([sentence(x.Detail)], x.Detail);
  }
}

const SETTINGS = ["missing", "unusable", "not_chosen"];

// warningOf собирает предупреждение; null — в этом диалоге ничего не сломано.
export function warningOf(h: chat.Helpers): Warning | null {
  const explore = causeOf(h, h.Explore, true);
  const swarm = causeOf(h, h.Swarm, false);
  if (!explore && !swarm) return null;
  const causes: Cause[] = explore ? [explore] : [];
  if (swarm && swarm.key !== explore?.key) causes.push(swarm);
  const texts = causes.flatMap((c) => c.texts);
  // Запасной профиль заменяет default_local, а не то, чего не хватило рою.
  const spare = ["missing", "unusable"].includes(h.DefaultProblem) && !h.Explore.Problem;
  if (spare) texts.push(defaultText(h), `Project search uses ${h.Explore.Profile} instead.`);
  texts.push(
    explore && swarm
      ? "The paid model reads the project itself and the swarm cannot start."
      : explore
        ? "The paid model reads the project itself."
        : "The swarm cannot start.",
  );
  return {
    causes,
    text: [...new Set(texts)].join(" "),
    settings: spare || [h.Explore.Problem, h.Swarm.Problem].some((p) => SETTINGS.includes(p)),
  };
}

// hidden — скрытые причины по проектам, до закрытия окна: ключ → названа ли поиском.
const hidden = new Map<string, Map<string, boolean>>();

export function hideCauses(repo: string, w: Warning) {
  const m = hidden.get(repo) ?? new Map<string, boolean>();
  for (const c of w.causes) m.set(c.key, c.explore || !!m.get(c.key));
  hidden.set(repo, m);
}

export const isHidden = (repo: string, w: Warning) => w.causes.every((c) => hidden.get(repo)?.has(c.key));

// forgetFixed убирает скрытые причины, которых в ответе больше нет. Диалог в режиме Plan
// о рое не судит: из него уходят только названные поиском.
export function forgetFixed(repo: string, w: Warning | null, plan: boolean) {
  const m = hidden.get(repo);
  for (const [key, explore] of m ?? []) {
    if (!w?.causes.some((c) => c.key === key) && (!plan || explore)) m?.delete(key);
  }
}

// resetHidden — для тестов: окно открыто заново.
export const resetHidden = () => hidden.clear();
