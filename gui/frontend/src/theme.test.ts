import { applyTheme, parseTheme } from "./theme";

// Подделка системной темы: change — смена в системе.
function system(dark: boolean) {
  const listeners = new Set<() => void>();
  const mql = {
    matches: dark,
    addEventListener: (_: string, fn: () => void) => listeners.add(fn),
    removeEventListener: (_: string, fn: () => void) => listeners.delete(fn),
  };
  window.matchMedia = (() => mql) as unknown as typeof window.matchMedia;
  return {
    set(next: boolean) {
      mql.matches = next;
      listeners.forEach((fn) => fn());
    },
    listeners,
  };
}

// desktop-app «Смена системной темы»: без перезапуска.
test("by default the window follows the system theme as it changes", () => {
  const sys = system(false);
  const root = document.createElement("html");
  const off = applyTheme("system", root);
  expect(root.dataset.theme).toBe("light");
  sys.set(true);
  expect(root.dataset.theme).toBe("dark");
  sys.set(false);
  expect(root.dataset.theme).toBe("light");
  off();
  expect(sys.listeners.size).toBe(0);
});

test("a chosen theme ignores the system", () => {
  const sys = system(true);
  const root = document.createElement("html");
  applyTheme("light", root);
  sys.set(true);
  expect(root.dataset.theme).toBe("light");
  expect(sys.listeners.size).toBe(0);
  applyTheme("dark", root);
  expect(root.dataset.theme).toBe("dark");
});

test("an unknown saved value means the system theme", () => {
  expect(parseTheme(null)).toBe("system");
  expect(parseTheme("purple")).toBe("system");
  expect(parseTheme("dark")).toBe("dark");
  expect(parseTheme("light")).toBe("light");
});
