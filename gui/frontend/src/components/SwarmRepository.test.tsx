// desktop-app «Репозиторий для роя» и «Git не установлен».
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import { fromState } from "../chat/session";
import { fakeBackend } from "../test/fakeBackend";
import { tstState } from "../test/state";
import { Composer } from "./Composer";

const NEEDS = { Unavailable: "the swarm needs git: …", Needs: "repository" };
const PLAN = {
  State: "outside",
  Files: ["main.py", "src/a.py"],
  Left: [
    { Path: ".env", Reason: "secret" },
    { Path: "node_modules/", Reason: "dependencies" },
  ],
};

function show(chat: Record<string, unknown>, app: Record<string, unknown> = {}) {
  const b = fakeBackend({
    chat: { Models: vi.fn().mockResolvedValue([]), SwarmReady: vi.fn().mockResolvedValue(NEEDS), SwarmBase: vi.fn().mockResolvedValue(PLAN), ...chat },
    app,
  });
  render(
    <BackendContext.Provider value={b}>
      <Composer view={fromState(tstState("s"))} />
    </BackendContext.Provider>,
  );
  return b;
}

const box = () => screen.getByRole("combobox", { name: "Message" }) as HTMLTextAreaElement;
const swarm = () => screen.getByRole("button", { name: "Propose swarm run" }) as HTMLButtonElement;
const ask = async () => {
  await userEvent.type(box(), "fix it");
  await waitFor(() => expect(swarm().title).toBe(NEEDS.Unavailable));
  await userEvent.click(swarm());
  return screen.findByRole("alertdialog", { name: "The swarm needs git" });
};

test("the swarm button explains git and lists the first commit", async () => {
  const b = show({});
  const d = await ask();
  expect(d.textContent).toContain("The swarm needs git.");
  const files = await within(d).findByRole("list", { name: "Files in the first commit" });
  expect(within(files).getAllByRole("listitem").map((x) => x.textContent)).toEqual(["main.py", "src/a.py"]);
  expect(within(d).getByRole("list", { name: "Left out" }).textContent).toContain(".env — may hold secrets");
  expect(document.activeElement).toBe(within(d).getByRole("button", { name: "Cancel" }));
  expect(b.chat.ProposeSwarm).not.toHaveBeenCalled();
  await userEvent.click(within(d).getByRole("button", { name: "Cancel" }));
  expect(screen.queryByRole("alertdialog")).toBeNull();
  expect(b.chat.CreateSwarmBase).not.toHaveBeenCalled();
  expect(box().value).toBe("fix it");
});

test("a consent creates the shown commit, keeps the task and opens the swarm", async () => {
  const create = vi.fn().mockResolvedValue({ Unavailable: "" });
  const b = show({ CreateSwarmBase: create });
  const d = await ask();
  await within(d).findByRole("list", { name: "Files in the first commit" });
  await userEvent.click(within(d).getByRole("button", { name: "Create repository" }));
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  expect(create).toHaveBeenCalledWith(tstState("s").Session.Repo, PLAN.Files);
  expect(box().value).toBe("fix it");
  await userEvent.click(swarm());
  expect(b.chat.ProposeSwarm).toHaveBeenCalledWith("s", "fix it");
});

test("a repository without commits gets only the first commit; nothing to save is said", async () => {
  show({ SwarmBase: vi.fn().mockResolvedValue({ State: "empty", Files: null, Left: null }) });
  const d = await ask();
  await within(d).findByText(/has no commits yet.*an empty first commit/);
  expect(within(d).getByRole("button", { name: "Create first commit" })).toBeTruthy();
});

test("a failed creation shows the reason and keeps the task", async () => {
  show({ CreateSwarmBase: vi.fn().mockRejectedValue(new Error("permission denied")) });
  const d = await ask();
  await within(d).findByRole("list", { name: "Files in the first commit" });
  await userEvent.click(within(d).getByRole("button", { name: "Create repository" }));
  expect((await within(d).findByRole("alert")).textContent).toBe("permission denied");
  expect(box().value).toBe("fix it");
});

test("a long list is shown in full on request", async () => {
  const Files = Array.from({ length: 250 }, (_, i) => `f${i}.py`);
  show({ SwarmBase: vi.fn().mockResolvedValue({ ...PLAN, Files }) });
  const d = await ask();
  const list = await within(d).findByRole("list", { name: "Files in the first commit" });
  expect(list.textContent).not.toContain("f249.py");
  await userEvent.click(within(list).getByRole("button", { name: "Show all 250" }));
  expect(within(list).getAllByRole("listitem")).toHaveLength(250);
});

test("a list that changed after it was shown is read again", async () => {
  const base = vi.fn().mockResolvedValueOnce(PLAN).mockResolvedValue({ ...PLAN, State: "empty", Files: ["main.py", "late.py"] });
  const create = vi.fn().mockRejectedValueOnce(new Error("the list changed")).mockResolvedValue({ Unavailable: "" });
  show({ SwarmBase: base, CreateSwarmBase: create });
  const d = await ask();
  await within(d).findByRole("list", { name: "Files in the first commit" });
  await userEvent.click(within(d).getByRole("button", { name: "Create repository" }));
  await within(d).findByText("late.py");
  expect(within(d).getByRole("alert").textContent).toBe("the list changed");
  await userEvent.click(within(d).getByRole("button", { name: "Create first commit" }));
  expect(create).toHaveBeenLastCalledWith(tstState("s").Session.Repo, ["main.py", "late.py"]);
});

test("without the git program a notice says how to install it until git appears", async () => {
  const ready = vi.fn().mockResolvedValueOnce({ Unavailable: "git is not installed", Needs: "git" }).mockResolvedValue({ Unavailable: "" });
  show({ SwarmReady: ready });
  const n = await screen.findByRole("status", { name: "Git is not installed" });
  expect(n.textContent).toContain("can only read files");
  await userEvent.type(box(), "x");
  expect(swarm().disabled).toBe(true);
  expect(swarm().title).toBe("git is not installed");
  await userEvent.click(within(n).getByRole("button", { name: "Check again" }));
  await waitFor(() => expect(screen.queryByRole("status", { name: "Git is not installed" })).toBeNull());
  expect(swarm().disabled).toBe(false);
});
