import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import { fakeBackend } from "../test/fakeBackend";
import { RightPanel } from "./RightPanel";

test("panel dimensions commit on release, survive remount and ignore cancelled drags", async () => {
  const prefs = new Map<string, number>();
  const save = vi.fn(async (key, value) => { prefs.set(key, value); });
  const backend = fakeBackend({ app: { UIState: async (key: string) => prefs.get(key), SetUIState: save } });
  const show = () => render(
    <BackendContext.Provider value={backend}>
      <RightPanel preview agents={<aside className="agents" />}><section /></RightPanel>
    </BackendContext.Provider>,
  );
  const edge = (name: string) => screen.getByRole("separator", { name });
  const ui = show();
  const width = edge("Resize right panel");
  const height = edge("Resize preview");
  const start = { pointerId: 1, button: 0, buttons: 1, clientX: 600, clientY: 300 };
  await act(async () => {});
  fireEvent.pointerDown(width, start);
  fireEvent.pointerMove(width, { ...start, clientX: 540 });
  expect(width.getAttribute("aria-valuenow")).toBe("420");
  fireEvent.pointerCancel(width, start);
  expect(width.getAttribute("aria-valuenow")).toBe("360");
  fireEvent.pointerDown(width, start);
  fireEvent.pointerUp(width, { ...start, clientX: 540 });
  fireEvent.pointerDown(height, start);
  fireEvent.pointerMove(height, { ...start, clientY: 330 });
  expect(save).toHaveBeenCalledTimes(1);
  fireEvent.pointerUp(height, { ...start, clientY: 330 });
  expect(save.mock.calls).toEqual([["right_panel_width", 420], ["preview_height", 415]]);
  ui.unmount();
  show();
  await waitFor(() => {
    expect(edge("Resize right panel").getAttribute("aria-valuenow")).toBe("420");
    expect(edge("Resize preview").getAttribute("aria-valuenow")).toBe("415");
  });
  fireEvent.keyDown(edge("Resize preview"), { key: "End" });
  expect(prefs.get("preview_height")).toBe(440);
  fireEvent.doubleClick(edge("Resize right panel"));
  expect(prefs.get("right_panel_width")).toBe(360);
  await act(async () => {});
});

test("a single pane needs only a width handle", () => {
  render(<BackendContext.Provider value={fakeBackend()}>
    <RightPanel preview agents={null}><section /></RightPanel>
  </BackendContext.Provider>);
  expect(screen.queryByRole("separator", { name: "Resize preview" })).toBeNull();
});
