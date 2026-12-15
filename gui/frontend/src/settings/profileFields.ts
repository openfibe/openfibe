// Общее для форм профилей (settings-autofill, design §2): имя, адрес и семейство,
// которые приложение подставляет само.
import type { Backend } from "../api/backend";
import { delKey, setKey, type Edit, type Profiles } from "./SettingsScreen";

// whole — положительное целое число.
export const whole = (s: string) => /^[1-9][0-9]*$/.test(s);

// autoName — имя профиля по модели: без поставщика, занятому добавляется номер.
export function autoName(model: string, profiles: Profiles): string {
  const base = model.slice(model.lastIndexOf("/") + 1).replace(/[^\w.-]+/g, "-").replace(/^-+|-+$/g, "");
  if (!base || !profiles[base]) return base;
  let n = 2;
  while (profiles[`${base}-${n}`]) n++;
  return `${base}-${n}`;
}

// serverAddress приводит адрес локального сервера к базе: lab:8000 и http://lab:8000/v1/
// — это http://lab:8000. Путь /v1 добавляет само ядро.
export function serverAddress(text: string): string {
  const s = text.trim();
  if (!s) return "";
  return (/^[a-z][a-z0-9+.-]*:\/\//i.test(s) ? s : `http://${s}`).replace(/\/+$/, "").replace(/\/v1$/i, "").replace(/\/+$/, "");
}

type Named = { family: string; model: string };

// resolveFamily — семейство при сохранении: вписанное, иначе fixed (семейство сервиса),
// иначе по названию модели. У правленого профиля orig с другой моделью определённое
// само семейство обновляется, своё остаётся. "" — не определилось.
export async function resolveFamily(backend: Backend, now: Named, orig: Named | null, fixed = ""): Promise<string> {
  const detect = async (model: string) => (await backend.settings.ModelFamily(model.trim())) || "";
  const family = now.family.trim() || fixed || (await detect(now.model));
  if (orig && now.model !== orig.model && family === orig.family && (await detect(orig.model)) === family) return (await detect(now.model)) || family;
  return family;
}

export const FAMILY_UNKNOWN = "The model family is unknown: enter it in Advanced.";

// fieldEdits — правки изменившихся полей профиля name; пустое поле удаляет ключ.
export function fieldEdits<K extends string>(name: string, fields: readonly K[], now: Record<K, string>, orig: Record<K, string>, numbers: readonly string[] = []): Edit[] {
  return fields
    .filter((f) => now[f].trim() !== orig[f])
    .map((f) => {
      const v = now[f].trim();
      return v ? setKey(["profiles", name, f], numbers.includes(f) ? Number(v) : v) : delKey(["profiles", name, f]);
    });
}

// nameProblem — почему имя нового профиля не годится; " " — просто не введено.
export function nameProblem(name: string, profiles: Profiles): string {
  const n = name.trim();
  if (!n) return " ";
  return profiles[n] ? `A profile named ${n} already exists.` : "";
}
