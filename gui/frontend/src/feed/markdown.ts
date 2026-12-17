// Markdown ленты без исполнения чужого (спека «Чужое содержимое не исполняется»):
// сырой HTML экранируется, картинки не грузятся (вместо них ссылка), ссылки
// помечаются — внешние открывает Go после проверки адреса, файлы проекта —
// просмотрщик. Итог ещё раз чистит DOMPurify.
import DOMPurify from "dompurify";
import MarkdownIt from "markdown-it";
import type { Token } from "markdown-it";

const md = new MarkdownIt({ html: false, linkify: true, typographer: false });

const EXTERNAL = /^(https?:|mailto:)/i;
const SCHEME = /^[a-z][a-z0-9+.-]*:/i;

// FILE_REF — путь файла с номером строки в тексте: internal/a.go:42.
const FILE_REF = /(^|[^\w/.:-])((?:[\w.-]+\/)*[\w-][\w.-]*\.[A-Za-z0-9]{1,8}):(\d+)(?::\d+)?/g;

function attr(t: Token, name: string): string {
  return String(t.attrGet(name) ?? "");
}

// Картинка не грузится ни с какого адреса: на её месте ссылка с адресом.
md.renderer.rules.image = (tokens, idx) => {
  const t = tokens[idx];
  const src = attr(t, "src");
  const alt = t.content || src;
  return `<a ${linkAttrs(src)}>${md.utils.escapeHtml(alt)}</a>`;
};

// decodePath — путь ссылки без percent-кодировки; битую кодировку оставляет как есть.
export function decodePath(path: string): string {
  try {
    return decodeURI(path);
  } catch {
    return path;
  }
}

function linkAttrs(href: string): string {
  const esc = md.utils.escapeHtml(href);
  if (EXTERNAL.test(href)) return `href="${esc}" data-external="${esc}" title="${esc}"`;
  if (!SCHEME.test(href) && !href.startsWith("#") && href !== "") {
    const [path, frag] = href.split("#");
    const line = /^L(\d+)/.exec(frag ?? "")?.[1] ?? "";
    return `href="#" data-file="${md.utils.escapeHtml(decodePath(path))}" data-line="${line}" title="${esc}"`;
  }
  return `href="#" title="${esc}"`;
}

// Одиночный перевод строки в тексте пользователя — перенос: он писал в
// несколько строк и ждёт их же в ленте. В ответах модели — как в Markdown.
// Флаг идёт через env отрисовки, а не через options.breaks общего экземпляра md.
interface RenderEnv {
  breaks?: boolean;
}

md.renderer.rules.softbreak = (_tokens, _idx, _options, env) => ((env as RenderEnv | undefined)?.breaks ? "<br>\n" : "\n");

md.renderer.rules.link_open = (tokens, idx) => `<a ${linkAttrs(attr(tokens[idx], "href"))}>`;

// Пути с номером строки в обычном тексте становятся ссылками на файл.
md.core.ruler.push("file_refs", (state) => {
  for (const block of state.tokens) {
    if (block.type !== "inline" || !block.children) continue;
    const out: Token[] = [];
    let inLink = 0;
    for (const t of block.children) {
      if (t.type === "link_open") inLink++;
      if (t.type === "link_close") inLink--;
      if (t.type !== "text" || inLink > 0) {
        out.push(t);
        continue;
      }
      let last = 0;
      const text = t.content;
      for (const m of text.matchAll(FILE_REF)) {
        const start = m.index! + m[1].length;
        if (start > last) out.push(textToken(state, text.slice(last, start)));
        const open = new state.Token("html_inline", "", 0);
        open.content = `<a href="#" data-file="${md.utils.escapeHtml(m[2])}" data-line="${m[3]}">`;
        out.push(open, textToken(state, text.slice(start, m.index! + m[0].length)));
        const close = new state.Token("html_inline", "", 0);
        close.content = "</a>";
        out.push(close);
        last = m.index! + m[0].length;
      }
      if (last === 0) out.push(t);
      else if (last < text.length) out.push(textToken(state, text.slice(last)));
    }
    block.children = out;
  }
});

function textToken(state: { Token: typeof Token }, content: string): Token {
  const t = new state.Token("text", "", 0);
  t.content = content;
  return t;
}

const ALLOWED_URI = /^(?:https?:|mailto:|#)/i;

// renderMarkdown — безопасный HTML для текста модели или пользователя;
// breaks превращает одиночные переводы строк в <br>.
export function renderMarkdown(text: string, breaks = false): string {
  return DOMPurify.sanitize(md.render(text, { breaks } satisfies RenderEnv), {
    ALLOWED_URI_REGEXP: ALLOWED_URI,
    FORBID_TAGS: ["img", "style", "form", "input", "button", "iframe", "object", "embed", "svg", "math"],
    ALLOW_DATA_ATTR: true,
  });
}
