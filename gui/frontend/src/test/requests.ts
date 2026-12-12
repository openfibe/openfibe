// requests — что в отрисованном содержимом могло бы исполниться или обратиться
// к сети (desktop-app «Чужое содержимое не исполняется»). Пусто — чисто.
// Ссылки допустимы только «#»; картинки — только встроенные data:image.
const URL_ATTRS = ["src", "srcset", "href", "xlink:href", "poster", "background", "action", "formaction", "data", "ping", "manifest", "codebase", "cite"];
const LOCAL = /^(#.*|data:image\/[a-z+.-]+[;,].*)$/is;
const CSS_URL = /url\(\s*(['"]?)\s*(?!#|data:)|@import|image-set\(/i;

export function requests(root: ParentNode): string[] {
  const out: string[] = [];
  for (const el of root.querySelectorAll("*")) {
    const tag = el.nodeName.toLowerCase();
    if (["script", "iframe", "object", "embed", "frame", "frameset", "base", "form", "link", "portal", "applet"].includes(tag)) out.push(`<${tag}>`);
    if (tag === "meta" && el.hasAttribute("http-equiv")) out.push("<meta http-equiv>");
    if (tag === "style" && CSS_URL.test(el.textContent ?? "")) out.push(`<style> ${el.textContent?.slice(0, 80)}`);
    for (const a of el.attributes) {
      const name = a.name.toLowerCase();
      const value = a.value.trim();
      if (name.startsWith("on")) out.push(`<${tag} ${name}>`);
      if (/^\s*(javascript|vbscript):/i.test(value)) out.push(`<${tag} ${name}=${value.slice(0, 40)}>`);
      if (URL_ATTRS.includes(name) && value !== "" && !LOCAL.test(value)) out.push(`<${tag} ${name}=${value.slice(0, 60)}>`);
      if (name === "style" && CSS_URL.test(value)) out.push(`<${tag} style=${value.slice(0, 60)}>`);
    }
  }
  return out;
}
