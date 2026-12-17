import { vi } from "vitest";
import { renderMarkdown } from "./markdown";

function mount(html: string): HTMLElement {
  const div = document.createElement("div");
  div.innerHTML = html;
  document.body.appendChild(div);
  return div;
}

// Скрипт в Markdown: ни <script>, ни onerror, ни javascript: не исполняются.
test("scripts, handlers and javascript links never run", () => {
  const alert = vi.spyOn(window, "alert").mockImplementation(() => {});
  const html = renderMarkdown(
    "<script>alert(1)</script>\n\n<img src=x onerror=alert(2)>\n\n[click](javascript:alert(3)) <a href=\"javascript:alert(4)\">raw</a>\n\n[[x]](JaVaScRiPt:alert(5))",
  );
  const div = mount(html);
  expect(div.querySelector("script")).toBeNull();
  expect(div.querySelector("img")).toBeNull();
  // Обработчиков нет ни у одного элемента: onerror остался только текстом.
  div.querySelectorAll("*").forEach((el) => expect(Array.from(el.attributes).filter((x) => /^on/i.test(x.name))).toEqual([]));
  expect(div.textContent).toContain("onerror=alert(2)");
  div.querySelectorAll("a").forEach((a) => expect(a.getAttribute("href") ?? "").not.toMatch(/^javascript:/i));
  div.querySelectorAll("a").forEach((a) => a.click());
  expect(alert).not.toHaveBeenCalled();
  div.remove();
});

// Картинка с чужого адреса: обращения нет, на её месте ссылка с адресом.
test("a remote image becomes a link and is not fetched", () => {
  const html = renderMarkdown("![diagram](https://evil.example/x.png)");
  const div = mount(html);
  expect(div.querySelector("img")).toBeNull();
  const a = div.querySelector("a")!;
  expect(a.textContent).toBe("diagram");
  expect(a.getAttribute("data-external")).toBe("https://evil.example/x.png");
  expect(a.getAttribute("title")).toBe("https://evil.example/x.png");
  div.remove();
});

test("file paths with a line number link to the viewer, URLs do not", () => {
  const div = mount(renderMarkdown("see internal/core/a.go:42 and http://example.com:80/x and `b.go:7`"));
  const files = Array.from(div.querySelectorAll("a[data-file]"));
  expect(files.map((a) => [a.getAttribute("data-file"), a.getAttribute("data-line"), a.textContent])).toEqual([
    ["internal/core/a.go", "42", "internal/core/a.go:42"],
  ]);
  expect(div.querySelector("a[data-external]")!.getAttribute("data-external")).toBe("http://example.com:80/x");
  div.remove();
});

test("relative links open project files, tables render", () => {
  const div = mount(renderMarkdown("[design](docs/design.md#L12)\n\n| a | b |\n|---|---|\n| 1 | 2 |"));
  const a = div.querySelector("a")!;
  expect([a.getAttribute("data-file"), a.getAttribute("data-line")]).toEqual(["docs/design.md", "12"]);
  expect(a.getAttribute("href")).toBe("#");
  expect(div.querySelector("table td")!.textContent).toBe("1");
  div.remove();
});

test("a path inside link text stays part of that one link", () => {
  const div = mount(renderMarkdown("[see a.go:3](https://go.dev)"));
  expect(div.querySelectorAll("a")).toHaveLength(1);
  expect(div.querySelector("a")!.getAttribute("data-external")).toBe("https://go.dev");
  div.remove();
});

// Битая percent-кодировка в ссылке не роняет отрисовку (ревью этапа 4).
test("a link with broken percent encoding still renders", () => {
  const html = renderMarkdown("see [x](%E0) and [y](dir/a%20b.go#L3)");
  const box = document.createElement("div");
  box.innerHTML = html;
  const links = box.querySelectorAll("a");
  expect(links[0].getAttribute("data-file")).toBe("%E0");
  expect(links[1].getAttribute("data-file")).toBe("dir/a b.go");
  expect(links[1].getAttribute("data-line")).toBe("3");
});

// Текст пользователя в несколько строк остаётся в несколько строк; ответ модели — как в Markdown.
test("breaks turn single newlines into line breaks", () => {
  expect(mount(renderMarkdown("one\ntwo", true)).querySelectorAll("br")).toHaveLength(1);
  expect(mount(renderMarkdown("one\ntwo")).querySelectorAll("br")).toHaveLength(0);
});
