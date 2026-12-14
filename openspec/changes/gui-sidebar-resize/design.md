## Контекст

Левая панель — `<aside className="sidebar">` в `App.tsx`, CSS `.sidebar { flex: 0 0 240px }`. Вкладки — `nav.side-tabs`, кнопки `flex: 1` без `min-width: 0`: не влезающие подписи раздвигают строку за край панели.

## Решения

1. **Перенос подписей.** `.side-tabs { flex-wrap: wrap }`, кнопки `flex: 1 0 auto` — строка заполняется, лишнее уходит вниз; `white-space: nowrap` у кнопки, чтобы слово не рвалось.
2. **Ширина.** `App` держит `sidebarWidth` (по умолчанию 240), читает `ui_state` `sidebar_width` при монтировании; `clampWidth(w, window)` прижимает к `[180, min(600, window/2)]` (нижний предел важнее верхнего в очень узком окне). Ширина ставится `style={{ flexBasis: px }}` на `aside`.
3. **Разделитель** — `SidebarResizer({ width, onChange(w, commit) })`: `div role="separator" aria-orientation="vertical" aria-label="Resize sidebar" aria-valuenow/min/max tabIndex=0`.
   - мышь: `pointerdown` захватывает указатель (`setPointerCapture`), `pointermove` — `onChange(start + dx, false)`, `pointerup` — `onChange(…, true)`;
   - клавиши: ←/→ — ±16, Home/End — пределы, `commit = true`;
   - двойной щелчок — 240, `commit = true`.
   `App` на `commit` пишет `SetUIState("sidebar_width", w)`.
4. Разделитель — полоска 6 px поверх правой границы панели (`cursor: col-resize`), при наведении и фокусе подсвечивается `--accent`.

## Риски

- `setPointerCapture` в jsdom нет — вызов под проверкой наличия.
- Окно, ставшее уже, не меняет сохранённую ширину: она прижимается при показе (`clampWidth` на каждом рендере), в `ui_state` остаётся прежняя.
