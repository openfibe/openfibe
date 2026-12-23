import { render, screen, fireEvent, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import type { chat } from "../api/models";
import { fromState } from "../chat/session";
import { fakeBackend } from "../test/fakeBackend";
import { tstState } from "../test/state";
import { TaskBar, useTaskPanel } from "./TaskPanel";
import { AgentsPanel } from "./AgentsPanel";

const view = fromState(tstState("s"));
function Dialog() {
  const panel = useTaskPanel(view, "/repo", 1);
  return <>
    <button onClick={panel.toggle}>Tasks</button>
    <TaskBar view={view} panel={panel}/>
    <AgentsPanel view={view} task={panel.data}/>
  </>;
}

const active = { Ref: { TaskID: 7, Version: 1 }, Title: "Release", Profile: "mr", Paths: ["src"], BaseSHA: "abc", RemoteURL: "https://example.org/repo", Branch: "test", AllowExternal: true };
const data = {
  Tasks: [{ ID: 7, Title: active.Title }], Active: active, Profiles: ["mr"],
  Ready: { Status: "Incomplete", ChangedChecks: ["a_test.go"], Reasons: ["stage full timed out"], Stages: [
    { ID: "full", Status: "Incomplete", Command: ["go", "test"], Outcome: "timeout", AttemptID: 1 },
    { ID: "review", Status: "Incomplete", Limit: 4, Calls: 1, Reviewers: [
      { Name: "A", Model: "m1", State: "running" }, { Name: "B", Model: "m2", State: "pending" },
    ] },
  ] },
};

test("task status, sources, agents and focus refresh", async () => {
  let snapshot = data;
  const b = fakeBackend({ chat: {
    TaskPanel: async () => snapshot,
    Instructions: async () => ({ Sources: [{ Name: "AGENTS.md", State: "truncated", Bytes: 5, FullSize: 10 }] }),
  } });
  render(<BackendContext.Provider value={b}><Dialog/></BackendContext.Provider>);
  await userEvent.click(await screen.findByRole("button", { name: /Release.*Incomplete · full/ }));
  expect(screen.getByText(/stage full timed out/)).toBeTruthy();
  expect(screen.getByText(/a_test.go/)).toBeTruthy();
  expect(screen.getByText(/m1 · paid · running/)).toBeTruthy();
  expect(screen.getByText(/m2 · paid · pending/)).toBeTruthy();
  expect(await screen.findByText(/AGENTS.md · truncated/)).toBeTruthy();
  snapshot = { ...data, Ready: { ...data.Ready, Status: "Complete", Reasons: [], Stages: [] } };
  fireEvent.focus(window);
  expect(await screen.findByText("required stages passed")).toBeTruthy();
  expect(b.chat.ReviewTask).not.toHaveBeenCalled();
});

test("changing destination clears consent and preserves scope", async () => {
  const b = fakeBackend({ chat: { TaskPanel: async () => data } });
  render(<BackendContext.Provider value={b}><Dialog/></BackendContext.Provider>);
  await userEvent.click(await screen.findByRole("button", { name: /Release/ }));
  await userEvent.type(screen.getByLabelText("Remote branch"), "-new");
  await userEvent.click(screen.getByText("Save policy"));
  await waitFor(() => expect(b.chat.SaveTask).toHaveBeenCalledWith("s", { ...active, Branch: "test-new", AllowExternal: false }));
});

test("the composer has no status bar without a task", async () => {
  const read = vi.fn(async () => ({ Active: { ...active, Ref: { TaskID: 0, Version: 0 }, Title: "" }, Ready: { Status: "Unassessed" } } as chat.TaskPanel));
  const b = fakeBackend({ chat: { TaskPanel: read } });
  render(<BackendContext.Provider value={b}><Dialog/></BackendContext.Provider>);
  await waitFor(() => expect(read).toHaveBeenCalled());
  expect(screen.queryByLabelText("Task readiness")).toBeNull();
  await userEvent.click(screen.getByText("Tasks"));
  expect(await screen.findByText("New task title")).toBeTruthy();
});

test("local review needs separate consent and has no push check", async () => {
  const local = { ...active, LocalReview: true, RemoteURL: "", Branch: "", AllowExternal: false };
  const b = fakeBackend({ chat: { TaskPanel: async () => ({ ...data, Active: local }) } });
  render(<BackendContext.Provider value={b}><Dialog/></BackendContext.Provider>);
  await userEvent.click(await screen.findByRole("button", { name: /Release/ }));
  expect(screen.queryByText("Check push")).toBeNull();
  expect(screen.queryByLabelText("Remote branch")).toBeNull();
  const consent = screen.getByLabelText(/Send the local commit diff/) as HTMLInputElement;
  expect(consent.checked).toBe(false);
  await userEvent.click(consent);
  await userEvent.click(screen.getByText("Save policy"));
  expect(b.chat.SaveTask).toHaveBeenCalledWith("s", { ...local, AllowExternal: true });
  await userEvent.selectOptions(screen.getByLabelText("Review target"), "published");
  expect((screen.getByLabelText(/Allow external review/) as HTMLInputElement).checked).toBe(false);
});
