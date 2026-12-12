// Разбор дифа git на файлы — как splitPatch в chat/diffs.go.
import type { chat } from "../api/models";

export function splitPatch(text: string): chat.FileDiff[] {
  const out: chat.FileDiff[] = [];
  for (let part of ("\n" + text).split("\ndiff --git ")) {
    if (part.trim() === "") continue;
    part = "diff --git " + part;
    const f: chat.FileDiff = { Path: "", Added: 0, Removed: 0, Binary: false, Large: false, Patch: part.replace(/\n+$/, "") + "\n" };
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

// Строки дифа одного файла для вида «рядом»: удалённые слева, добавленные справа, подряд идущие
// удаления и добавления — парами; общие строки — с обеих сторон, с номерами.
export interface DiffCell {
  n: number;
  text: string;
  kind: "ctx" | "add" | "del";
}
export type DiffRow = { kind: "hunk" | "note"; text: string } | { kind: "line"; left: DiffCell | null; right: DiffCell | null };

export function diffRows(patch: string): DiffRow[] {
  const rows: DiffRow[] = [];
  let inHunk = false;
  let ln = 0;
  let rn = 0;
  let dels: DiffCell[] = [];
  let adds: DiffCell[] = [];
  const flush = () => {
    for (let i = 0; i < Math.max(dels.length, adds.length); i++) rows.push({ kind: "line", left: dels[i] ?? null, right: adds[i] ?? null });
    dels = [];
    adds = [];
  };
  for (const line of patch.split("\n")) {
    const hunk = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(line);
    if (hunk) {
      flush();
      inHunk = true;
      ln = Number(hunk[1]);
      rn = Number(hunk[2]);
      rows.push({ kind: "hunk", text: line });
    } else if (!inHunk || line === "") {
      continue;
    } else if (line.startsWith("-")) dels.push({ n: ln++, text: line.slice(1), kind: "del" });
    else if (line.startsWith("+")) adds.push({ n: rn++, text: line.slice(1), kind: "add" });
    else if (line.startsWith("\\")) {
      flush();
      rows.push({ kind: "note", text: line });
    } else {
      flush();
      const text = line.slice(1);
      rows.push({ kind: "line", left: { n: ln++, text, kind: "ctx" }, right: { n: rn++, text, kind: "ctx" } });
    }
  }
  flush();
  return rows;
}
