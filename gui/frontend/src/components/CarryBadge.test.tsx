import { render } from "@testing-library/react";
import { expect, test } from "vitest";
import { CarryBadge } from "./CarryBadge";

test("carry progress follows the session and clears when disabled", () => {
  const badge = (State: string, waiting = false) =>
    <CarryBadge progress={{ State, Closed: 2, Total: 7 }} waiting={waiting} />;
  const { container, rerender } = render(badge("active"));
  expect(container.textContent).toBe("Auto 2/7");
  rerender(badge("active", true));
  expect(container.textContent).toBe("Needs attention 2/7");
  rerender(badge("paused"));
  expect(container.textContent).toBe("Paused 2/7");
  rerender(badge("done"));
  expect(container.textContent).toBe("Done 2/7");
  rerender(badge("paused", true));
  expect(container.textContent).toBe("Needs attention 2/7");
  rerender(<CarryBadge progress={{ State: "active", Closed: 8, Total: 3 }} />);
  expect(container.textContent).toBe("Unknown");
  rerender(badge("attention"));
  expect(container.textContent).toBe("Unknown");
  rerender(<CarryBadge progress={{ State: "active", Closed: 2, Total: 7, NeedsDecision: true }} />);
  expect(container.textContent).toBe("Needs attention 2/7");
  rerender(badge(""));
  expect(container.textContent).toBe("");
});
