## Context

`ChangesSince` (`gitx.go`) выполняет `git add -A` в рабочей копии и разбирает `git diff --cached --name-status`. Дальше файлы читаются с диска.

`RunBlindProbes` (`selector.go`) читает каждый `Added`-путь по шаблону зонда `os.ReadFile`. Ошибка чтения — ошибка сбора, `run` пишет её в `probes_unavailable` и вызывает судью без матрицы.

`testauthor.runAttempt` отбрасывает путь, если `os.Lstat` вернул ошибку или файл не обычный, а принятые пути позже читает `os.ReadFile`.

## Goals / Non-Goals

**Goals:** три правки из proposal.

**Non-Goals:** бит исполнения; ссылки в файлах базы (это правки базы, обрабатываются как прежде); защита от агента, который сам меняет индекс своей рабочей копии после `git add -A`.

## Decisions

1. **`var ErrNotRegularFile = errors.New("путь в индексе не является обычным файлом")`** и **`func (w *Workspace) ReadStaged(ctx context.Context, rel string) ([]byte, error)`** в `gitx.go`.
   - `git ls-files --stage -z -- :(literal)<rel>`: магия pathspec в путях агента отключена.
   - Пустой вывод или режим не `100644`/`100755` — `fmt.Errorf("%s: %w", rel, ErrNotRegularFile)`.
   - Иначе `git cat-file blob <sha>`, `stdout` — содержимое.
   - Ошибка git — `fmt.Errorf("чтение %s из индекса: %w (%s)", …)`.
   - Для `IsolatedSnapshot` — ошибка, как у `ChangesSince`.
2. **`test_author`.** Цикл по `changes.Added` выглядит так:
   - путь не тестовый (`!isNewTestPath`) — в `ignored`;
   - иначе `data, err := ws.ReadStaged(ctx, rel)`;
   - `errors.Is(err, gitx.ErrNotRegularFile)` — в `ignored`;
   - другая ошибка — `a.DurationSec` и `return a, fmt.Errorf("чтение нового файла %s: %w", rel, err)`;
   - иначе путь в `a.Files`, `data` в `fileMap`.

   Отдельный цикл `os.ReadFile` и проверка `Lstat` удаляются.
3. **Зонды.** В сборе `rawProbes`:
   - `data, err := probeWS.ReadStaged(ctx, rel)`;
   - `ErrNotRegularFile` — `pm.SkippedFiles = append(pm.SkippedFiles, rel)`, затем `continue`;
   - другая ошибка — `return nil, fmt.Errorf("чтение нового зонда %s: %w", rel, err)`, как прежде.

   Если все зонды пропущены, `rawProbes` пуст: функция возвращает `pm` с `SkippedFiles` и без `FileNames`, как прежде без зондов. `SkippedFiles` после сборки сортируется `sort.Strings`.
4. **Промпт.** После правила «Не запускай git commit.» — строка «- Не создавай символические ссылки.».

## Risks / Trade-offs

- [Два процесса git на каждый новый файл] → у агента единицы файлов; гейт стоит на порядки дороже.
