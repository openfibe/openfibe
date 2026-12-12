// Markdown документа проекта (desktop-app «Рендер Markdown»): таблицы, списки
// задач, якоря заголовков, картинки проекта, блоки диаграмм. Сырой HTML
// экранируется; картинка проекта получает адрес позже, от Go (data-src);
// внешняя картинка — ссылка; итог чистит DOMPurify. Диаграммы и подсветку кода
// дорисовывает MarkdownDoc.
import DOMPurify from "dompurify";
import MarkdownIt from "markdown-it";
import type { Token } from "markdown-it";
import { decodePath } from "../feed/markdown";

const md = new MarkdownIt({ html: false, linkify: true, typographer: false });
const purify = DOMPurify(window);
// Адреса в документе ставит только наш рендер: у ссылок — «#», у картинок — data-src.
purify.addHook("uponSanitizeAttribute", (_node, data) => {
  const name = data.attrName.toLowerCase();
  if ((name === "href" && data.attrValue !== "#") || name === "src" || name === "srcset") data.keepAttr = false;
});

const EXTERNAL = /^(https?:|mailto:)/i;
const SCHEME = /^[a-z][a-z0-9+.-]*:/i;

// DIAGRAMS — язык блока кода → вид диаграммы.
const DIAGRAMS: Record<string, string> = { mermaid: "mermaid", plantuml: "plantuml", puml: "plantuml", uml: "plantuml", d2: "d2" };

// resolveLink — путь файла проекта по ссылке из документа docPath: от каталога
// документа, «/» в начале — от корня проекта; #L12 — строка.
export function resolveLink(docPath: string, href: string): { path: string; line: number } {
  const [raw, frag = ""] = href.split("#");
  const line = Number(/^L(\d+)/.exec(frag)?.[1] ?? 0);
  const rel = decodePath(raw);
  const parts = rel.startsWith("/") ? [] : docPath.split("/").slice(0, -1);
  for (const seg of rel.split("/")) {
    if (seg === "" || seg === ".") continue;
    if (seg === ".." && parts.length > 0 && parts[parts.length - 1] !== "..") parts.pop();
    else parts.push(seg);
  }
  return { path: parts.join("/"), line };
}

// slug — якорь заголовка, как у GitHub: строчные буквы, пробелы — дефисы.
export function slug(text: string): string {
  return text
    .trim()
    .toLowerCase()
    .replace(/[^\p{L}\p{N}\s_-]/gu, "")
    .replace(/\s/g, "-");
}

interface Env {
  doc: string;
  slugs: Map<string, number>;
}

// envOf — окружение рендера; без него (чужой вызов) — документ в корне.
const envOf = (env: unknown): Env => (env as Env | undefined) ?? { doc: "", slugs: new Map() };

const attr = (t: Token, name: string) => String(t.attrGet(name) ?? "");
const esc = (s: string) => md.utils.escapeHtml(s);

function linkAttrs(href: string, env: Env): string {
  if (EXTERNAL.test(href)) return `href="#" data-external="${esc(href)}" title="${esc(href)}"`;
  if (href.startsWith("#")) return `href="#" data-anchor="${esc(decodePath(href.slice(1)))}"`;
  if (!SCHEME.test(href) && href !== "") {
    const { path, line } = resolveLink(env.doc, href);
    return `href="#" data-file="${esc(path)}" data-line="${line || ""}" title="${esc(href)}"`;
  }
  return `href="#" title="${esc(href)}"`;
}

md.renderer.rules.link_open = (tokens, idx, _o, env) => `<a ${linkAttrs(attr(tokens[idx], "href"), envOf(env))}>`;

md.renderer.rules.image = (tokens, idx, _o, e) => {
  const env = envOf(e);
  const t = tokens[idx];
  const src = attr(t, "src");
  const alt = t.content || src;
  if (EXTERNAL.test(src)) return `<a ${linkAttrs(src, env)}>${esc(alt)}</a>`;
  if (SCHEME.test(src) || src === "") return esc(alt);
  return `<img data-src="${esc(resolveLink(env.doc, src).path)}" alt="${esc(alt)}">`;
};

const fence = md.renderer.rules.fence!;
md.renderer.rules.fence = (tokens, idx, opts, env, self) => {
  const t = tokens[idx];
  const kind = DIAGRAMS[t.info.trim().split(/\s+/)[0].toLowerCase()];
  if (kind) return `<pre class="diagram-src" data-diagram="${kind}"><code>${esc(t.content)}</code></pre>\n`;
  return fence(tokens, idx, opts, env, self);
};

md.renderer.rules.heading_open = (tokens, idx, _o, e) => {
  const env = envOf(e);
  const t = tokens[idx];
  const text = tokens[idx + 1]?.children?.map((c) => c.content).join("") ?? "";
  let id = slug(text);
  const n = env.slugs.get(id) ?? 0;
  env.slugs.set(id, n + 1);
  if (n > 0) id = `${id}-${n}`;
  return `<${t.tag} id="${esc(id)}">`;
};

// Списки задач: «[ ] » и «[x] » в начале пункта — отметка, которую нельзя менять.
md.core.ruler.push("task_lists", (state) => {
  const ts = state.tokens;
  for (let i = 2; i < ts.length; i++) {
    const inline = ts[i];
    if (inline.type !== "inline" || ts[i - 1].type !== "paragraph_open" || ts[i - 2].type !== "list_item_open") continue;
    const m = /^\[([ xX])\] /.exec(inline.content);
    const first = inline.children?.[0];
    if (!m || !first || first.type !== "text") continue;
    first.content = first.content.slice(m[0].length);
    const box = new state.Token("html_inline", "", 0);
    box.content = `<input type="checkbox" disabled${m[1] === " " ? "" : " checked"}> `;
    inline.children!.unshift(box);
    ts[i - 2].attrJoin("class", "task");
  }
});

// renderDocument — безопасный HTML документа docPath (путь от корня проекта).
export function renderDocument(text: string, docPath: string): string {
  const env: Env = { doc: docPath, slugs: new Map() };
  return purify.sanitize(md.render(text, env as unknown as Record<string, never>), {
    FORBID_TAGS: ["style", "form", "button", "iframe", "object", "embed", "svg", "math", "textarea", "select"],
    ALLOW_DATA_ATTR: true,
  });
}
