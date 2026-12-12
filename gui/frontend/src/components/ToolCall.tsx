// Вызов инструмента в ленте: свёрнут; правка — с дифом, команда — с кодом
// выхода и выводом.
import type { FeedItem } from "../feed/items";
import { commandOutput, editDiff, toolTarget } from "../feed/items";
import { DiffView } from "./DiffView";
import type { OpenFile } from "./Markdown";

type ToolItem = Extract<FeedItem, { kind: "tool" }>;

export function ToolCall({ item, onOpenFile }: { item: ToolItem; onOpenFile?: OpenFile }) {
  const target = toolTarget(item.name, item.input);
  const edits = item.name === "write_file" || item.name === "edit_file";
  const files = item.diff?.Files ?? [];
  const fallback = item.name === "edit_file" && !item.diff ? editDiff(item.input) : null;
  const shown = files.length > 0 ? files : fallback ? [fallback] : [];
  const cmd = item.name === "terminal" && item.result ? commandOutput(item.result) : null;
  const failed = item.result?.isError || (cmd?.code ?? 0) !== 0;
  return (
    <div className={`tool${failed ? " failed" : ""}`}>
      <details open={edits && shown.length > 0}>
        <summary>
          <span className="tool-name">{item.name}</span>{" "}
          {target &&
            (typeof item.input.path === "string" ? (
              <a
                href="#"
                onClick={(e) => {
                  e.preventDefault();
                  onOpenFile?.(target);
                }}
              >
                {target}
              </a>
            ) : (
              <code>{target}</code>
            ))}
          {item.streaming && <span className="tool-running"> running…</span>}
          {cmd && cmd.code !== null && <span className="exit"> exit {cmd.code}</span>}
          {item.result?.isError && <span className="exit"> failed</span>}
        </summary>
        {shown.map((f) => (
          <DiffView key={f.Path} file={f} />
        ))}
        {edits && item.diff?.Unavailable && <p className="note">Diff unavailable: {item.diff.Unavailable}</p>}
        {cmd && <pre className="output">{cmd.output || "(no output)"}</pre>}
        {!cmd && item.result && (!edits || item.result.isError) && <pre className="output">{item.result.text}</pre>}
      </details>
    </div>
  );
}
