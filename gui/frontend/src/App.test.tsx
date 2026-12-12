import { render, screen } from "@testing-library/react";
import { App } from "./App";

test("renders the window", () => {
  render(<App />);
  expect(screen.getByRole("main").textContent).toContain("OpenFibe");
});
