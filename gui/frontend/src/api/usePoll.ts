// usePoll — значение, перечитываемое раз в every мс, пока окно видно. Ответ на
// прежний запрос (сменились аргументы fetch) отбрасывается; удачный ответ снимает ошибку.
import { useCallback, useEffect, useRef, useState } from "react";

export function usePoll<T>(fetch: () => Promise<T>, every: number): { value: T | null; error: string; refresh: () => void } {
  const [value, setValue] = useState<T | null>(null);
  const [error, setError] = useState("");
  const seq = useRef(0);
  const load = useCallback(async () => {
    const n = ++seq.current;
    try {
      const v = await fetch();
      if (n !== seq.current) return;
      setValue(v);
      setError("");
    } catch (err) {
      if (n === seq.current) setError(String(err));
    }
  }, [fetch]);
  useEffect(() => {
    void load();
    const id = setInterval(() => {
      if (document.visibilityState !== "hidden") void load();
    }, every);
    return () => clearInterval(id);
  }, [load, every]);
  return { value, error, refresh: () => void load() };
}
