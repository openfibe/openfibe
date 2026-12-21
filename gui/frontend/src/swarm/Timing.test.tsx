import { render } from "@testing-library/react";
import { expect, test } from "vitest";
import { Timing } from "./Timing";

test("slot source, live gate, reply age and older reports", () => {
  const v = { started_at: new Date(0).toISOString(), elapsed_ms: 0, limit: 1, busy: 1, waiting: 2,
    source: "fallback", model: "m", actors: [{role:"candidate", index:3, last_response_ms:0,
      active:[{phase:"gate",start_ms:1000}]}]};
  const ui = render(<Timing value={v as never} now={241000} />);
  expect(ui.container.textContent).toContain("1/1 slots · 2 waiting");
  expect(ui.container.textContent).toContain("checking result 240s");
  expect(ui.container.textContent).toContain("last reply 241s");
  expect(ui.getByRole("status")).toBeTruthy();
  ui.rerender(<Timing value={{...v,source:"model"} as never} now={242000} />);
  expect(ui.queryByRole("status")).toBeNull();
  expect(ui.container.textContent).toContain("241s");
  ui.rerender(<Timing value={{...v, actors: [{role:"candidate", total_ms:{gate:1000}, outcomes:{gate:"timeout"}}]} as never} />);
  expect(ui.container.textContent).toContain("checking result 1s (timeout)");
  ui.rerender(<Timing />);
  expect(ui.container.textContent).toBe("");
});
