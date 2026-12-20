import type { runs } from "../api/models";

// Источник — сохранённый отчёт. Настройки после прогона могли измениться.
export function AuthorAttempts({ author }: { author: runs.Detail["Report"]["test_author"] }) {
  if (!author || (!author.attempts?.length && !author.errors?.length)) return null;
  return (
    <section aria-label="Test author">
      <h4>Test author</h4>
      {author.errors?.map((d) => (
        <p key={JSON.stringify(d)}>{d.file}:{d.line} · {d.message}</p>
      ))}
      {author.attempts?.map((a) => {
        const outcome = !a.accepted ? "rejected — " + a.failure
          : !a.fix ? "accepted"
          : author.rechecked ? "fixed and rechecked" : "accepted on base";
        return (
          <p key={a.attempt}>
            #{a.attempt} {a.fallback && "fallback "}{a.fix ? "fix" : "creation"} · {a.model || a.profile} ({a.lane}) ·{" "}
            {outcome} · {a.input_tokens} in, {a.output_tokens} out
          </p>
        );
      })}
    </section>
  );
}
