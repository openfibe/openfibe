import { highlight, langFor, MAX_HIGHLIGHT } from "./highlight";

test("the language comes from the file name", () => {
  expect(langFor("cmd/main.go")).toBe("go");
  expect(langFor("src/App.tsx")).toBe("tsx");
  expect(langFor("a.py")).toBe("python");
  expect(langFor("deploy.yml")).toBe("yaml");
  expect(langFor("Makefile")).toBe("make");
  expect(langFor("build/Dockerfile")).toBe("docker");
  expect(langFor("README.md")).toBe("markdown");
  expect(langFor("notes.unknownext")).toBe("");
  expect(langFor("LICENSE")).toBe("");
});

test("code is highlighted line by line with both themes", async () => {
  const html = await highlight("package a\n\nfunc F() {}\n", "go");
  const box = document.createElement("div");
  box.innerHTML = html ?? "";
  expect(box.querySelectorAll(".line")).toHaveLength(4);
  expect(box.textContent).toContain("func F() {}");
  expect(html).toContain("--shiki-dark");
});

test("markup in a file stays text", async () => {
  const html = await highlight('<script>alert(1)</script>\n<img src=x onerror="alert(2)">\n', "html");
  const box = document.createElement("div");
  box.innerHTML = html ?? "";
  expect(box.querySelector("script, img")).toBeNull();
  expect(box.textContent).toContain("<script>alert(1)</script>");
});

test("an unknown language or a huge file is not highlighted", async () => {
  expect(await highlight("text", "")).toBeNull();
  expect(await highlight("x".repeat(MAX_HIGHLIGHT + 1), "go")).toBeNull();
});
