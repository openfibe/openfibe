import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BackendContext } from "../api/backend";
import type { chat } from "../api/models";
import { attachedImages, resetImageLimits, type Codec } from "../chat/images";
import { fromState } from "../chat/session";
import { fakeBackend } from "../test/fakeBackend";
import { tstSession, tstState } from "../test/state";
import { Composer, NOT_AN_IMAGE } from "./Composer";

const LIMITS: chat.ImageLimits = { MaxBytes: 1000, MaxSide: 1568, MaxCount: 2, Types: ["image/png", "image/jpeg"] };

const view = () =>
  fromState(
    tstState("s", {
      Session: { ...tstSession("s"), Model: "local" },
      Swarm: { Slider: "balanced", Ceilings: { cheap: 1, balanced: 5, quality: 8 }, Unavailable: "", Runs: [], Proposals: null, Progress: null },
    }),
  );

// codec — картинки 100×100; кодирование отдаёт PNG в 10 байт.
const codec: Codec = {
  size: async () => ({ width: 100, height: 100 }),
  encode: async (_f, _w, _h, type) => new Blob([new Uint8Array(10)], { type }),
};

function show(chatOver: Record<string, unknown> = {}) {
  const b = fakeBackend({
    chat: {
      Models: vi.fn().mockResolvedValue([{ Name: "local", Paid: false, Claude: false, Unavailable: "" }]),
      Files: vi.fn().mockResolvedValue([]),
      Skills: vi.fn().mockResolvedValue([]),
      ImageLimits: vi.fn().mockResolvedValue(LIMITS),
      ...chatOver,
    },
  });
  render(
    <BackendContext.Provider value={b}>
      <Composer view={view()} codec={codec} />
    </BackendContext.Provider>,
  );
  return b;
}

const box = () => screen.getByRole("combobox", { name: "Message" });
const png = (name: string, body = "abc") => new File([body], name, { type: "image/png" });

beforeEach(() => {
  attachedImages.clear();
  resetImageLimits();
});

// desktop-app «Вставка снимка экрана»: миниатюра в поле, отправка с картинкой.
test("a pasted screenshot becomes a thumbnail and is sent with the message", async () => {
  const b = show();
  fireEvent.paste(box(), { clipboardData: { files: [png("shot.png")] } });
  const list = await screen.findByRole("list", { name: "Attached images" });
  expect(within(list).getByRole("img", { name: "shot.png" })).toBeTruthy();
  // Только картинка — отправка уже доступна, рой — нет.
  expect((screen.getByRole("button", { name: "Send" }) as HTMLButtonElement).disabled).toBe(false);
  await userEvent.click(screen.getByRole("button", { name: "Send" }));
  expect(b.chat.Send).toHaveBeenCalledWith("s", "", [{ Name: "shot.png", Data: btoa("abc") }]);
  await waitFor(() => expect(screen.queryByRole("list", { name: "Attached images" })).toBeNull());
});

// desktop-app «Большая картинка»: перекодированная картинка меняет расширение.
test("a re-encoded image gets the extension of its new format", async () => {
  const b = show();
  fireEvent.paste(box(), { clipboardData: { files: [new File([new Uint8Array(5000)], "photo.jpeg", { type: "image/jpeg" })] } });
  await screen.findByRole("img", { name: "photo.png" });
  await userEvent.type(box(), "what is it");
  await userEvent.click(screen.getByRole("button", { name: "Send" }));
  const sent = vi.mocked(b.chat.Send).mock.calls[0];
  expect(sent[1]).toBe("what is it");
  expect(sent[2]).toEqual([{ Name: "photo.png", Data: btoa(String.fromCharCode(...new Uint8Array(10))) }]);
});

// desktop-app «Удаление миниатюры».
test("removing a thumbnail drops the image from the message", async () => {
  const b = show();
  fireEvent.paste(box(), { clipboardData: { files: [png("a.png"), png("b.png")] } });
  await screen.findByRole("img", { name: "b.png" });
  await userEvent.click(screen.getByRole("button", { name: "Remove image a.png" }));
  expect(screen.queryByRole("img", { name: "a.png" })).toBeNull();
  await userEvent.type(box(), "x");
  await userEvent.click(screen.getByRole("button", { name: "Send" }));
  expect(b.chat.Send).toHaveBeenCalledWith("s", "x", [{ Name: "b.png", Data: btoa("abc") }]);
});

// desktop-app «Перетащили не картинку»: подсказка, картинки из того же переноса берутся.
test("dropping a non-image shows a hint and keeps the images", async () => {
  show();
  fireEvent.drop(box(), { dataTransfer: { files: [new File(["x"], "notes.txt", { type: "text/plain" }), png("c.png")], types: ["Files"] } });
  expect((await screen.findByRole("status")).textContent).toBe(NOT_AN_IMAGE);
  expect(await screen.findByRole("img", { name: "c.png" })).toBeTruthy();
});

// desktop-app «Рой с картинкой»: кнопка роя выключена и говорит почему.
test("the swarm button is off while images are attached", async () => {
  show();
  await userEvent.type(box(), "do it");
  fireEvent.paste(box(), { clipboardData: { files: [png("d.png")] } });
  await screen.findByRole("img", { name: "d.png" });
  const swarm = screen.getByRole("button", { name: "Propose swarm run" }) as HTMLButtonElement;
  expect(swarm.disabled).toBe(true);
  expect(swarm.title).toMatch(/swarm takes text only/);
});

test("more images than the core allows are refused with the reason", async () => {
  const b = show();
  fireEvent.paste(box(), { clipboardData: { files: [png("1.png"), png("2.png"), png("3.png")] } });
  expect((await screen.findByRole("alert")).textContent).toContain("at most 2 images per message");
  expect(screen.queryByRole("list", { name: "Attached images" })).toBeNull();
  expect(b.chat.Send).not.toHaveBeenCalled();
});

test("pasted text without files stays ordinary paste", () => {
  const b = show();
  fireEvent.paste(box(), { clipboardData: { files: [] } });
  expect(b.chat.ImageLimits).not.toHaveBeenCalled();
});
