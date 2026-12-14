## 1. Требование

- [x] 1.1 Дельта `add-gui/specs/desktop-app/spec.md`: требование «Левая панель» со сценариями «Узкая панель», «Перетаскивание края», «Стрелки», «Home и End», «Пределы», «Перезапуск», «Окно стало уже», «Негодная ширина», «Сброс»; `openspec validate add-gui --strict` и `gui-sidebar-resize --strict`

## 2. Окно (`gui/frontend`)

- [x] 2.1 Тесты сначала:
  - `components/SidebarResizer.test.tsx`: перетаскивание меняет ширину и фиксирует её в конце; стрелки ±16, Home/End — пределы; двойной щелчок — 240; `aria-valuenow`;
  - `sidebar.test.tsx`: ширина из `ui_state` применяется к панели и прижимается к пределам; изменение пишется в `ui_state` `sidebar_width`; негодная — 240 (перенос подписей — CSS, решение 6)
- [x] 2.2 `SidebarResizer`, `clampWidth`, `App` (ширина, чтение и запись), `style.css` (перенос, разделитель)

## 3. Проверка

- [x] 3.1 Гейт: `scripts/check-gui.sh`, `go build ./... && go vet ./... && go test -count=1 ./...`, `openspec validate --strict` обоих change'ей
