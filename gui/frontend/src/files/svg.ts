// Чистка SVG диаграмм (desktop-app «Чужое содержимое не исполняется»): рисунок
// Mermaid, PlantUML или D2 вставляется в окно без скриптов, обработчиков и
// обращений к сети. Ссылки остаются, но открывает их Go по щелчку (data-external).
import DOMPurify from "dompurify";

const purify = DOMPurify(window);

const EXTERNAL = /^(https?:|mailto:)/i;
// LOCAL — ссылка внутри рисунка или встроенная картинка.
const LOCAL = /^(#|data:image\/(png|jpe?g|gif|webp);)/i;
const LOCAL_URL = /^\s*(['"]?)\s*(#|data:)/i;

// cleanCss оставляет в CSS только ссылки внутри рисунка и встроенные данные.
export function cleanCss(css: string): string {
  return css
    .replace(/@import[^;]*;?/gi, "")
    .replace(/(-webkit-)?image-set\([^)]*\)/gi, "none")
    .replace(/url\(([^)]*)\)/gi, (m, inner: string) => (LOCAL_URL.test(inner) ? m : "none"));
}

purify.addHook("uponSanitizeElement", (node) => {
  if (node.nodeName.toLowerCase() === "style" && node.textContent) node.textContent = cleanCss(node.textContent);
});

purify.addHook("uponSanitizeAttribute", (node, data) => {
  const name = data.attrName.toLowerCase();
  const value = data.attrValue.trim();
  if (name === "href" || name === "xlink:href") {
    const el = node as Element;
    if (el.nodeName.toLowerCase() === "a") {
      if (EXTERNAL.test(value)) el.setAttribute("data-external", value);
      data.keepAttr = false;
      return;
    }
    if (!LOCAL.test(value)) data.keepAttr = false;
    return;
  }
  if (/url\(|image-set\(|@import/i.test(value)) data.attrValue = cleanCss(data.attrValue);
});

// Адрес внешней ссылки виден до щелчка (спека: ссылка называет, куда ведёт):
// подсказка <title> с адресом вместо своей подсказки рисунка.
purify.addHook("afterSanitizeAttributes", (node) => {
  const url = node.nodeName.toLowerCase() === "a" ? (node as Element).getAttribute("data-external") : null;
  if (!url) return;
  for (const t of [...node.childNodes]) if (t.nodeName.toLowerCase() === "title") node.removeChild(t);
  const title = node.ownerDocument.createElementNS("http://www.w3.org/2000/svg", "title");
  title.textContent = url;
  node.insertBefore(title, node.firstChild);
});

// cleanSvg — безопасная разметка SVG для вставки в окно.
export function cleanSvg(svg: string): string {
  return purify.sanitize(svg, {
    USE_PROFILES: { svg: true, svgFilters: true },
    ADD_TAGS: ["use"],
    FORBID_TAGS: ["script", "foreignObject", "iframe", "object", "embed", "set", "animate", "animateMotion", "animateTransform", "discard"],
    // Ссылки (href, xlink:href) решает хук выше: ALLOWED_URI_REGEXP DOMPurify
    // проверял бы значения всех атрибутов, вплоть до d у path.
    ADD_ATTR: ["data-external"],
  });
}
