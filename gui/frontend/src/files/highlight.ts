// Подсветка синтаксиса просмотрщика (design §10): shiki на движке регулярных
// выражений JavaScript (без WebAssembly: CSP окна его не пускает). Языки и темы
// загружаются при первом использовании.
import { createHighlighterCore, type HighlighterCore } from "shiki/core";
import { createJavaScriptRegexEngine } from "shiki/engine/javascript";
import { bundledLanguages, bundledLanguagesAlias } from "shiki/langs";
import { bundledThemes } from "shiki/themes";

// MAX_HIGHLIGHT — дальше подсветка слишком медленная: файл показывается текстом.
export const MAX_HIGHLIGHT = 512 * 1024;

const NAMES: Record<string, string> = { makefile: "make", gnumakefile: "make", dockerfile: "docker", containerfile: "docker", justfile: "just" };
const EXTS: Record<string, string> = { h: "c", hpp: "cpp", mjs: "javascript", cjs: "javascript", mts: "typescript", cts: "typescript", sum: "", mod: "" };

// langFor — язык shiki по имени файла; "" — неизвестен.
export function langFor(path: string): string {
  const name = (path.split("/").pop() ?? "").toLowerCase();
  if (name in NAMES) return NAMES[name];
  const dot = name.lastIndexOf(".");
  if (dot <= 0) return "";
  const ext = name.slice(dot + 1);
  if (ext in EXTS) return EXTS[ext];
  if (ext in bundledLanguages) return canonical(ext);
  return "";
}

// canonical — основное имя языка вместо псевдонима (py → python).
function canonical(id: string): string {
  const alias = bundledLanguagesAlias as Record<string, unknown>;
  for (const [name, load] of Object.entries(bundledLanguages)) {
    if (name !== id && load === alias[id] && !(name in alias)) return name;
  }
  return id;
}

let core: Promise<HighlighterCore> | null = null;

function highlighter(): Promise<HighlighterCore> {
  core ??= createHighlighterCore({
    themes: [bundledThemes["github-light"], bundledThemes["github-dark"]],
    langs: [],
    engine: createJavaScriptRegexEngine({ forgiving: true }),
  });
  return core;
}

// highlight — HTML подсвеченного текста (строки — span.line); null — без подсветки.
// Текст файла shiki экранирует: разметка в нём остаётся текстом.
export async function highlight(text: string, lang: string): Promise<string | null> {
  if (!lang || text.length > MAX_HIGHLIGHT) return null;
  const load = (bundledLanguages as Record<string, (typeof bundledLanguages)[keyof typeof bundledLanguages]>)[lang];
  if (!load) return null;
  const h = await highlighter();
  if (!h.getLoadedLanguages().includes(lang)) await h.loadLanguage(load);
  return h.codeToHtml(text, { lang, themes: { light: "github-light", dark: "github-dark" }, defaultColor: "light" });
}
