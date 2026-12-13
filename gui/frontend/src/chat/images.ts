// Картинки поля ввода (chat-images): подготовка к отправке по пределам ядра.
// Чистая логика — fitSize и prepareImage с внедряемым кодировщиком; работа с
// canvas — в canvasCodec.
import type { chat } from "../api/models";

// Attached — картинка в поле ввода.
export interface Attached {
  key: string;
  name: string;
  mediaType: string;
  data: string; // base64
}

// fitSize — размер, вписанный в maxSide по длинной стороне.
export function fitSize(width: number, height: number, maxSide: number): { width: number; height: number } {
  const long = Math.max(width, height);
  if (long <= maxSide || long === 0) return { width, height };
  const k = maxSide / long;
  return { width: Math.max(1, Math.round(width * k)), height: Math.max(1, Math.round(height * k)) };
}

// Codec — размер картинки и её кодирование в заданный размер и тип.
export interface Codec {
  size(file: Blob): Promise<{ width: number; height: number }>;
  encode(file: Blob, width: number, height: number, type: "image/png" | "image/jpeg", quality?: number): Promise<Blob>;
}

const JPEG_QUALITY = [0.9, 0.8, 0.7, 0.6, 0.5];

// prepareImage — картинка в пределах ядра: подходящая уходит как есть, иначе
// уменьшается и перекодируется в PNG, затем в JPEG всё хуже, пока не уложится.
export async function prepareImage(file: Blob, limits: chat.ImageLimits, codec: Codec): Promise<Blob> {
  const { width, height } = await codec.size(file);
  const types = limits.Types ?? [];
  if (types.includes(file.type) && file.size <= limits.MaxBytes && Math.max(width, height) <= limits.MaxSide) return file;
  const fit = fitSize(width, height, limits.MaxSide);
  const png = await codec.encode(file, fit.width, fit.height, "image/png");
  if (png.size <= limits.MaxBytes) return png;
  for (const q of JPEG_QUALITY) {
    const jpeg = await codec.encode(file, fit.width, fit.height, "image/jpeg", q);
    if (jpeg.size <= limits.MaxBytes) return jpeg;
  }
  throw new Error("the image is too large even after compression");
}

// base64 — данные Blob строкой base64.
export function base64(blob: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const r = new FileReader();
    r.onload = () => {
      const url = String(r.result);
      resolve(url.slice(url.indexOf(",") + 1));
    };
    r.onerror = () => reject(r.error ?? new Error("read the image"));
    r.readAsDataURL(blob);
  });
}

// canvasCodec — кодирование через canvas окна.
export const canvasCodec: Codec = {
  async size(file) {
    const bmp = await createImageBitmap(file);
    const out = { width: bmp.width, height: bmp.height };
    bmp.close();
    return out;
  },
  async encode(file, width, height, type, quality) {
    const bmp = await createImageBitmap(file);
    const canvas = document.createElement("canvas");
    canvas.width = width;
    canvas.height = height;
    const ctx = canvas.getContext("2d");
    if (!ctx) throw new Error("the window cannot draw images");
    ctx.drawImage(bmp, 0, 0, width, height);
    bmp.close();
    return new Promise((resolve, reject) =>
      canvas.toBlob((b) => (b ? resolve(b) : reject(new Error("encode the image"))), type, quality),
    );
  },
};

// imageFiles делит файлы на картинки и прочие.
export function imageFiles(list: FileList | File[] | null | undefined): { images: File[]; others: File[] } {
  const images: File[] = [];
  const others: File[] = [];
  for (const f of Array.from(list ?? [])) (f.type.startsWith("image/") ? images : others).push(f);
  return { images, others };
}

// attachedImages — картинки полей ввода по диалогу: живут, пока открыто окно.
export const attachedImages = new Map<string, Attached[]>();

let limitsPromise: Promise<chat.ImageLimits> | null = null;

// imageLimits — пределы ядра, спрошенные один раз.
export function imageLimits(load: () => Promise<chat.ImageLimits>): Promise<chat.ImageLimits> {
  limitsPromise ??= load().catch((e) => {
    limitsPromise = null;
    throw e;
  });
  return limitsPromise;
}

// resetImageLimits — для тестов: следующий вызов спросит пределы заново.
export function resetImageLimits() {
  limitsPromise = null;
}
