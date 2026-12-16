import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import { ProjectBar } from "./ProjectBar";
import { fakeBackend } from "../test/fakeBackend";

const a = { Root: "/src/a", Name: "a" };
const b = { Root: "/src/b", Name: "b" };

test("a directory git rejects is refused with the reason", async () => {
  const onOpen = vi.fn();
  const backend = fakeBackend({
    dialogs: { PickDirectory: vi.fn().mockResolvedValue("/tmp/x") },
    app: {
      RecentProjects: vi.fn().mockResolvedValue([]),
      OpenProject: vi.fn().mockRejectedValue(new Error("open project: /tmp/x: detected dubious ownership")),
    },
  });
  render(
    <BackendContext.Provider value={backend}>
      <ProjectBar open={[]} active="" onOpen={onOpen} onSelect={() => {}} />
    </BackendContext.Provider>,
  );
  await userEvent.click(screen.getByRole("button", { name: "Open project…" }));
  expect((await screen.findByRole("alert")).textContent).toBe("open project: /tmp/x: detected dubious ownership");
  expect(onOpen).not.toHaveBeenCalled();
});

test("several projects stay open and recent ones open again", async () => {
  const onOpen = vi.fn();
  const onSelect = vi.fn();
  const open = vi.fn().mockResolvedValue(b);
  const backend = fakeBackend({ app: { RecentProjects: vi.fn().mockResolvedValue([a, b]), OpenProject: open } });
  render(
    <BackendContext.Provider value={backend}>
      <ProjectBar open={[a]} active="/src/a" onOpen={onOpen} onSelect={onSelect} />
    </BackendContext.Provider>,
  );
  expect(screen.getByRole("button", { name: "a" }).getAttribute("aria-pressed")).toBe("true");
  const recent = await screen.findByRole("combobox", { name: "Recent projects" });
  // Открытый проект в недавних не повторяется.
  expect(Array.from((recent as HTMLSelectElement).options).map((o) => o.value)).toEqual(["", "/src/b"]);
  await userEvent.selectOptions(recent, "/src/b");
  await waitFor(() => expect(onOpen).toHaveBeenCalledWith(b));
  expect(open).toHaveBeenCalledWith("/src/b");
  await userEvent.click(screen.getByRole("button", { name: "a" }));
  expect(onSelect).toHaveBeenCalledWith("/src/a");
});

test("a cancelled directory dialog opens nothing", async () => {
  const open = vi.fn();
  const backend = fakeBackend({
    dialogs: { PickDirectory: vi.fn().mockResolvedValue("") },
    app: { RecentProjects: vi.fn().mockResolvedValue(null), OpenProject: open },
  });
  render(
    <BackendContext.Provider value={backend}>
      <ProjectBar open={[]} active="" onOpen={() => {}} onSelect={() => {}} />
    </BackendContext.Provider>,
  );
  await userEvent.click(screen.getByRole("button", { name: "Open project…" }));
  expect(open).not.toHaveBeenCalled();
});

// desktop-app «Закрытие проекта»: крестик есть у открытого проекта, у недавних — нет.
test("an open project closes from its own button", async () => {
  const onClose = vi.fn();
  const backend = fakeBackend({ app: { RecentProjects: vi.fn().mockResolvedValue([a, b]) } });
  render(
    <BackendContext.Provider value={backend}>
      <ProjectBar open={[a]} active="/src/a" onOpen={() => {}} onSelect={() => {}} onClose={onClose} />
    </BackendContext.Provider>,
  );
  await screen.findByRole("combobox", { name: "Recent projects" });
  expect(screen.queryByRole("button", { name: "Close project b" })).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "Close project a" }));
  expect(onClose).toHaveBeenCalledWith("/src/a");
});
