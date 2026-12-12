import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { TabBar } from "./TabBar";
import { fromState } from "../chat/session";
import type { Tab } from "../chat/tabs";
import { tstState } from "../test/state";

const tabs: Tab[] = [
  { id: "a", view: fromState(tstState("a")), status: "idle" },
  { id: "b", view: fromState(tstState("b")), status: "waiting" },
];

test("tabs show title, project and state in words", () => {
  render(<TabBar tabs={tabs} active="a" running={() => false} onActivate={() => {}} onClose={() => {}} onNew={() => {}} />);
  const b = screen.getByRole("tab", { name: /chat b/ });
  expect(b.textContent).toContain("proj");
  expect(b.textContent).toContain("waiting for you");
  expect(screen.getByRole("tab", { name: /chat a/ }).getAttribute("aria-selected")).toBe("true");
});

// Закрытие вкладки с идущим ходом: спросить, остановить или оставить в фоне.
test("closing a working tab asks whether to stop the turn", async () => {
  const onClose = vi.fn();
  render(<TabBar tabs={tabs} active="a" running={(id) => id === "b"} onActivate={() => {}} onClose={onClose} onNew={() => {}} />);
  await userEvent.click(screen.getByRole("button", { name: "Close chat b" }));
  expect(onClose).not.toHaveBeenCalled();
  expect(screen.getByRole("alertdialog", { name: "Close a working chat" })).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Keep it running" }));
  expect(onClose).toHaveBeenCalledWith("b", false);

  await userEvent.click(screen.getByRole("button", { name: "Close chat b" }));
  await userEvent.click(screen.getByRole("button", { name: "Stop the turn" }));
  expect(onClose).toHaveBeenLastCalledWith("b", true);

  await userEvent.click(screen.getByRole("button", { name: "Close chat b" }));
  await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(onClose).toHaveBeenCalledTimes(2);
  expect(screen.queryByRole("alertdialog")).toBeNull();
});

test("an idle tab closes without asking", async () => {
  const onClose = vi.fn();
  render(<TabBar tabs={tabs} active="a" running={() => false} onActivate={() => {}} onClose={onClose} onNew={() => {}} />);
  await userEvent.click(screen.getByRole("button", { name: "Close chat a" }));
  expect(onClose).toHaveBeenCalledWith("a", false);
});
