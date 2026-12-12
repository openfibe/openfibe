import { act, render, screen, waitFor } from "@testing-library/react";
import { vi } from "vitest";
import { BackendContext } from "./api/backend";
import { fakeBackend } from "./test/fakeBackend";
import { FONT_SIZE, parseFontSize, parseOn, parseSendKey, parseText, savePref, usePref } from "./prefs";

function Show() {
  return <p>{usePref(FONT_SIZE, parseFontSize)}</p>;
}

test("a saved preference reaches readers at once", async () => {
  const backend = fakeBackend({ app: { UIState: vi.fn().mockResolvedValue(16), SetUIState: vi.fn().mockResolvedValue(undefined) } });
  render(
    <BackendContext.Provider value={backend}>
      <Show />
    </BackendContext.Provider>,
  );
  await screen.findByText("16");
  await act(() => savePref(backend, FONT_SIZE, 18));
  expect(screen.getByText("18")).toBeTruthy();
  expect(backend.app.SetUIState).toHaveBeenCalledWith(FONT_SIZE, 18);
  await act(() => savePref(backend, "other", 12));
  expect(screen.getByText("18")).toBeTruthy();
});

test("a save before the first read wins over the stored value", async () => {
  let resolve: (v: unknown) => void = () => {};
  const backend = fakeBackend({ app: { UIState: vi.fn(() => new Promise((r) => (resolve = r))), SetUIState: vi.fn().mockResolvedValue(undefined) } });
  render(
    <BackendContext.Provider value={backend}>
      <Show />
    </BackendContext.Provider>,
  );
  expect(screen.getByText("14")).toBeTruthy();
  await act(() => savePref(backend, FONT_SIZE, 19));
  await act(async () => resolve(12));
  await waitFor(() => expect(screen.getByText("19")).toBeTruthy());
});

test("parsers fall back to defaults", () => {
  expect([parseFontSize(10), parseFontSize(21), parseFontSize(15.5), parseFontSize("16"), parseFontSize(11), parseFontSize(20)]).toEqual([14, 14, 14, 14, 11, 20]);
  expect([parseSendKey("mod-enter"), parseSendKey("x"), parseSendKey(null)]).toEqual(["mod-enter", "enter", "enter"]);
  expect([parseOn(false), parseOn(null), parseOn(true)]).toEqual([false, true, true]);
  expect([parseText("vim"), parseText(3)]).toEqual(["vim", ""]);
});
