import { render, screen, fireEvent, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { BackendContext } from "../api/backend";
import { fakeBackend } from "../test/fakeBackend";
import { LocalCard } from "./LocalCard";

test("applying references only the reviewed patch, failure needs manual handoff", async () => {
  const SendRouted = vi.fn().mockResolvedValue(undefined);
  const ApplyLocal = vi.fn().mockResolvedValue({});
  const ProposeSwarm = vi.fn().mockResolvedValue({});
  const backend = fakeBackend({ chat: { ApplyLocal, ProposeSwarm, SendRouted } });
  const tree = (State: string) => (
    <BackendContext.Provider value={backend}>
      <LocalCard id="s" attempt={{State, Turn: 2, Checksum: "sum", Task:"title", Patch:"css", Profile:"lab"} as never} />
    </BackendContext.Provider>
  );
  const ui = render(tree("ready"));
  expect(screen.getByText(/no independent review/)).toBeTruthy();
  fireEvent.click(screen.getByText("Apply to chat copy"));
  await waitFor(() => expect(ApplyLocal).toHaveBeenCalledWith("s", 2, "sum"));
  ui.rerender(tree("stale"));
  expect(screen.queryByText("Apply to chat copy")).toBeNull();
  fireEvent.click(screen.getByText("Run local task again"));
  await waitFor(() => expect(SendRouted).toHaveBeenCalledWith("s", "local", "title", []));
  ui.rerender(tree("failed"));
  expect(screen.queryByText("Apply to chat copy")).toBeNull();
  expect(ProposeSwarm).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText("Propose full swarm"));
  await waitFor(() => expect(ProposeSwarm).toHaveBeenCalledWith("s", "title"));
});

test.each(["failed","cancelled","interrupted"])("undelivered Auto shows chat status for %s", State => {
  render(<BackendContext.Provider value={fakeBackend()}>
    <LocalCard id="s" attempt={{State, Turn:-1, ChatFallback:true, Route:"auto", Task:"why?", Error:"not delivered"} as never} />
  </BackendContext.Provider>);
  expect(screen.getByText(/auto → Chat/)).toBeTruthy();
  expect(screen.queryByText("Propose full swarm")).toBeNull();
  expect(screen.queryByText("Run local task again")).toBeNull();
  expect(screen.getByText("not delivered")).toBeTruthy();
});
