// Разбор дифа git на файлы — как splitPatch в chat/diffs.go.
import type { chat } from "../api/models";

export function splitPatch(text: string): chat.FileDiff[] {
  const out: chat.FileDiff[] = [];
  for (let part of ("\n" + text).split("\ndiff --git ")) {
    if (part.trim() === "") continue;
    part = "diff --git " + part;
    const f: chat.FileDiff = { Path: "", Added: 0, Removed: 0, Binary: false, Patch: part.replace(/\n+$/, "") + "\n" };
    let inHunk = false;
    for (const line of part.split("\n")) {
      if (line.startsWith("@@")) inHunk = true;
      else if (!inHunk && line.startsWith("+++ ") && line !== "+++ /dev/null") f.Path = line.replace(/^\+\+\+ b\//, "").replace(/\t$/, "");
      else if (!inHunk && line.startsWith("--- ") && f.Path === "" && line !== "--- /dev/null") f.Path = line.replace(/^--- a\//, "").replace(/\t$/, "");
      else if (!inHunk && line.startsWith("Binary files ")) f.Binary = true;
      else if (inHunk && line.startsWith("+")) f.Added++;
      else if (inHunk && line.startsWith("-")) f.Removed++;
    }
    if (f.Path === "") {
      const head = part.slice("diff --git ".length).split("\n", 1)[0];
      const i = head.indexOf(" b/");
      if (i >= 0) f.Path = head.slice(i + 3);
    }
    out.push(f);
  }
  return out;
}
