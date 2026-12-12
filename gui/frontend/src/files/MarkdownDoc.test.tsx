import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { BackendContext } from "../api/backend";
import { fakeBackend } from "../test/fakeBackend";
import { EVIL_SVG, HARMFUL } from "../test/harmful";
import { requests } from "../test/requests";
import { renderers } from "./diagrams";
import { MarkdownDoc } from "./MarkdownDoc";

function setup(text: string, onOpenFile = vi.fn(), image = vi.fn(async (): Promise<unknown> => ({ Mime: "image/png", Data: "iVBORw0KGgo=" }))) {
  const backend = fakeBackend({
    files: { Image: image },
    diagrams: { D2: vi.fn(async () => EVIL_SVG) },
  });
  const view = render(
    <BackendContext.Provider value={backend}>
      <MarkdownDoc repo="/p" path="docs/a.md" text={text} onOpenFile={onOpenFile} />
    </BackendContext.Provider>,
  );
  return { backend, view, onOpenFile };
}

beforeEach(() => {
  vi.spyOn(renderers, "mermaid").mockResolvedValue(EVIL_SVG);
  vi.spyOn(renderers, "plantuml").mockResolvedValue(EVIL_SVG);
});
afterEach(() => vi.restoreAllMocks());

// Сценарий «Скрипт в Markdown» и набор вредных документов: ни скрипта, ни запроса.
test.each(HARMFUL.map((t, i) => [i, t]))("harmful document %i runs nothing and requests nothing", async (_i, text) => {
  const { view } = setup(text as string);
  await act(async () => {
    await new Promise((r) => setTimeout(r, 50));
  });
  expect(requests(view.container)).toEqual([]);
});

test("project images are shown from the app", async () => {
  const { backend, view } = setup("![logo](img/logo.png)");
  await waitFor(() => expect(view.container.querySelector("img")?.getAttribute("src")).toBe("data:image/png;base64,iVBORw0KGgo="));
  expect(backend.files.Image).toHaveBeenCalledWith("/p", "docs/img/logo.png");
});

test("a missing image says why", async () => {
  setup("![logo](img/none.png) text", vi.fn(), vi.fn(async () => Promise.reject(new Error("image img/none.png: no such file"))));
  expect(await screen.findByText(/logo: Error: image img\/none.png: no such file/)).toBeTruthy();
  expect(screen.getByText(/text/)).toBeTruthy();
});

test("diagrams are drawn in place of their source", async () => {
  const { backend, view } = setup("# T\n\n```d2\nx -> y\n```\n\nafter\n");
  await waitFor(() => expect(view.container.querySelector(".diagram svg")).toBeTruthy());
  expect(backend.diagrams.D2).toHaveBeenCalledWith("x -> y\n", false);
  expect(view.container.querySelector("pre[data-diagram]")).toBeNull();
  expect(screen.getByText("after")).toBeTruthy();
});

// Сценарий «Ошибка в диаграмме»: исходный текст и причина на месте, остальное отрисовано.
test("a broken diagram keeps its source and says why", async () => {
  vi.spyOn(renderers, "mermaid").mockRejectedValue(new Error("Parse error on line 1"));
  const { view } = setup("```mermaid\ngraph TD; A-->\n```\n\n| a |\n|---|\n| b |\n");
  expect(await screen.findByText("Cannot draw the mermaid diagram: Parse error on line 1")).toBeTruthy();
  expect(view.container.querySelector("pre[data-diagram]")?.textContent).toBe("graph TD; A-->\n");
  expect(view.container.querySelector("td")?.textContent).toBe("b");
});

// Сценарий «Ссылка на соседний файл».
test("links open project files, anchors and the browser", async () => {
  const { backend, onOpenFile } = setup("# Top\n\n[next](next.md) [code](../cmd/main.go#L7) [site](https://example.com) [up](#top)\n");
  fireEvent.click(screen.getByText("next"));
  expect(onOpenFile).toHaveBeenCalledWith("docs/next.md", undefined);
  fireEvent.click(screen.getByText("code"));
  expect(onOpenFile).toHaveBeenLastCalledWith("cmd/main.go", 7);
  fireEvent.click(screen.getByText("site"));
  expect(backend.dialogs.OpenURL).toHaveBeenCalledWith("https://example.com");
  const top = screen.getByRole("heading", { name: "Top" });
  top.scrollIntoView = vi.fn();
  fireEvent.click(screen.getByText("up"));
  expect(top.scrollIntoView).toHaveBeenCalled();
});

test("code blocks are highlighted", async () => {
  const { view } = setup("```go\npackage a\n```\n");
  await waitFor(() => expect(view.container.querySelector(".shiki .line")).toBeTruthy(), { timeout: 5000 });
});
