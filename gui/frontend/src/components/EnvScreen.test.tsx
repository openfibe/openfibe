import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import { EnvScreen } from "./EnvScreen";
import { fakeBackend } from "../test/fakeBackend";
import type { app } from "../api/models";

function report(profilesOK: boolean, fromShell = true): app.EnvReport {
  return {
    Items: [
      profilesOK
        ? { Name: "profiles", OK: true, Detail: "/h/.config/fibe/profiles.yaml", Fix: "" }
        : { Name: "profiles", OK: false, Detail: "no config at /h/.config/fibe/profiles.yaml", Fix: "create it from the example in Settings" },
      { Name: "local model", OK: false, Detail: "http://127.0.0.1:8004: connection refused", Fix: "start the model server or fix base_url" },
      { Name: "git", OK: true, Detail: "/usr/bin/git", Fix: "" },
    ],
    PATH: { Path: "/usr/bin", FromShell: fromShell, Reason: fromShell ? "" : "login shell /bin/zsh did not answer in 5s" },
  };
}

test("no config: the path is named and the example is created on request", async () => {
  const check = vi.fn().mockResolvedValueOnce(report(false)).mockResolvedValueOnce(report(true));
  const create = vi.fn().mockResolvedValue("/h/.config/fibe/profiles.yaml");
  const backend = fakeBackend({ app: { CheckEnv: check, CreateProfiles: create } });
  render(
    <BackendContext.Provider value={backend}>
      <EnvScreen repo="/r" />
    </BackendContext.Provider>,
  );
  expect(await screen.findByText("no config at /h/.config/fibe/profiles.yaml")).toBeTruthy();
  expect(screen.getByText("http://127.0.0.1:8004: connection refused")).toBeTruthy();
  expect(check).toHaveBeenCalledWith("/r");
  await userEvent.click(screen.getByRole("button", { name: "Create config from example" }));
  expect(create).toHaveBeenCalledTimes(1);
  await waitFor(() => expect(screen.queryByRole("button", { name: "Create config from example" })).toBeNull());
  expect(screen.getByText("/h/.config/fibe/profiles.yaml")).toBeTruthy();
});

test("a fallback PATH names its reason", async () => {
  const backend = fakeBackend({ app: { CheckEnv: vi.fn().mockResolvedValue(report(true, false)) } });
  render(
    <BackendContext.Provider value={backend}>
      <EnvScreen repo="" />
    </BackendContext.Provider>,
  );
  expect(await screen.findByText(/fallback PATH: login shell \/bin\/zsh did not answer in 5s/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Create config from example" })).toBeNull();
});
