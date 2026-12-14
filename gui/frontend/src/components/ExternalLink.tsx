// Внешняя ссылка: открывает Go в браузере пользователя (только http, https, mailto).
import type { ReactNode } from "react";
import { useBackend } from "../api/backend";

// Адрес чужой (поиск, модель): в href — только безопасные схемы.
const SAFE = /^(https?:|mailto:)/i;

export function ExternalLink({ url, children }: { url: string; children: ReactNode }) {
  const backend = useBackend();
  return (
    <a
      href={SAFE.test(url) ? url : "#"}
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
