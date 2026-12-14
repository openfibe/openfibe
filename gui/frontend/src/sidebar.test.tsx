// desktop-app «Левая панель»: ширина из ui_state, прижатая к пределам окна, и её запись.
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { vi } from "vitest";
import { BackendContext } from "./api/backend";
import { App, WORKSPACE } from "./App";
import { SIDEBAR_WIDTH } from "./components/SidebarResizer";
import { fakeBackend } from "./test/fakeBackend";

const p = { Root: "/p", Name: "p" };

async function mount(width: unknown) {
  const ui: Record<string, unknown> = { [WORKSPACE]: { projects: [p], active: "/p" }, [SIDEBAR_WIDTH]: width };
  const backend = fakeBackend({
    app: { UIState: vi.fn(async (k: string) => ui[k] ?? null), RecentProjects: vi.fn().mockResolvedValue([]) },
  });
  render(
    <BackendContext.Provider value={backend}>
      <App />
    </BackendContext.Provider>,
  );
  const edge = await screen.findByRole("separator", { name: "Resize sidebar" });
  const aside = document.querySelector("aside.sidebar") as HTMLElement;
  return { backend, edge, aside };
}

const saved = (b: ReturnType<typeof fakeBackend>) =>
  (b.app.SetUIState as ReturnType<typeof vi.fn>).mock.calls.filter((c) => c[0] === SIDEBAR_WIDTH).map((c) => c[1]);

test("the saved width comes back after a restart", async () => {
  const { aside } = await mount(300);
  await waitFor(() => expect(aside.style.flexBasis).toBe("300px"));
});

test("a saved width wider than half the window is clamped", async () => {
  vi.spyOn(window, "innerWidth", "get").mockReturnValue(1000);
  const { aside } = await mount(900);
  await waitFor(() => expect(aside.style.flexBasis).toBe("500px"));
  vi.restoreAllMocks();
});

test("a changed width is saved, a drag only when released", async () => {
  vi.spyOn(window, "innerWidth", "get").mockReturnValue(1600);
  const { backend, edge, aside } = await mount(null);
  expect(aside.style.flexBasis).toBe("240px");
  fireEvent.keyDown(edge, { key: "ArrowRight" });
  await waitFor(() => expect(aside.style.flexBasis).toBe("256px"));
  expect(saved(backend)).toEqual([256]);
  fireEvent.pointerDown(edge, { clientX: 256, pointerId: 1, button: 0, buttons: 1 });
  fireEvent.pointerMove(edge, { clientX: 356, pointerId: 1, buttons: 1 });
  await waitFor(() => expect(aside.style.flexBasis).toBe("356px"));
  expect(saved(backend)).toEqual([256]);
  fireEvent.pointerUp(edge, { clientX: 356, pointerId: 1 });
  expect(saved(backend)).toEqual([256, 356]);
  vi.restoreAllMocks();
});

test("a saved width that is not a number opens the default width", async () => {
  vi.spyOn(window, "innerWidth", "get").mockReturnValue(1600);
  const { aside } = await mount("wide");
  await waitFor(() => expect(aside.style.flexBasis).toBe("240px"));
  vi.restoreAllMocks();
});

test("a click on the edge in a narrowed window keeps the saved width", async () => {
  let win = 1000;
  vi.spyOn(window, "innerWidth", "get").mockImplementation(() => win);
  const { backend, edge, aside } = await mount(580);
  await waitFor(() => expect(aside.style.flexBasis).toBe("500px"));
  fireEvent.pointerDown(edge, { clientX: 500, pointerId: 1, button: 0, buttons: 1 });
  fireEvent.pointerUp(edge, { clientX: 500, pointerId: 1, button: 0, buttons: 0 });
  win = 1600;
  act(() => {
    window.dispatchEvent(new Event("resize"));
  });
  await waitFor(() => expect(aside.style.flexBasis).toBe("580px"));
  expect(saved(backend)).toEqual([]);
  vi.restoreAllMocks();
});

test("an interrupted drag returns the panel to its width", async () => {
  vi.spyOn(window, "innerWidth", "get").mockReturnValue(1600);
  const { backend, edge, aside } = await mount(300);
  await waitFor(() => expect(aside.style.flexBasis).toBe("300px"));
  fireEvent.pointerDown(edge, { clientX: 300, pointerId: 1, button: 0, buttons: 1 });
  fireEvent.pointerMove(edge, { clientX: 400, pointerId: 1, buttons: 1 });
  await waitFor(() => expect(aside.style.flexBasis).toBe("400px"));
  fireEvent.pointerCancel(edge, { pointerId: 1 });
  await waitFor(() => expect(aside.style.flexBasis).toBe("300px"));
  expect(saved(backend)).toEqual([]);
  vi.restoreAllMocks();
});
