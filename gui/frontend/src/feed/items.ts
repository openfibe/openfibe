// Элементы ленты из сообщений диалога (спека «Лента диалога»): текст,
// рассуждения, вызовы инструментов с их результатом и дифом. Убранные
// откатом сообщения лента не показывает.
import type { chat, history } from "../api/models";
import type { SessionView } from "../chat/session";

export interface ToolResult {
  text: string;
  isError: boolean;
  images?: FeedImage[];
}

// FeedImage — ссылка на картинку диалога (chat-images).
export interface FeedImage {
  id: string;
  name: string;
}

// SearchResult — найденная страница поиска через сервис модели (chat-web).
export interface SearchResult {
  title: string;
  url: string;
  pageAge?: string;
}

// Source — источник ответа из ссылок текста.
export interface Source {
  title: string;
  url: string;
}

export type FeedItem =
  | { kind: "local"; key: string; attempt: history.LocalAttempt }
  | { kind: "failure"; key: string; text: string }
  | { kind: "user"; key: string; message: number; text: string; images?: FeedImage[] }
  | { kind: "text"; key: string; text: string; streaming?: boolean; sources?: Source[] }
  | { kind: "search"; key: string; query: string; results: SearchResult[]; error?: string; streaming?: boolean }
  | { kind: "thinking"; key: string; text: string; streaming?: boolean }
  | {
      kind: "tool";
      key: string;
      id: string;
      name: string;
      input: Record<string, unknown>;
      result?: ToolResult;
      diff?: chat.ActionDiff;
      card?: history.Pending; // открытая карточка этого вызова
      streaming?: boolean;
    }
  | { kind: "card"; key: string; card: history.Pending }
  | { kind: "run"; key: string; run: history.Run };

interface Block {
  type: string;
  text?: string;
  thinking?: string;
  id?: string;
  name?: string;
  input?: unknown;
  tool_use_id?: string;
  content?: unknown;
  is_error?: boolean;
  image?: string;
  citations?: { url?: string; title?: string }[];
}

// Найденное поиском: список страниц или ошибка сервиса.
interface Found {
  results: SearchResult[];
  error?: string;
}

function foundOf(content: unknown): Found {
  if (Array.isArray(content)) {
    const results = (content as { type?: string; url?: string; title?: string; page_age?: string }[])
      .filter((r) => r.type === "web_search_result" && r.url)
      .map((r) => ({ title: r.title || r.url!, url: r.url!, ...(r.page_age && { pageAge: r.page_age }) }));
    return { results };
  }
  const err = content as { error_code?: string } | null;
  return { results: [], error: err?.error_code || "unknown error" };
}

// sourcesOf — источники текста без повторов адреса.
function sourcesOf(b: Block): Source[] {
  const seen = new Set<string>();
  const out: Source[] = [];
  for (const c of b.citations ?? []) {
    if (!c.url || seen.has(c.url)) continue;
    seen.add(c.url);
    out.push({ title: c.title || c.url, url: c.url });
  }
  return out;
}

function blocks(content: unknown): Block[] {
  if (typeof content === "string") return [{ type: "text", text: content }];
  return Array.isArray(content) ? (content as Block[]) : [];
}

function resultText(content: unknown): string {
  if (typeof content === "string") return content;
  return blocks(content)
    .filter((b) => b.type === "text")
    .map((b) => b.text ?? "")
    .join("\n");
}

// imagesOf — ссылки на картинки среди блоков.
function imagesOf(content: unknown): FeedImage[] {
  return blocks(content)
    .filter((b) => b.type === "image" && b.image)
    .map((b) => ({ id: b.image as string, name: b.name ?? "" }));
}

