import { renderDocument, resolveLink } from "./docmd";

function doc(text: string, path = "docs/guide.md"): HTMLElement {
  const box = document.createElement("div");
  box.innerHTML = renderDocument(text, path);
  return box;
}

test("relative links are resolved from the document's folder", () => {
  expect(resolveLink("docs/guide.md", "other.md")).toEqual({ path: "docs/other.md", line: 0 });
  expect(resolveLink("docs/guide.md", "../README.md#L12")).toEqual({ path: "README.md", line: 12 });
  expect(resolveLink("docs/guide.md", "./img/a%20b.png")).toEqual({ path: "docs/img/a b.png", line: 0 });
  expect(resolveLink("docs/guide.md", "/cmd/main.go")).toEqual({ path: "cmd/main.go", line: 0 });
  expect(resolveLink("guide.md", "../../etc/passwd")).toEqual({ path: "../../etc/passwd", line: 0 });
  expect(resolveLink("guide.md", "a.md#section")).toEqual({ path: "a.md", line: 0 });
});

test("tables, task lists and headings with anchors", () => {
  const box = doc("# Intro Part\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n- [x] done\n- [ ] todo\n- plain\n\n[jump](#intro-part)\n");
  expect(box.querySelector("table td")?.textContent).toBe("1");
  const boxes = [...box.querySelectorAll<HTMLInputElement>("input[type=checkbox]")];
  expect(boxes.map((b) => b.checked)).toEqual([true, false]);
  expect(boxes.every((b) => b.disabled)).toBe(true);
  expect(box.querySelector("li:last-child")?.textContent).toBe("plain");
  expect(box.querySelector("h1")?.id).toBe("intro-part");
  const twice = doc("## Notes\n\n## Notes\n");
  expect([...twice.querySelectorAll("h2")].map((h) => h.id)).toEqual(["notes", "notes-1"]);
  expect(box.querySelector("a")?.getAttribute("data-anchor")).toBe("intro-part");
});

test("project images wait for the app, outside images become links", () => {
  const box = doc("![logo](img/logo.png) ![remote](https://evil.example/x.png) ![data](data:image/png;base64,AA)");
  const img = box.querySelector("img");
  expect(img?.getAttribute("data-src")).toBe("docs/img/logo.png");
  expect(img?.getAttribute("src")).toBeNull();
  expect(img?.getAttribute("alt")).toBe("logo");
  expect(box.querySelectorAll("img")).toHaveLength(1);
  const remote = [...box.querySelectorAll("a")].find((a) => a.textContent === "remote");
  expect(remote?.getAttribute("data-external")).toBe("https://evil.example/x.png");
  expect(box.innerHTML).not.toContain("data:image");
});

test("diagram blocks keep their source for the renderer", () => {
  const box = doc("```mermaid\ngraph TD; A-->B\n```\n\n```puml\nA -> B\n```\n\n```d2\nx -> y\n```\n\n```go\npackage a\n```\n");
  const ds = [...box.querySelectorAll<HTMLElement>("[data-diagram]")];
  expect(ds.map((d) => [d.dataset.diagram, d.textContent])).toEqual([
    ["mermaid", "graph TD; A-->B\n"],
    ["plantuml", "A -> B\n"],
    ["d2", "x -> y\n"],
  ]);
  expect(box.querySelector("code.language-go")?.textContent).toBe("package a\n");
});

test("raw html and script links stay text", () => {
  const box = doc('<script>alert(1)</script>\n\n<img src=x onerror="alert(2)">\n\n[x](javascript:alert(3)) [y](vbscript:z) [z](file:///etc/passwd)\n');
  expect(box.querySelector("script, img[onerror]")).toBeNull();
  // Опасные адреса остаются текстом: ни в одном атрибуте их нет.
  for (const el of box.querySelectorAll("*")) {
    for (const a of el.attributes) expect(`${a.name}=${a.value}`).not.toMatch(/^on|javascript:|vbscript:|file:/i);
  }
  expect(box.querySelectorAll("a")).toHaveLength(0);
  expect(box.textContent).toContain("<script>alert(1)</script>");
});
