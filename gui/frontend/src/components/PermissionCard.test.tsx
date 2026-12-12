import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { PermissionCard } from "./PermissionCard";

const cmd = { tool_use_id: "t1", command: "make generate", secrets: null };

test("allow, always allow and deny with a comment reach the core", async () => {
  const onDecide = vi.fn().mockResolvedValue(undefined);
  const { unmount } = render(<PermissionCard card={4} command={cmd} onDecide={onDecide} />);
  expect(screen.getByText("make generate")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Allow" }));
  expect(onDecide).toHaveBeenLastCalledWith(4, { allow: true, always: false, comment: "" });
  unmount();
  render(<PermissionCard card={4} command={cmd} onDecide={onDecide} />);
  await userEvent.click(screen.getByRole("button", { name: "Always allow in this chat" }));
  expect(onDecide).toHaveBeenLastCalledWith(4, { allow: true, always: true, comment: "" });
});

test("deny carries the comment; the card is answerable from the keyboard", async () => {
  const onDecide = vi.fn().mockResolvedValue(undefined);
  render(<PermissionCard card={4} command={cmd} onDecide={onDecide} />);
  // Карточка не забирает фокус: Enter, набранный для поля ввода, не разрешит команду.
  expect(document.activeElement).toBe(document.body);
  const user = userEvent.setup();
  await user.tab();
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "Allow" }));
  await user.tab();
  await user.tab();
  await user.keyboard("use the Makefile target instead");
  await user.tab();
  await user.keyboard("{Enter}");
  expect(onDecide).toHaveBeenCalledWith(4, { allow: false, always: false, comment: "use the Makefile target instead" });
});

test("secret files named by the command are warned about", () => {
  render(<PermissionCard card={1} command={{ ...cmd, command: "cat .env | wc -l", secrets: [".env"] }} onDecide={vi.fn()} />);
  expect(screen.getByText(/secret files: \.env/)).toBeTruthy();
});
