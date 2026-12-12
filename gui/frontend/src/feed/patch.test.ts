import { splitPatch } from "./patch";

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
