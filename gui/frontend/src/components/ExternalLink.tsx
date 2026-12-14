// Внешняя ссылка: открывает Go в браузере пользователя (только http, https, mailto).
import type { ReactNode } from "react";
import { useBackend } from "../api/backend";

export function ExternalLink({ url, children }: { url: string; children: ReactNode }) {
  const backend = useBackend();
  return (
    <a
      href={url}
      title={url}
      onClick={(e) => {
        e.preventDefault();
        void backend.dialogs.OpenURL(url).catch(() => {});
      }}
    >
      {children}
    </a>
  );
}
