// Карточка вопроса (спека «Карточка вопроса»): радиокнопки для одного варианта,
// чекбоксы для нескольких, свой ответ последним; пояснения и рекомендация
// видны сразу; всё — родными элементами формы, поэтому с клавиатуры.
import { useState, type FormEvent } from "react";
import type { Question, chat } from "../api/models";

export interface GivenAnswer {
  question: string;
  selected?: string[];
  text?: string;
}

interface Draft {
  selected: number[];
  own: boolean; // выбран «свой ответ» (у одного варианта)
  text: string;
}

function answered(q: Question, d: Draft): boolean {
  if (q.kind === "text") return d.text.trim() !== "";
  if (q.kind === "single") return d.own ? d.text.trim() !== "" : d.selected.length === 1;
  return d.selected.length > 0 || d.text.trim() !== "";
}

function toAnswer(q: Question, d: Draft): chat.Answer {
  if (q.kind === "single") return d.own ? { Selected: [], Text: d.text.trim() } : { Selected: d.selected, Text: "" };
  if (q.kind === "text") return { Selected: [], Text: d.text.trim() };
  return { Selected: [...d.selected].sort((a, b) => a - b), Text: d.text.trim() };
}

export interface QuestionCardProps {
  card: number;
  questions: Question[];
  onAnswer(card: number, answers: chat.Answer[]): Promise<void>;
  onDecline(card: number): Promise<void>;
}

export function QuestionCard({ card, questions, onAnswer, onDecline }: QuestionCardProps) {
  const [drafts, setDrafts] = useState<Draft[]>(() => questions.map(() => ({ selected: [], own: false, text: "" })));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const left = questions.filter((q, i) => !answered(q, drafts[i])).length;

  const set = (i: number, d: Partial<Draft>) => setDrafts((all) => all.map((x, j) => (j === i ? { ...x, ...d } : x)));

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (left > 0 || busy) return;
    setBusy(true);
    setError("");
    try {
      await onAnswer(card, questions.map((q, i) => toAnswer(q, drafts[i])));
    } catch (err) {
      setError(String(err));
      setBusy(false);
    }
  };

  return (
    <form className="card question" aria-label="Question" data-waiting onSubmit={(e) => void submit(e)}>
      {questions.map((q, i) => {
        const d = drafts[i];
        const name = `q-${card}-${i}`;
        return (
          <fieldset key={i}>
            <legend>{q.question}</legend>
            {q.kind === "text" ? (
              <textarea aria-label={`Answer to: ${q.question}`} value={d.text} onChange={(e) => set(i, { text: e.target.value })} />
            ) : (
              <>
                {(q.options ?? []).map((o, n) => (
                  <label key={n} className="option">
                    <input
                      type={q.kind === "single" ? "radio" : "checkbox"}
                      name={name}
                      checked={q.kind === "single" ? !d.own && d.selected[0] === n : d.selected.includes(n)}
                      onChange={(e) =>
                        q.kind === "single"
                          ? set(i, { selected: [n], own: false })
                          : set(i, { selected: e.target.checked ? [...d.selected, n] : d.selected.filter((x) => x !== n) })
                      }
                    />
                    <span className="label">{o.label}</span>
                    {o.recommended && <span className="recommended"> (recommended)</span>}
                    {o.description && <span className="description"> — {o.description}</span>}
                  </label>
                ))}
                <label className="option own">
                  {q.kind === "single" ? (
                    <input type="radio" name={name} checked={d.own} onChange={() => set(i, { own: true, selected: [] })} />
                  ) : null}
                  <span className="label">Your own answer</span>
                  <input
                    type="text"
                    aria-label={`Your own answer to: ${q.question}`}
                    value={d.text}
                    onChange={(e) => set(i, q.kind === "single" ? { text: e.target.value, own: true, selected: [] } : { text: e.target.value })}
                  />
                </label>
              </>
            )}
          </fieldset>
        );
      })}
      <div className="actions">
        {questions.length > 1 && <span className="left">{left === 0 ? "All answered" : `${left} of ${questions.length} left`}</span>}
        <button type="submit" disabled={left > 0 || busy}>
          Answer
        </button>
        <button
          type="button"
          disabled={busy}
          onClick={() => {
            setBusy(true);
            void onDecline(card).catch((err) => {
              setError(String(err));
              setBusy(false);
            });
          }}
        >
          Decline
        </button>
      </div>
      {error && <p role="alert">{error}</p>}
    </form>
  );
}

// AnsweredCard — вопрос и выбранный ответ; новых ответов не принимает.
export function AnsweredCard({ answers, declined, questions }: { answers: GivenAnswer[]; declined: boolean; questions: string[] }) {
  return (
    <div className="card question answered" aria-label="Answered question">
      {declined
        ? questions.map((q, i) => (
            <p key={i}>
              <strong>{q}</strong> — declined
            </p>
          ))
        : answers.map((a, i) => (
            <p key={i}>
              <strong>{a.question}</strong> — {[...(a.selected ?? []), ...(a.text ? [a.text] : [])].join("; ")}
            </p>
          ))}
    </div>
  );
}

// parseGiven читает ответ из результата ask_user; null — не ответ.
export function parseGiven(text: string): GivenAnswer[] | null {
  try {
    const v = JSON.parse(text) as { answers?: GivenAnswer[] };
    return Array.isArray(v.answers) ? v.answers : null;
  } catch {
    return null;
  }
}
