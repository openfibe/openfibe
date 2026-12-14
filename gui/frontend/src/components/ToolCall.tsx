// Вызов инструмента в ленте: свёрнут; правка — с дифом, команда — с кодом
// выхода и выводом.
import type { CommandPayload, FetchPayload, QuestionPayload } from "../api/models";
import { useChatActions } from "../chat/actions";
import type { FeedItem } from "../feed/items";
import { commandOutput, editDiff, toolTarget } from "../feed/items";
import { ImageStrip } from "./ChatImage";
import { DiffView } from "./DiffView";
import { FetchCard } from "./FetchCard";
import type { OpenFile } from "./Markdown";
import { PermissionCard } from "./PermissionCard";
import { AnsweredCard, QuestionCard, parseGiven } from "./QuestionCard";

type ToolItem = Extract<FeedItem, { kind: "tool" }>;

// AskUser — вопрос оркестратора: открытая карточка, ответ или прерванный вопрос.
function AskUser({ item }: { item: ToolItem }) {
  const actions = useChatActions();
  if (item.card) {
    const p = item.card.Payload as unknown as QuestionPayload;
    return <QuestionCard card={item.card.ID} questions={p.questions} onAnswer={actions.answer} onDecline={actions.decline} />;
  }
  const asked = ((item.input.questions as { question?: string }[] | undefined) ?? []).map((q) => q.question ?? "");
  if (item.result) {
    const given = parseGiven(item.result.text);
    if (given) return <AnsweredCard answers={given} declined={false} questions={asked} />;
    return <AnsweredCard answers={[]} declined questions={asked} />;
  }
  return (
    <div className="card question answered" aria-label="Unanswered question">
      {asked.map((q, i) => (
        <p key={i}>{q}</p>
      ))}
    </div>
  );
}

export function ToolCall({ item, onOpenFile, session = "" }: { item: ToolItem; onOpenFile?: OpenFile; session?: string }) {
  const actions = useChatActions();
  if (item.name === "ask_user") return <AskUser item={item} />;
  const target = toolTarget(item.name, item.input);
  const edits = item.name === "write_file" || item.name === "edit_file";
  const files = item.diff?.Files ?? [];
  const fallback = item.name === "edit_file" && !item.diff ? editDiff(item.input) : null;
  const shown = files.length > 0 ? files : fallback ? [fallback] : [];
  const cmd = item.name === "terminal" && item.result ? commandOutput(item.result) : null;
  const failed = item.result?.isError || (cmd?.code ?? 0) !== 0;
  return (
    <div className={`tool${failed ? " failed" : ""}`}>
      <details open={(edits && shown.length > 0) || item.card?.Kind === "command" || item.card?.Kind === "fetch"}>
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
        {item.card?.Kind === "command" && (
          <PermissionCard card={item.card.ID} command={item.card.Payload as unknown as CommandPayload} onDecide={actions.decide} />
        )}
        {item.card?.Kind === "fetch" && (
          <FetchCard card={item.card.ID} fetch={item.card.Payload as unknown as FetchPayload} onDecide={actions.decide} />
        )}
        {!cmd && item.result && (!edits || item.result.isError) && <pre className="output">{item.result.text}</pre>}
        {item.result?.images && <ImageStrip session={session} images={item.result.images} />}
      </details>
    </div>
  );
}
