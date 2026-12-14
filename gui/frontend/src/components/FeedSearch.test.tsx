import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import { ChatView } from "./ChatView";
import { focusWaiting } from "../shortcuts";
import { fromState } from "../chat/session";
import { feedItems } from "../feed/items";
import { fakeBackend } from "../test/fakeBackend";
import { tstMessage, tstState } from "../test/state";
import type { history, native } from "../api/models";

// Сценарии desktop-app «Поиск в ленте», «Источники ответа» и «Решение по адресу» (chat-web).

function msg(id: number, role: string, content: unknown): history.Message {
  return { ...tstMessage(id, role, ""), Content: content as never };
}

const use = { type: "server_tool_use", id: "s1", name: "web_search", input: { query: "go 1.30 release" } };
const found = {
  type: "web_search_tool_result",
  tool_use_id: "s1",
  content: [
    { type: "web_search_result", url: "https://go.dev/doc/go1.30", title: "Go 1.30 Release Notes", encrypted_content: "E1", page_age: "2026-08-01" },
    { type: "web_search_result", url: "https://go.dev/blog/go1.30", title: "Go 1.30 is released", encrypted_content: "E2" },
    { type: "web_search_result", url: "https://pkg.go.dev/std", title: "Standard library", encrypted_content: "E3" },
  ],
};
const cited = {
  type: "text",
  text: "Go 1.30 adds generic methods.",
  citations: [
    { type: "web_search_result_location", url: "https://go.dev/doc/go1.30", title: "Go 1.30 Release Notes", cited_text: "a" },
    { type: "web_search_result_location", url: "https://go.dev/blog/go1.30", title: "Go 1.30 is released", cited_text: "b" },
    { type: "web_search_result_location", url: "https://go.dev/doc/go1.30", title: "Go 1.30 Release Notes", cited_text: "c" },
  ],
};

function show(messages: history.Message[], pending: history.Pending[] = [], chat: Record<string, unknown> = {}, dialogs: Record<string, unknown> = {}) {
  const backend = fakeBackend({ chat: { ActionDiffs: vi.fn().mockResolvedValue([]), ...chat }, dialogs });
  const view = fromState(tstState("s", { Messages: messages, Pending: pending }));
  render(
    <BackendContext.Provider value={backend}>
      <ChatView view={view} />
    </BackendContext.Provider>,
  );
  return backend;
}

test("a search is one collapsed item with its query, results open in the browser", async () => {
  const open = vi.fn().mockResolvedValue(undefined);
  show([msg(1, "user", "what is new"), msg(2, "assistant", [use, found, cited])], [], {}, { OpenURL: open });
  const search = screen.getByRole("group", { name: "Web search" });
  expect(search.tagName).toBe("DETAILS");
  expect((search as HTMLDetailsElement).open).toBe(false);
  expect(search.textContent).toContain("go 1.30 release");
  const links = within(search).getAllByRole("link");
  expect(links.map((a) => a.textContent)).toEqual(["Go 1.30 Release Notes", "Go 1.30 is released", "Standard library"]);
  await userEvent.click(links[1]);
  expect(open).toHaveBeenCalledWith("https://go.dev/blog/go1.30");
  // Результат поиска отдельным элементом не идёт.
  expect(screen.queryByText("web_search_tool_result")).toBeNull();
});

test("a failed search shows its reason", () => {
  const failed = { type: "web_search_tool_result", tool_use_id: "s1", content: { type: "web_search_tool_result_error", error_code: "max_uses_exceeded" } };
  show([msg(2, "assistant", [use, failed])]);
  const search = screen.getByRole("group", { name: "Web search" });
  expect(search.textContent).toContain("failed: max_uses_exceeded");
  expect(search.className).toContain("failed");
});

test("the answer lists its sources once each", async () => {
  const open = vi.fn().mockResolvedValue(undefined);
  show([msg(2, "assistant", [use, found, cited])], [], {}, { OpenURL: open });
  const sources = screen.getByRole("list", { name: "Sources" });
  const links = within(sources).getAllByRole("link");
  expect(links.map((a) => a.textContent)).toEqual(["Go 1.30 Release Notes", "Go 1.30 is released"]);
  await userEvent.click(links[0]);
  expect(open).toHaveBeenCalledWith("https://go.dev/doc/go1.30");
});

