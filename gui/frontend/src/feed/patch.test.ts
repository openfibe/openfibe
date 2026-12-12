import { diffRows, splitPatch } from "./patch";

const PATCH = `diff --git a/a.go b/a.go
index 1..2 100644
--- a/a.go
+++ b/a.go
@@ -1,2 +1,2 @@
-old
+new
 same
diff --git a/gen.go b/gen.go
deleted file mode 100644
--- a/gen.go
+++ /dev/null
@@ -1 +0,0 @@
-package gen
diff --git a/b.go b/b.go
new file mode 100644
--- /dev/null
+++ b/b.go
@@ -0,0 +1,2 @@
+package b
+// --- not a header
diff --git a/logo.png b/logo.png
Binary files a/logo.png and b/logo.png differ
`;

test("a git diff splits into files with their counts", () => {
  const got = splitPatch(PATCH).map(({ Path, Added, Removed, Binary }) => ({ Path, Added, Removed, Binary }));
  expect(got).toEqual([
    { Path: "a.go", Added: 1, Removed: 1, Binary: false },
    { Path: "gen.go", Added: 0, Removed: 1, Binary: false },
    { Path: "b.go", Added: 2, Removed: 0, Binary: false },
    { Path: "logo.png", Added: 0, Removed: 0, Binary: true },
  ]);
  expect(splitPatch(PATCH)[0].Patch.startsWith("diff --git a/a.go b/a.go\n")).toBe(true);
  expect(splitPatch("")).toEqual([]);
});

test("a path with a space loses the tab git puts after it", () => {
  const p = 'diff --git a/a b.go b/a b.go\nnew file mode 100644\n--- /dev/null\t\n+++ b/a b.go\t\n@@ -0,0 +1 @@\n+x\n';
  expect(splitPatch(p).map((f) => f.Path)).toEqual(["a b.go"]);
});

test("side by side rows pair removed and added lines and keep line numbers", () => {
  const rows = diffRows(`diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -10,5 +10,5 @@ func f() {
 keep
-old1
-old2
-old3
+new1
 tail
+more
\\ No newline at end of file
`);
  expect(rows).toEqual([
    { kind: "hunk", text: "@@ -10,5 +10,5 @@ func f() {" },
    { kind: "line", left: { n: 10, text: "keep", kind: "ctx" }, right: { n: 10, text: "keep", kind: "ctx" } },
    { kind: "line", left: { n: 11, text: "old1", kind: "del" }, right: { n: 11, text: "new1", kind: "add" } },
    { kind: "line", left: { n: 12, text: "old2", kind: "del" }, right: null },
    { kind: "line", left: { n: 13, text: "old3", kind: "del" }, right: null },
    { kind: "line", left: { n: 14, text: "tail", kind: "ctx" }, right: { n: 12, text: "tail", kind: "ctx" } },
    { kind: "line", left: null, right: { n: 13, text: "more", kind: "add" } },
    { kind: "note", text: "\\ No newline at end of file" },
  ]);
});

test("side by side rows of a new file and of lines that look like headers", () => {
  const rows = diffRows("diff --git a/q b/q\nnew file mode 100644\n--- /dev/null\n+++ b/q\n@@ -0,0 +1,2 @@\n+++ x\n+--- y\n");
  expect(rows).toEqual([
    { kind: "hunk", text: "@@ -0,0 +1,2 @@" },
    { kind: "line", left: null, right: { n: 1, text: "++ x", kind: "add" } },
    { kind: "line", left: null, right: { n: 2, text: "--- y", kind: "add" } },
  ]);
  // Кусок без счёта строк («@@ -3 +3 @@») тоже даёт номера.
  expect(diffRows("@@ -3 +3 @@\n-a\n+b\n")[1]).toEqual({ kind: "line", left: { n: 3, text: "a", kind: "del" }, right: { n: 3, text: "b", kind: "add" } });
});

test("pairs do not cross hunks", () => {
  const rows = diffRows("@@ -1 +1 @@\n-a\n@@ -9 +8 @@\n+b\n");
  expect(rows).toEqual([
    { kind: "hunk", text: "@@ -1 +1 @@" },
    { kind: "line", left: { n: 1, text: "a", kind: "del" }, right: null },
    { kind: "hunk", text: "@@ -9 +8 @@" },
    { kind: "line", left: null, right: { n: 8, text: "b", kind: "add" } },
  ]);
});
