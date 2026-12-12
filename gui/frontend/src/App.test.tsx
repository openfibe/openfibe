import { render, screen, waitFor } from "@testing-library/react";
import { vi } from "vitest";
import { BackendContext } from "./api/backend";
import { App, WORKSPACE } from "./App";
import { fakeBackend } from "./test/fakeBackend";

const envReport = { Items: [], PATH: { Path: "", FromShell: true, Reason: "" } };

test("first start without projects shows the environment", async () => {
  const backend = fakeBackend({
    app: { UIState: vi.fn().mockResolvedValue(null), CheckEnv: vi.fn().mockResolvedValue(envReport), RecentProjects: vi.fn().mockResolvedValue([]) },
  });
  render(
    <BackendContext.Provider value={backend}>
      <App />
    </BackendContext.Provider>,
  );
  expect(await screen.findByRole("region", { name: "Environment" })).toBeTruthy();
});

test("open projects come back after a restart", async () => {
  const ws = { projects: [{ Root: "/a", Name: "a" }, { Root: "/b", Name: "b" }], active: "/b" };
  const uiState = vi.fn().mockResolvedValue(ws);
  const backend = fakeBackend({ app: { UIState: uiState, RecentProjects: vi.fn().mockResolvedValue([]) } });
  render(
    <BackendContext.Provider value={backend}>
      <App />
    </BackendContext.Provider>,
  );
  await waitFor(() => expect(screen.getByRole("button", { name: "b" }).getAttribute("aria-pressed")).toBe("true"));
  expect(uiState).toHaveBeenCalledWith(WORKSPACE);
  expect(screen.queryByRole("region", { name: "Environment" })).toBeNull();
});