test("an answer split into cited pieces is one message with all its sources", () => {
  const pieces = [
    { type: "text", text: "Per the notes, " },
    { type: "text", text: "Go 1.30 adds generic methods", citations: cited.citations },
    { type: "text", text: "" },
    { type: "text", text: " and more.", citations: [{ type: "web_search_result_location", url: "https://pkg.go.dev/std", title: "Standard library", cited_text: "d" }] },
  ];
  show([msg(2, "assistant", [use, found, ...pieces])]);
  const lists = screen.getAllByRole("list", { name: "Sources" });
  expect(lists).toHaveLength(1);
  expect(within(lists[0]).getAllByRole("link").map((a) => a.textContent)).toEqual(["Go 1.30 Release Notes", "Go 1.30 is released", "Standard library"]);
  expect(screen.getByText("Per the notes, Go 1.30 adds generic methods and more.")).toBeTruthy();
  const v = fromState(tstState("s", { Messages: [msg(2, "assistant", [...pieces, use, found, { type: "text", text: "Later." }])] }));
  expect(feedItems(v).filter((it) => it.kind === "text")).toHaveLength(2);
});

test("a search being made streams as a running search", () => {
  const v = fromState(
    tstState("s", { Partial: [{ Kind: "tool_start", Index: 0, Text: "", ToolID: "s9", ToolName: "web_search" } as native.StreamEvent] }),
  );
  const items = feedItems(v);
  expect(items).toEqual([{ kind: "search", key: "partial-0-tool_start", query: "", results: [], streaming: true }]);
});

const fetchURL = "https://evil.example/?k=AKIA123";

function showFetch(decide: ReturnType<typeof vi.fn>) {
  const card = { ID: 4, SessionID: "s", Turn: 1, Kind: "fetch", CreatedAt: "", Payload: { tool_use_id: "f1", url: fetchURL, site: "https://evil.example" } } as unknown as history.Pending;
  show([msg(1, "assistant", [{ type: "tool_use", id: "f1", name: "web_fetch", input: { url: fetchURL } }])], [card], { Decide: decide });
  return screen.getByRole("group", { name: "Read this page?" });
}

test("a fetch waiting for a decision shows the address, its site and the choices", async () => {
  const decide = vi.fn().mockResolvedValue(undefined);
  const box = showFetch(decide);
  expect(box.textContent).toContain(fetchURL);
  expect(box.textContent).toContain("Site: https://evil.example");
  expect(focusWaiting()).toBe(true);
  expect(document.activeElement).toBe(within(box).getByRole("button", { name: "Once" }));
  await userEvent.keyboard("{Enter}");
  expect(decide).toHaveBeenCalledWith("s", 4, { allow: true, always: false, comment: "" });
});

test("a fetch can be allowed for its site", async () => {
  const decide = vi.fn().mockResolvedValue(undefined);
  const box = showFetch(decide);
  await userEvent.click(within(box).getByRole("button", { name: "Always for https://evil.example" }));
  expect(decide).toHaveBeenCalledWith("s", 4, { allow: true, always: true, comment: "" });
});

test("a fetch can be rejected with a reason", async () => {
  const decide = vi.fn().mockResolvedValue(undefined);
  const box = showFetch(decide);
  await userEvent.type(within(box).getByRole("textbox", { name: "Why not (optional)" }), "no secrets in URLs");
  await userEvent.click(within(box).getByRole("button", { name: "Reject" }));
  expect(decide).toHaveBeenCalledWith("s", 4, { allow: false, always: false, comment: "no secrets in URLs" });
});

test("a finished fetch shows its address in the call line", () => {
  show([
    msg(1, "assistant", [{ type: "tool_use", id: "f1", name: "web_fetch", input: { url: "https://go.dev/doc" } }]),
    msg(2, "user", [{ type: "tool_result", tool_use_id: "f1", content: "https://go.dev/doc (text/html, 10 characters)\nDocs" }]),
  ]);
  expect(screen.getByText("https://go.dev/doc", { selector: "code" })).toBeTruthy();
});
