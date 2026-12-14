// desktop-app «Левая панель»: край тянется мышью и клавишами, двойной щелчок — сброс.
import { fireEvent, render, screen } from "@testing-library/react";
import { vi } from "vitest";
import { SIDEBAR_DEFAULT, SidebarResizer, clampWidth } from "./SidebarResizer";

function mount(width = 240, max = 600) {
  const onChange = vi.fn();
  render(<SidebarResizer width={width} max={max} onChange={onChange} />);
  return { onChange, edge: screen.getByRole("separator", { name: "Resize sidebar" }) };
}

test("dragging the edge follows the pointer and commits on release", () => {
  const { onChange, edge } = mount();
  fireEvent.pointerDown(edge, { clientX: 240, pointerId: 1, button: 0 });
  fireEvent.pointerMove(edge, { clientX: 300, pointerId: 1 });
  expect(onChange).toHaveBeenLastCalledWith(300, false);
  fireEvent.pointerUp(edge, { clientX: 320, pointerId: 1 });
  expect(onChange).toHaveBeenLastCalledWith(320, true);
  onChange.mockClear();
  fireEvent.pointerMove(edge, { clientX: 400, pointerId: 1 });
  expect(onChange).not.toHaveBeenCalled();
});

test("dragging stops at the limits", () => {
  const { onChange, edge } = mount(240, 500);
  fireEvent.pointerDown(edge, { clientX: 240, pointerId: 1, button: 0 });
  fireEvent.pointerMove(edge, { clientX: 900, pointerId: 1 });
  expect(onChange).toHaveBeenLastCalledWith(500, false);
  fireEvent.pointerMove(edge, { clientX: 10, pointerId: 1 });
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