// feedItems строит ленту; diffs — дифы правок по id вызова.
export function feedItems(v: SessionView, diffs: Map<string, chat.ActionDiff> = new Map()): FeedItem[] {
  const shown = v.messages.filter((m) => !m.RevertedBy);
  const results = new Map<string, ToolResult>();
  for (const m of shown) {
    if (m.Role !== "user") continue;
    for (const b of blocks(m.Content)) {
      if (b.type === "tool_result" && b.tool_use_id) {
        const images = imagesOf(b.content);
        results.set(b.tool_use_id, { text: resultText(b.content), isError: !!b.is_error, ...(images.length > 0 && { images }) });
      }
    }
  }
  const found = new Map<string, Found>();
  for (const m of shown) {
    if (m.Role !== "assistant") continue;
    for (const b of blocks(m.Content)) {
      if (b.type === "web_search_tool_result" && b.tool_use_id) found.set(b.tool_use_id, foundOf(b.content));
    }
  }
  const cards = new Map<string, history.Pending>();
  for (const p of v.pending) {
    const id = (p.Payload as { tool_use_id?: string } | null)?.tool_use_id;
    if (id) cards.set(id, p);
  }
  const out: FeedItem[] = [];
  // Прогоны роя — по времени создания между сообщениями: карточка встаёт после
  // сообщения, предложившего прогон, и до ответа на него. Без времени — в конце.
  const events: { at: number; item: FeedItem; order: number }[] = (v.swarm.Runs ?? [])
    .map(run => ({ item: runItem(run), at: when(run.CreatedAt), order: run.ID }));
  for (const attempt of v.local ?? []) {
    if (attempt.Turn < 0 && !attempt.MessageID) {
      events.push({ at: when(attempt.CreatedAt), order: -attempt.SelectionID,
        item: { kind: "local", key: "choice-" + attempt.SelectionID, attempt } });
    }
  }
  events.sort((a, b) => a.at - b.at || a.order - b.order);
  let next = 0;
  const failures = new Map(v.turns.filter(t => t.State === "failed" && t.Reason).map(t => [t.Number, t.Reason]));
  for (const [index, m] of shown.entries()) {
    const at = when(m.CreatedAt);
    for (; next < events.length && events[next].at < at; next++) out.push(events[next].item);
    out.push(...messageItems(m, results, diffs, found));
    const attempt = m.Role === "user" && v.local?.find((a) =>
      a.Turn < 0 ? a.MessageID === m.ID : a.Turn === m.Turn);
    if (attempt) out.push({ kind: "local", key: "local-" + attempt.Turn, attempt });
    const reason = failures.get(m.Turn);
    if (reason && shown[index + 1]?.Turn !== m.Turn) out.push({ kind: "failure", key: `failure-${m.Turn}`, text: reason });
  }
  for (; next < events.length; next++) out.push(events[next].item);
  for (const p of v.partial) {
    const key = `partial-${p.Index}-${p.Kind}`;
    if (p.Kind === "text") out.push({ kind: "text", key, text: p.Text, streaming: true });
    else if (p.Kind === "thinking") out.push({ kind: "thinking", key, text: p.Text, streaming: true });
    else if (p.Kind === "tool_start" && p.ToolName === "web_search") out.push({ kind: "search", key, query: "", results: [], streaming: true });
    else if (p.Kind === "tool_start") out.push({ kind: "tool", key, id: p.ToolID, name: p.ToolName, input: {}, streaming: true });
  }
  // Карточка связывается с первым вызовом по идентификатору — сохранённым
  // сообщением или потоковым tool_start; повтор того же id не даёт второй
  // интерактивной карточки. Остальные pending ниже — несвязанные.
  const placed = new Set<number>();
  for (const it of out) {
    if (it.kind !== "tool" || !cards.has(it.id)) continue;
    const card = cards.get(it.id)!;
    if (placed.has(card.ID)) continue;
    it.card = card;
    placed.add(card.ID);
  }
  // Идентификатор сообщения появляется только при записи. Нумеруем тексты
  // от реплики пользователя, чтобы запись и вызовы инструментов не меняли ключ.
  let user = 0;
  let ordinal = 0;
  for (const item of out) {
    if (item.kind === "user") {
      user = item.message;
      ordinal = 0;
    } else if (item.kind === "text") {
      item.key = `reply-${v.session.ID}-${user}-${ordinal++}`;
    }
  }
  // Карточка без своего вызова в ленте (например, карточка прогона с кнопки).
  // Карточка запуска роя — сама карточка прогона.
  for (const p of v.pending) if (!placed.has(p.ID) && p.Kind !== "swarm") out.push({ kind: "card", key: `card-${p.ID}`, card: p });
  return out;
}

