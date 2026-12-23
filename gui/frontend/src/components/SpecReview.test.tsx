import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import { fromState } from "../chat/session";
import { fakeBackend } from "../test/fakeBackend";
import { tstState } from "../test/state";
import { SpecReview } from "./SpecReview";

test("reviews a pending carry request only after explicit transmission consent", async () => {
  const user = userEvent.setup();
  const send = vi.fn();
  const plan = vi.fn().mockResolvedValue({ Branch: "chat", Head: "abc", Diff: "+revision", Token: "shown" });
  const status = {
    State: "consent", Change: "A", Branch: "dev", Method: "follow", Spent: 1, Limit: 4, Reserved: 0,
    Pending: { Change: "A", Profile: "repair", Limit: 12 },
    Attempts: [
      { Snapshot: "old", Calls: [{ Profile: "review-1", State: "unknown" }] },
      { Snapshot: "fresh", Branch: "dev", BranchSHA: "abc", Head: "abc", Files: ["api.go"],
        Calls: [{ Profile: "first", Model: "model-1" }, { Profile: "second", Model: "model-2" }] },
    ],
  };
  const b = fakeBackend({ chat: { SpecStatus: async () => status, ReviewSpec: send, CommitPlan: plan } });
  render(<BackendContext.Provider value={b}><SpecReview view={fromState(tstState("s"))}/></BackendContext.Provider>);
  await user.click(await screen.findByText(/Spec review · A/));
  expect(screen.getByText(/Carry to end pending/)).toBeTruthy();
  expect(screen.getByText(/unknown/)).toBeTruthy();
  expect(screen.getByText("api.go")).toBeTruthy();
  expect(screen.getByText(/model-1/)).toBeTruthy();
  expect(screen.getByText(/model-2/)).toBeTruthy();
  await user.click(screen.getByText("Preview plan commit"));
  expect(await screen.findByText("+revision")).toBeTruthy();
  await user.click(screen.getByText("Discard preview"));
  expect(plan).toHaveBeenCalledTimes(1);
  expect(send).not.toHaveBeenCalled();
  await user.click(screen.getByText(/Send shown files/));
  expect(send).toHaveBeenCalledWith("s", "fresh");
});
