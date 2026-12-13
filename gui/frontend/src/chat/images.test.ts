import { vi } from "vitest";
import type { chat } from "../api/models";
import { fitSize, imageFiles, imageLimits, prepareImage, resetImageLimits, type Codec } from "./images";

const LIMITS: chat.ImageLimits = {
  MaxBytes: 1000,
  MaxSide: 1568,
  MaxCount: 10,
  Types: ["image/png", "image/jpeg", "image/gif", "image/webp"],
};

function blob(size: number, type: string): Blob {
  return new Blob([new Uint8Array(size)], { type });
}

// fakeCodec — размер из теста, кодирование отдаёт заданные размеры по очереди.
function fakeCodec(width: number, height: number, sizes: number[]) {
  const calls: { width: number; height: number; type: string; quality?: number }[] = [];
  const codec: Codec = {
    size: async () => ({ width, height }),
    encode: async (_f, w, h, type, quality) => {
      calls.push({ width: w, height: h, type, quality });
      return blob(sizes[calls.length - 1] ?? 1, type);
    },
  };
  return { codec, calls };
}

test("fitSize keeps small images and scales the long side down", () => {
  expect(fitSize(800, 600, 1568)).toEqual({ width: 800, height: 600 });
  expect(fitSize(3136, 1000, 1568)).toEqual({ width: 1568, height: 500 });
  expect(fitSize(1000, 4704, 1568)).toEqual({ width: 333, height: 1568 });
  expect(fitSize(10000, 1, 1568)).toEqual({ width: 1568, height: 1 });
});

// desktop-app «Вставка снимка экрана»: подходящая картинка уходит как есть.
test("a fitting image is sent as it is", async () => {
  const f = blob(500, "image/png");
  const { codec, calls } = fakeCodec(800, 600, []);
  expect(await prepareImage(f, LIMITS, codec)).toBe(f);
  expect(calls).toEqual([]);
});

// desktop-app «Большая картинка»: уменьшение и PNG, затем JPEG всё хуже.
test("a large image is downscaled and re-encoded until it fits", async () => {
  const { codec, calls } = fakeCodec(3136, 2000, [5000, 3000, 2000, 900]);
  const out = await prepareImage(blob(800, "image/png"), LIMITS, codec);
  expect(out.type).toBe("image/jpeg");
  expect(out.size).toBe(900);
  expect(calls.map((c) => [c.type, c.quality])).toEqual([
    ["image/png", undefined],
    ["image/jpeg", 0.9],
    ["image/jpeg", 0.8],
    ["image/jpeg", 0.7],
  ]);
  expect(calls[0]).toMatchObject({ width: 1568, height: 1000 });
});

test("a heavy image of a fitting size becomes PNG when that is enough", async () => {
  const { codec, calls } = fakeCodec(800, 600, [700]);
  const out = await prepareImage(blob(5000, "image/jpeg"), LIMITS, codec);
  expect(out.type).toBe("image/png");
  expect(calls).toHaveLength(1);
  expect(calls[0]).toMatchObject({ width: 800, height: 600 });
});

// desktop-app «Картинка BMP»: формат, который ядро не берёт, перекодируется.
test("a BMP image is re-encoded", async () => {
  const { codec } = fakeCodec(100, 100, [300]);
  const out = await prepareImage(blob(300, "image/bmp"), LIMITS, codec);
  expect(out.type).toBe("image/png");
});

test("an image that does not fit even as the worst JPEG is refused", async () => {
  const { codec } = fakeCodec(1000, 1000, [5000, 5000, 5000, 5000, 5000, 5000]);
  await expect(prepareImage(blob(5000, "image/png"), LIMITS, codec)).rejects.toThrow(/too large even after compression/);
});

test("imageFiles splits images from other files", () => {
  const a = new File(["x"], "a.png", { type: "image/png" });
  const b = new File(["x"], "notes.txt", { type: "text/plain" });
  expect(imageFiles([a, b])).toEqual({ images: [a], others: [b] });
  expect(imageFiles(null)).toEqual({ images: [], others: [] });
});

test("the limits are asked once and again after a failure", async () => {
  resetImageLimits();
  const bad = vi.fn().mockRejectedValue(new Error("no core"));
  await expect(imageLimits(bad)).rejects.toThrow("no core");
  const good = vi.fn().mockResolvedValue(LIMITS);
  expect(await imageLimits(good)).toBe(LIMITS);
  expect(await imageLimits(good)).toBe(LIMITS);
  expect(good).toHaveBeenCalledTimes(1);
  resetImageLimits();
});
