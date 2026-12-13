import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import { fromState } from "../chat/session";
import { feedItems } from "../feed/items";
import type { history } from "../api/models";
import { fakeBackend } from "../test/fakeBackend";
import { tstMessage, tstState } from "../test/state";
import { resetImageCache } from "./ChatImage";
import { Feed } from "./Feed";

function blocksMsg(id: number, role: string, content: unknown): history.Message {
  return { ...tstMessage(id, role, ""), Content: content as never };
}

const view = fromState(
  tstState("s", {
    Messages: [
      blocksMsg(1, "user", [
        { type: "text", text: "what is on it?" },
        { type: "image", image: "aa11", media_type: "image/png", name: "shot.png" },
      ]),
      blocksMsg(2, "assistant", [{ type: "tool_use", id: "r1", name: "read_file", input: { path: "docs/chart.png" } }]),
      blocksMsg(3, "user", [
        {
          type: "tool_result",
          tool_use_id: "r1",
          content: [
            { type: "text", text: "docs/chart.png: image/png, 3 bytes" },
            { type: "image", image: "bb22", media_type: "image/png", name: "docs/chart.png" },
          ],
        },
      ]),
      blocksMsg(4, "user", [{ type: "image", image: "cc33", media_type: "image/jpeg", name: "only.jpg" }]),
    ],
  }),
);

beforeEach(() => resetImageCache());

// desktop-app «Картинка в ленте»: миниатюры у сообщения и у результата
// read_file, щелчок открывает картинку целиком.
test("images show as thumbnails in the feed and open on click", async () => {
  const image = vi.fn(async (_s: string, id: string) => ({ MediaType: "image/png", Data: btoa(id) }));
  const b = fakeBackend({ chat: { Image: image } });
  render(
    <BackendContext.Provider value={b}>
      <Feed items={feedItems(view)} view={view} />
    </BackendContext.Provider>,
  );
  const shot = await screen.findByRole("img", { name: "shot.png" });
  expect(shot.getAttribute("src")).toBe(`data:image/png;base64,${btoa("aa11")}`);
  expect(screen.getByText("what is on it?")).toBeTruthy();
  expect(await screen.findByRole("img", { name: "docs/chart.png" })).toBeTruthy();
  expect(await screen.findByRole("img", { name: "only.jpg" })).toBeTruthy();
  expect(image).toHaveBeenCalledWith("s", "aa11");
  expect(image).toHaveBeenCalledWith("s", "bb22");

  await userEvent.click(screen.getByRole("button", { name: "Open image shot.png" }));
  const dlg = screen.getByRole("dialog", { name: "shot.png" });
  expect(within(dlg).getByRole("img", { name: "shot.png" })).toBeTruthy();
  await userEvent.keyboard("{Escape}");
  expect(screen.queryByRole("dialog")).toBeNull();
});

// chat-sessions «Удаление диалога» и «Диалог до картинок»: данных нет — причина вместо миниатюры.
test("an image the core no longer has shows the reason", async () => {
  const b = fakeBackend({ chat: { Image: vi.fn().mockRejectedValue(new Error("image aa11: not found")) } });
  const only = fromState(tstState("s", { Messages: [view.messages[0]] }));
  render(
    <BackendContext.Provider value={b}>
      <Feed items={feedItems(only)} view={only} />
    </BackendContext.Provider>,
  );
  expect(await screen.findByText(/shot.png: image aa11: not found/)).toBeTruthy();
});
