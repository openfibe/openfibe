import { render, screen } from "@testing-library/react";
import { BackendContext } from "../api/backend";
import { workingAgents } from "./AgentsPanel";
import { fakeBackend } from "../test/fakeBackend";
import { runView } from "../test/runs";
import { AgentsPanel } from "./AgentsPanel";

// swarm-unknown-toolchain 4.2: проба набора — идущая работа, как и прогон.
test("a run that tries its toolchain is shown open, like a running one, and counts as working", () => {
  const v = runView("trying", [], []);
  render(
    <BackendContext.Provider value={fakeBackend()}>
      <AgentsPanel view={v} />
    </BackendContext.Provider>,
  );
  const sec = screen.getByRole("region", { name: "Swarm run 4" });
  expect(sec.textContent).toContain("Swarm run #4");
  expect(sec.textContent).toContain("trying the toolchain");
  expect(workingAgents(v)).toBe(1);
  expect(workingAgents(runView("proposed", [], []))).toBe(0);
});
