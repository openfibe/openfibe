// Сторож языка фронтенда (AGENTS.md §4): строки интерфейса — по-английски.
// Кириллица допустима только в комментариях и тестах.
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";

function sources(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) return sources(p);
    return /\.(ts|tsx)$/.test(name) && !/\.test\.(ts|tsx)$/.test(name) ? [p] : [];
  });
}

// cyrillicOutsideComments — строки кода с кириллицей вне комментариев.
export function cyrillicOutsideComments(text: string): number[] {
  const code = text
    .replace(/\/\*[\s\S]*?\*\//g, (m) => m.replace(/[^\n]/g, " "))
    .replace(/\/\/.*$/gm, "");
  return code.split("\n").flatMap((line, i) => (/[Ѐ-ӿ]/.test(line) ? [i + 1] : []));
}

test("interface strings are English", () => {
  const bad = sources(join(__dirname)).flatMap((p) =>
    cyrillicOutsideComments(readFileSync(p, "utf8")).map((n) => `${p}:${n}`),
  );
  expect(bad).toEqual([]);
});

test("the guard sees Cyrillic in code but not in comments", () => {
  expect(cyrillicOutsideComments('// коммент\nconst a = "строка";\n/* ещё\n */ const b = 1;')).toEqual([2]);
});