const runItem = (run: history.Run): FeedItem => ({ kind: "run", key: `run-${run.ID}`, run });

// when — время в мс; неизвестное (пустое, нулевое время Go) — бесконечность.
function when(t: string): number {
  const ms = t && !t.startsWith("0001-") ? Date.parse(t) : NaN;
  return Number.isNaN(ms) ? Infinity : ms;
}

function messageItems(
  m: history.Message,
  results: Map<string, ToolResult>,
  diffs: Map<string, chat.ActionDiff>,
  found: Map<string, Found>,
): FeedItem[] {
  const out: FeedItem[] = [];
  let prevText = false; // предыдущий блок сообщения — текст
  blocks(m.Content).forEach((b, i) => {
    const key = `${m.ID}-${i}`;
    if (m.Role === "user") {
      if (b.type === "text" && b.text) out.push({ kind: "user", key, message: m.ID, text: b.text });
      if (b.type === "image" && b.image) {
        const im = { id: b.image, name: b.name ?? "" };
        const last = out[out.length - 1];
        if (last?.kind === "user" && last.message === m.ID) last.images = [...(last.images ?? []), im];
        else out.push({ kind: "user", key, message: m.ID, text: "", images: [im] });
      }
      return;
    }
    if (b.type === "text" && !b.text) return; // пустой кусок склейку не рвёт
    if (b.type === "text" && b.text) {
      // Ответ со ссылками на источники приходит кусками: соседние текстовые
      // блоки — один текст, источники собираются со всех без повторов.
      const last = out[out.length - 1];
      const sources = sourcesOf(b);
      if (last?.kind === "text" && prevText) {
        last.text += b.text;
        const seen = new Set((last.sources ?? []).map((x) => x.url));
        const more = sources.filter((x) => !seen.has(x.url));
        if (more.length > 0) last.sources = [...(last.sources ?? []), ...more];
      } else out.push({ kind: "text", key, text: b.text, ...(sources.length > 0 && { sources }) });
      prevText = true;
      return;
    }
    prevText = false;
    if (b.type === "server_tool_use" && b.name === "web_search" && b.id) {
      const f = found.get(b.id);
      const query = String((b.input as { query?: unknown } | undefined)?.query ?? "");
      out.push({ kind: "search", key, query, results: f?.results ?? [], ...(f?.error && { error: f.error }) });
    } else if (b.type === "thinking") out.push({ kind: "thinking", key, text: b.thinking ?? "" });
    else if (b.type === "tool_use" && b.id) {
      out.push({
        kind: "tool",
        key,
        id: b.id,
        name: b.name ?? "",
        input: (b.input ?? {}) as Record<string, unknown>,
        result: results.get(b.id),
        diff: diffs.get(b.id),
      });
    }
  });
  return out;
}

// commandOutput разбирает результат terminal: «exit=N» и вывод.
export function commandOutput(r: ToolResult): { code: number | null; output: string } {
  const m = /^exit=(-?\d+)\n?/.exec(r.text);
  if (!m) return { code: null, output: r.text };
  return { code: Number(m[1]), output: r.text.slice(m[0].length) };
}

// editDiff — диф правки по входу edit_file, когда снимков нет.
export function editDiff(input: Record<string, unknown>): chat.FileDiff | null {
  const path = String(input.path ?? "");
  if (typeof input.old_string !== "string" || typeof input.new_string !== "string") return null;
  // Пустая строка — ни одной строки, а не одна пустая.
  const lines = (s: string) => (s === "" ? [] : s.split("\n"));
  const from = lines(input.old_string);
  const to = lines(input.new_string);
  const patch = [`--- a/${path}`, `+++ b/${path}`, "@@", ...from.map((l) => "-" + l), ...to.map((l) => "+" + l)].join("\n") + "\n";
  return { Path: path, Added: to.length, Removed: from.length, Binary: false, Large: false, Patch: patch };
}

// toolTarget — над чем работает вызов: путь, команда, шаблон.
export function toolTarget(name: string, input: Record<string, unknown>): string {
  for (const k of ["path", "command", "pattern", "task", "result", "url"]) {
    if (typeof input[k] === "string") return input[k] as string;
  }
  return name === "ask_user" ? "a question" : "";
}
