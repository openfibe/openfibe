// Поиск через сервис модели и источники ответа в ленте (chat-web).
import type { FeedItem, Source } from "../feed/items";
import { ExternalLink } from "./ExternalLink";

type SearchItem = Extract<FeedItem, { kind: "search" }>;

// WebSearch — свёрнутый поиск: запрос, а внутри — найденное ссылками или причина отказа.
export function WebSearch({ item }: { item: SearchItem }) {
  return (
    <details className={`tool search${item.error ? " failed" : ""}`} role="group" aria-label="Web search">
      <summary>
        <span className="tool-name">web search</span> {item.query && <code>{item.query}</code>}
        {item.streaming && <span className="tool-running"> searching…</span>}
        {item.error && <span className="exit"> failed: {item.error}</span>}
      </summary>
      {item.results.length > 0 && (
        <ul className="search-results">
          {item.results.map((r) => (
            <li key={r.url}>
              <ExternalLink url={r.url}>{r.title}</ExternalLink>
              {r.pageAge && <span className="page-age"> {r.pageAge}</span>}
            </li>
          ))}
        </ul>
      )}
      {!item.streaming && !item.error && item.results.length === 0 && <p className="note">Nothing found.</p>}
    </details>
  );
}

// Sources — источники под текстом ответа.
export function Sources({ sources }: { sources: Source[] }) {
  return (
    <div className="sources">
      <span className="sources-title">Sources</span>
      <ul aria-label="Sources">
        {sources.map((s) => (
          <li key={s.url}>
            <ExternalLink url={s.url}>{s.title}</ExternalLink>
          </li>
        ))}
      </ul>
    </div>
  );
}
