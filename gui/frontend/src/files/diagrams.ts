// Диаграммы документа (desktop-app «Рендер Markdown»): Mermaid и PlantUML рисуются
// в окне, D2 — в Go. Всё без сети: библиотеки встроены и грузятся при первой
// диаграмме, у PlantUML внешние библиотеки и !include закрыты загрузчиками.
// Любой рисунок проходит cleanSvg.
import { cleanSvg } from "./svg";

type Global = typeof globalThis & Record<string, unknown>;

let seq = 0;

async function mermaid(source: string, dark: boolean): Promise<string> {
  const { default: m } = await import("mermaid");
  m.initialize({
    startOnLoad: false,
    securityLevel: "strict",
    theme: dark ? "dark" : "default",
    htmlLabels: false,
    flowchart: { htmlLabels: false },
    suppressErrorRendering: true,
  });
  const id = `mermaid-${++seq}`;
  try {
    return (await m.render(id, source)).svg;
  } finally {
    // При ошибке Mermaid оставляет в документе свой временный узел.
    document.getElementById(`d${id}`)?.remove();
  }
}

// PLANTUML_ASSETS — что PlantUML грузит сам, по имени файла; остальное недоступно.
const PLANTUML_ASSETS: Record<string, () => Promise<unknown>> = {
  "themes.js": () => import("@plantuml/core/themes.js"),
  "emoji.js": () => import("@plantuml/core/emoji.js"),
  "openiconic.js": () => import("@plantuml/core/openiconic.js"),
};

let plantumlReady: Promise<{ renderToString: RenderToString }> | null = null;

type RenderToString = (lines: string[], ok: (svg: string) => void, err: (msg: string) => void, opts?: { dark?: boolean }) => void;

function loadPlantuml(): Promise<{ renderToString: RenderToString }> {
  plantumlReady ??= (async () => {
    const g = globalThis as Global;
    const viz = (await import("@plantuml/core/viz-global.js")) as Record<string, unknown>;
    g.PLANTUML_VIZ = (viz.default as unknown) ?? viz;
    // Библиотеки и темы — только встроенные: загрузчик не ходит в сеть.
    g.PLANTUML_STDLIB_LOADER = (url: string, ok: () => void, err: (m: string) => void) => {
      const name = url.split("/").pop() ?? url;
      const load = PLANTUML_ASSETS[name];
      if (!load) {
        err(`${name} is not available offline`);
        return;
      }
      load().then(
        () => ok(),
        (e) => err(String(e)),
      );
    };
    g.PLANTUML_FILE_LOADER = (path: string, _from: unknown, _ok: unknown, err: (m: string) => void) => err(`include ${path} is not supported`);
    return (await import("@plantuml/core")) as unknown as { renderToString: RenderToString };
  })();
  return plantumlReady;
}

// plantumlError — причина ошибки, если PlantUML отдал вместо схемы картинку
// с ошибкой («PlantUML version …», «[From … (line N)]», последней строкой — причина).
// shift — сколько строк дописано перед текстом блока (@startuml).
export function plantumlError(svg: string, shift = 0): string | null {
  const doc = new DOMParser().parseFromString(svg, "image/svg+xml");
  const texts = [...doc.querySelectorAll("text")].map((t) => (t.textContent ?? "").trim()).filter(Boolean);
  if (!texts[0]?.startsWith("PlantUML version")) return null;
  const from = texts.map((t) => /^\[From .*\(line (\d+)\)\s*\]$/.exec(t)).find(Boolean);
  if (!from) return null;
  return `line ${Math.max(1, Number(from[1]) - shift)}: ${texts[texts.length - 1]}`;
}

async function plantuml(source: string, dark: boolean): Promise<string> {
  const { renderToString } = await loadPlantuml();
  const wrap = !/^\s*@start/m.test(source);
  const text = wrap ? `@startuml\n${source}\n@enduml` : source;
  const svg = await new Promise<string>((resolve, reject) => renderToString(text.split("\n"), resolve, (m) => reject(new Error(m)), { dark }));
  const err = plantumlError(svg, wrap ? 1 : 0);
  if (err) throw new Error(err);
  return svg;
}

// renderers — кто рисует диаграммы в окне (тесты подменяют).
export const renderers = { mermaid, plantuml };

// renderDiagram — чистый SVG диаграммы kind; ошибка — с причиной.
export async function renderDiagram(kind: string, source: string, dark: boolean, d2: (source: string, dark: boolean) => Promise<string>): Promise<string> {
  let svg: string;
  if (kind === "mermaid") svg = await renderers.mermaid(source, dark);
  else if (kind === "plantuml") svg = await renderers.plantuml(source, dark);
  else if (kind === "d2") svg = await d2(source, dark);
  else throw new Error(`unknown diagram kind ${kind}`);
  return cleanSvg(svg);
}
