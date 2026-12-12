import { insert, rankFiles, rankSkills, trigger } from "./suggest";

test("an @ after a space or at the start asks for files", () => {
  expect(trigger("look at @ma")).toEqual({ kind: "file", query: "ma", start: 8 });
  expect(trigger("@")).toEqual({ kind: "file", query: "", start: 0 });
  expect(trigger('see (@"pkg/a')).toEqual({ kind: "file", query: "pkg/a", start: 5 });
  expect(trigger("mail me@host")).toBeNull();
  expect(trigger("@main.go done")).toBeNull();
});

test("a slash asks for skills only as the first word", () => {
  expect(trigger("/pl")).toEqual({ kind: "skill", query: "pl", start: 0 });
  expect(trigger("  /")).toEqual({ kind: "skill", query: "", start: 2 });
  expect(trigger("run /pl")).toBeNull();
  expect(trigger("/plain now")).toBeNull();
});

test("files rank by name start, then name, then path", () => {
  const files = ["docs/main-notes.md", "cmd/fibe/main.go", "main.go", "internal/domain/x.go", "README.md"];
  expect(rankFiles(files, "main")).toEqual(["main.go", "cmd/fibe/main.go", "docs/main-notes.md", "internal/domain/x.go"]);
  expect(rankFiles(files, "MAIN")[0]).toBe("main.go");
  expect(rankFiles(Array.from({ length: 20 }, (_, i) => `f${i}.go`), "f")).toHaveLength(8);
});

test("skills rank by prefix, then by a match inside", () => {
  const list = [{ Name: "deploy", Description: "" }, { Name: "plan", Description: "" }, { Name: "replan", Description: "" }];
  expect(rankSkills(list, "plan").map((s) => s.Name)).toEqual(["plan", "replan"]);
  expect(rankSkills(list, "").map((s) => s.Name)).toEqual(["deploy", "plan", "replan"]);
});

test("insert replaces the query and quotes paths with spaces", () => {
  const t = trigger("look at @ma")!;
  expect(insert("look at @ma", 11, t, "main.go")).toEqual({ text: "look at @main.go ", caret: 17 });
  expect(insert("look at @ma and", 11, t, "pkg/a b.go").text).toBe('look at @"pkg/a b.go" and');
  const q = trigger('x @"pk')!;
  expect(insert('x @"pk', 6, q, "pkg/a b.go").text).toBe('x @"pkg/a b.go" ');
  const s = trigger("/pl")!;
  expect(insert("/pl", 3, s, "plain")).toEqual({ text: "/plain ", caret: 7 });
});

test("a match in the file name beats a match in the directory", () => {
  expect(rankFiles(["main/a.go", "src/xmain.go"], "main")).toEqual(["src/xmain.go", "main/a.go"]);
});
