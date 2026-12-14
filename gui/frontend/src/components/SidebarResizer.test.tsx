// desktop-app «Левая панель»: край тянется мышью и клавишами, двойной щелчок — сброс.
import { fireEvent, render, screen } from "@testing-library/react";
import { vi } from "vitest";
import { SIDEBAR_DEFAULT, SidebarResizer, clampWidth } from "./SidebarResizer";

function mount(width = 240, max = 600) {
  const onChange = vi.fn();
  const onCancel = vi.fn();
  render(<SidebarResizer width={width} max={max} onChange={onChange} onCancel={onCancel} />);
  return { onChange, onCancel, edge: screen.getByRole("separator", { name: "Resize sidebar" }) };
}

test("dragging the edge follows the pointer and commits on release", () => {
  const { onChange, edge } = mount();
  fireEvent.pointerDown(edge, { clientX: 240, pointerId: 1, button: 0, buttons: 1 });
  fireEvent.pointerMove(edge, { clientX: 300, pointerId: 1, buttons: 1 });
  expect(onChange).toHaveBeenLastCalledWith(300, false);
  fireEvent.pointerUp(edge, { clientX: 320, pointerId: 1 });
  expect(onChange).toHaveBeenLastCalledWith(320, true);
  onChange.mockClear();
  fireEvent.pointerMove(edge, { clientX: 400, pointerId: 1, buttons: 1 });
  expect(onChange).not.toHaveBeenCalled();
});

test("dragging stops at the limits", () => {
  const { onChange, edge } = mount(240, 500);
  fireEvent.pointerDown(edge, { clientX: 240, pointerId: 1, button: 0, buttons: 1 });
  fireEvent.pointerMove(edge, { clientX: 900, pointerId: 1, buttons: 1 });
  expect(onChange).toHaveBeenLastCalledWith(500, false);
  fireEvent.pointerMove(edge, { clientX: 10, pointerId: 1, buttons: 1 });
  expect(onChange).toHaveBeenLastCalledWith(180, false);
});

test("arrows move by 16, Home and End go to the limits", () => {
  const { onChange, edge } = mount(240, 500);
  expect(edge.getAttribute("aria-valuenow")).toBe("240");
  expect(edge.getAttribute("aria-valuemin")).toBe("180");
  expect(edge.getAttribute("aria-valuemax")).toBe("500");
  fireEvent.keyDown(edge, { key: "ArrowRight" });
  expect(onChange).toHaveBeenLastCalledWith(256, true);
  fireEvent.keyDown(edge, { key: "ArrowLeft" });
  expect(onChange).toHaveBeenLastCalledWith(224, true);
  fireEvent.keyDown(edge, { key: "Home" });
  expect(onChange).toHaveBeenLastCalledWith(180, true);
  fireEvent.keyDown(edge, { key: "End" });
  expect(onChange).toHaveBeenLastCalledWith(500, true);
});

test("a double click brings back the default width", () => {
  const { onChange, edge } = mount(400);
  fireEvent.doubleClick(edge);
  expect(onChange).toHaveBeenLastCalledWith(SIDEBAR_DEFAULT, true);
  expect(SIDEBAR_DEFAULT).toBe(240);
});

test("width is clamped to 180..600 and half the window", () => {
  expect(clampWidth(100, 1600)).toBe(180);
  expect(clampWidth(900, 1600)).toBe(600);
  expect(clampWidth(500, 800)).toBe(400);
  expect(clampWidth(300, 200)).toBe(180);
  expect(clampWidth(Number.NaN, 1600)).toBe(240);
});

test("in a narrow window the reset stops at half the window", () => {
  const { onChange, edge } = mount(400, 200);
  fireEvent.doubleClick(edge);
  expect(onChange).toHaveBeenLastCalledWith(200, true);
});

test("a click without moving changes and saves nothing", () => {
  const { onChange, onCancel, edge } = mount(500);
  fireEvent.pointerDown(edge, { clientX: 500, pointerId: 1, button: 0, buttons: 1 });
  fireEvent.pointerUp(edge, { clientX: 500, pointerId: 1, button: 0, buttons: 0 });
  expect(onChange).not.toHaveBeenCalled();
  expect(onCancel).toHaveBeenCalledTimes(1);
});

test("a double click saves once", () => {
  const { onChange, edge } = mount(400);
  for (let i = 0; i < 2; i++) {
    fireEvent.pointerDown(edge, { clientX: 400, pointerId: 1, button: 0, buttons: 1 });
    fireEvent.pointerUp(edge, { clientX: 400, pointerId: 1, button: 0, buttons: 0 });
  }
  fireEvent.doubleClick(edge);
  expect(onChange.mock.calls.filter((c) => c[1] === true)).toEqual([[240, true]]);
});

test.each([
  ["the system cancels the pointer", (edge: HTMLElement) => fireEvent.pointerCancel(edge, { pointerId: 1 })],
  ["the edge loses the pointer capture", (edge: HTMLElement) => fireEvent.lostPointerCapture(edge, { pointerId: 1 })],
  ["the pointer moves with no button pressed", (edge: HTMLElement) => fireEvent.pointerMove(edge, { clientX: 380, pointerId: 1, buttons: 0 })],
])("an interrupted drag ends without saving when %s", (_, interrupt) => {
  const { onChange, onCancel, edge } = mount(240);
  fireEvent.pointerDown(edge, { clientX: 240, pointerId: 1, button: 0, buttons: 1 });
  fireEvent.pointerMove(edge, { clientX: 300, pointerId: 1, buttons: 1 });
  interrupt(edge);
  expect(onCancel).toHaveBeenCalledTimes(1);
  onChange.mockClear();
  fireEvent.pointerMove(edge, { clientX: 400, pointerId: 1, buttons: 1 });
  fireEvent.pointerUp(edge, { clientX: 400, pointerId: 1, buttons: 0 });
  expect(onChange).not.toHaveBeenCalled();
});

test("a jitter under 3 px is still a click, 3 px is a drag", () => {
  const { onChange, onCancel, edge } = mount(240);
  fireEvent.pointerDown(edge, { clientX: 240, pointerId: 1, button: 0, buttons: 1 });
  fireEvent.pointerMove(edge, { clientX: 242, pointerId: 1, buttons: 1 });
  fireEvent.pointerMove(edge, { clientX: 238, pointerId: 1, buttons: 1 });
  fireEvent.pointerUp(edge, { clientX: 242, pointerId: 1, button: 0, buttons: 0 });
  expect(onChange).not.toHaveBeenCalled();
  expect(onCancel).toHaveBeenCalledTimes(1);
  fireEvent.pointerDown(edge, { clientX: 240, pointerId: 1, button: 0, buttons: 1 });
  fireEvent.pointerMove(edge, { clientX: 243, pointerId: 1, buttons: 1 });
  expect(onChange).toHaveBeenLastCalledWith(243, false);
  fireEvent.pointerUp(edge, { clientX: 243, pointerId: 1, button: 0, buttons: 0 });
  expect(onChange).toHaveBeenLastCalledWith(243, true);
});

test("a release 3 px away without a move is a drag", () => {
  const { onChange, edge } = mount(240);
  fireEvent.pointerDown(edge, { clientX: 240, pointerId: 1, button: 0, buttons: 1 });
  fireEvent.pointerUp(edge, { clientX: 237, pointerId: 1, button: 0, buttons: 0 });
  expect(onChange).toHaveBeenLastCalledWith(237, true);
});
