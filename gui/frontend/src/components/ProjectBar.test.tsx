import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import { ProjectBar } from "./ProjectBar";
import { fakeBackend } from "../test/fakeBackend";

const a = { Root: "/src/a", Name: "a" };
const b = { Root: "/src/b", Name: "b" };

test("a directory outside git is refused with the reason", async () => {
  const onOpen = vi.fn();
  const backend = fakeBackend({
    dialogs: { PickDirectory: vi.fn().mockResolvedValue("/tmp/x") },
    app: {
      RecentProjects: vi.fn().mockResolvedValue([]),
      OpenProject: vi.fn().mockRejectedValue(new Error("open project: not a git repository: /tmp/x")),
    },
  });
  render(
    <BackendContext.Provider value={backend}>
      <ProjectBar open={[]} active="" onOpen={onOpen} onSelect={() => {}} />
    </BackendContext.Provider>,
  );
  await userEvent.click(screen.getByRole("button", { name: "Open project…" }));
  expect((await screen.findByRole("alert")).textContent).toContain("not a git repository: /tmp/x");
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

// desktop-app «Создание репозитория»: OpenProject отказал, а CanCreateRepository разрешил.
function mountOutsideGit(app: Record<string, unknown> = {}) {
  const onOpen = vi.fn();
  const err = new Error("open project: not a git repository: /tmp/x");
  err.name = "RuntimeError";
  const backend = fakeBackend({
    dialogs: { PickDirectory: vi.fn().mockResolvedValue("/tmp/x") },
    app: {
      RecentProjects: vi.fn().mockResolvedValue([]),
      OpenProject: vi.fn().mockRejectedValue(err),
      CanCreateRepository: vi.fn().mockResolvedValue(true),
      ...app,
    },
  });
  render(
    <BackendContext.Provider value={backend}>
      <ProjectBar open={[]} active="" onOpen={onOpen} onSelect={() => {}} />
    </BackendContext.Provider>,
  );
  return { backend, onOpen };
}

test("a directory outside git becomes a repository after a consent", async () => {
  const x = { Root: "/tmp/x", Name: "x" };
  const create = vi.fn().mockResolvedValue(x);
  const { onOpen } = mountOutsideGit({ CreateRepository: create });
  await userEvent.click(screen.getByRole("button", { name: "Open project…" }));
  expect((await screen.findByRole("alertdialog")).textContent).toContain("/tmp/x");
  // Лишний Enter после системного окна выбора ничего не создаёт.
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "Cancel" }));
  expect(screen.queryByRole("alert")).toBeNull();
  expect(create).not.toHaveBeenCalled();
  await userEvent.click(screen.getByRole("button", { name: "Create repository" }));
  await waitFor(() => expect(onOpen).toHaveBeenCalledWith(x));
  expect(create).toHaveBeenCalledWith("/tmp/x");
  expect(screen.queryByRole("alertdialog")).toBeNull();
});

test("a cancelled question creates nothing", async () => {
  const create = vi.fn();
  const { onOpen } = mountOutsideGit({ CreateRepository: create });
  await userEvent.click(screen.getByRole("button", { name: "Open project…" }));
  await screen.findByRole("alertdialog");
  await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(screen.queryByRole("alertdialog")).toBeNull();
  expect(create).not.toHaveBeenCalled();
  expect(onOpen).not.toHaveBeenCalled();
});

test("a directory git rejects for another reason gets no question", async () => {
  mountOutsideGit({ CanCreateRepository: vi.fn().mockResolvedValue(false) });
  await userEvent.click(screen.getByRole("button", { name: "Open project…" }));
  expect((await screen.findByRole("alert")).textContent).toBe("open project: not a git repository: /tmp/x");
  expect(screen.queryByRole("alertdialog")).toBeNull();
});

test("a failed creation shows the reason and opens nothing", async () => {
  const { onOpen } = mountOutsideGit({
    CreateRepository: vi.fn().mockRejectedValue(new Error("create repository: permission denied")),
  });
  await userEvent.click(screen.getByRole("button", { name: "Open project…" }));
  await userEvent.click(await screen.findByRole("button", { name: "Create repository" }));
  expect((await screen.findByRole("alert")).textContent).toBe("create repository: permission denied");
  expect(screen.queryByRole("alertdialog")).toBeNull();
  expect(onOpen).not.toHaveBeenCalled();
});

test("the question cannot be answered twice", async () => {
  const create = vi.fn(() => new Promise(() => {}));
  mountOutsideGit({ CreateRepository: create });
  await userEvent.click(screen.getByRole("button", { name: "Open project…" }));
  const yes = await screen.findByRole("button", { name: "Create repository" });
  await userEvent.click(yes);
  await userEvent.click(yes);
  expect(create).toHaveBeenCalledTimes(1);
  expect((screen.getByRole("button", { name: "Cancel" }) as HTMLButtonElement).disabled).toBe(true);
});
