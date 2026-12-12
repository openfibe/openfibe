// Подсказки поля ввода: файлы после «@» (как mentionRe в chat/attach.go) и скиллы
// после «/» первым словом (как explicitSkill).
import type { chat } from "../api/models";

export type Trigger = { kind: "file" | "skill"; query: string; start: number };

const MAX = 8;

// trigger — что подсказывать для текста до каретки; start — где начинается «@» или «/».
export function trigger(before: string): Trigger | null {
  const file = /(?:^|[\s(\[{«"'])@("?)([^\s"]*)$/.exec(before);
  if (file) return { kind: "file", query: file[2], start: before.length - file[2].length - file[1].length - 1 };
  const skill = /^\s*\/(\S*)$/.exec(before);
  if (skill) return { kind: "skill", query: skill[1], start: before.length - skill[1].length - 1 };
  return null;
}

function base(path: string): string {
  return path.slice(path.lastIndexOf("/") + 1);
}

// rankFiles: сначала имя файла с начала запроса, потом имя с запросом внутри, потом путь.
export function rankFiles(files: string[], query: string): string[] {
  const q = query.toLowerCase();
  const score = (p: string) => {
    const b = base(p).toLowerCase();
    if (b.startsWith(q)) return 0;
    if (b.includes(q)) return 1;
    if (p.toLowerCase().includes(q)) return 2;
    return -1;
  };
  return files
    .map((p) => ({ p, s: score(p) }))
    .filter((x) => x.s >= 0)
    .sort((a, b) => a.s - b.s || a.p.length - b.p.length || (a.p < b.p ? -1 : 1))
    .slice(0, MAX)
    .map((x) => x.p);
}

export function rankSkills(list: chat.SkillChoice[], query: string): chat.SkillChoice[] {
  const q = query.toLowerCase();
  const starts = list.filter((s) => s.Name.toLowerCase().startsWith(q));
  const inside = list.filter((s) => !s.Name.toLowerCase().startsWith(q) && s.Name.toLowerCase().includes(q));
  return [...starts, ...inside].slice(0, MAX);
}

// insert ставит выбранное на место запроса; возвращает текст и место каретки.
export function insert(text: string, caret: number, t: Trigger, value: string): { text: string; caret: number } {
  const token = t.kind === "skill" ? "/" + value : /\s/.test(value) ? `@"${value}"` : "@" + value;
  const rest = text.slice(caret);
  const tail = rest.startsWith(" ") ? rest : " " + rest;
  const head = text.slice(0, t.start) + token;
  return { text: head + tail, caret: head.length + 1 };
}
