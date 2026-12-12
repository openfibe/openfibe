import { focusWaiting, shortcut } from "./shortcuts";

const key = (k: string, mods: Partial<{ meta: boolean; ctrl: boolean; shift: boolean; alt: boolean }> = {}) => ({
  key: k,
  metaKey: !!mods.meta,
  ctrlKey: !!mods.ctrl,
  shiftKey: !!mods.shift,
  altKey: !!mods.alt,
});

test("command on macOS and control elsewhere", () => {
  expect(shortcut(key("t", { meta: true }), true)).toEqual({ kind: "new" });
  expect(shortcut(key("t", { ctrl: true }), true)).toBeNull();
  expect(shortcut(key("t", { ctrl: true }), false)).toEqual({ kind: "new" });
  expect(shortcut(key("t", { meta: true }), false)).toBeNull();
  expect(shortcut(key("T", { meta: true }), true)).toEqual({ kind: "new" });
});

test("every window shortcut", () => {
  const m = (k: string, shift = false) => shortcut(key(k, { meta: true, shift }), true);
  expect(m("w")).toEqual({ kind: "close" });
  expect(m(".")).toEqual({ kind: "stop" });
  expect(m("j")).toEqual({ kind: "waiting" });
  expect(m("p")).toEqual({ kind: "quickOpen" });
  expect(m("1")).toEqual({ kind: "tab", index: 0 });
  expect(m("8")).toEqual({ kind: "tab", index: 7 });
  expect(m("9")).toEqual({ kind: "tab", index: -1 });
  expect(m("]", true)).toEqual({ kind: "next" });
  expect(m("}", true)).toEqual({ kind: "next" });
  expect(m("[", true)).toEqual({ kind: "prev" });
  expect(m("{", true)).toEqual({ kind: "prev" });
  expect(m("t", true)).toBeNull();
  expect(m("0")).toBeNull();
  expect(m("x")).toBeNull();
  expect(shortcut(key("Tab", { ctrl: true }), true)).toEqual({ kind: "next" });
  expect(shortcut(key("Tab", { ctrl: true, shift: true }), false)).toEqual({ kind: "prev" });
  expect(shortcut(key("Tab", { ctrl: true, meta: true }), true)).toBeNull();
  expect(shortcut(key("t", { meta: true, alt: true }), true)).toBeNull();
  expect(shortcut(key("Enter"), true)).toBeNull();
});

test("the waiting card gets the focus", () => {
  document.body.innerHTML = `<div><button>other</button></div>
    <div data-waiting><button disabled>busy</button><button>Allow</button></div>
    <div data-waiting><button>second</button></div>`;
  expect(focusWaiting()).toBe(true);
  expect(document.activeElement?.textContent).toBe("Allow");
  document.body.innerHTML = "<button>nothing waits</button>";
  expect(focusWaiting()).toBe(false);
});
