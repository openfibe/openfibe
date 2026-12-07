## Context

`executor.Executor` — граница ядра с агентным циклом (`Run(ctx, ExecRequest) (ExecResult, error)`); `CLIExecutor` получает инструменты от `claude -p`, а их ограничения — флагами `--allowedTools`/`--disallowedTools` (`executor.go`, `buildInvocation`). Режимы — `executor.ModeImplement`, `ModeTestOnly`, `ModeReadOnly`. Запуск внешних процессов с группой процессов и сроком — `proc.Run(ctx, dir, env, stdin, grace, name, args...)` (`proc.Result{Stdout, Stderr, ExitCode, TimedOut}`).

## Goals / Non-Goals

**Goals:** набор инструментов из proposal — детерминированный, без сети, проверяемый на `t.TempDir()`.

**Non-Goals:** запрет чтения секретов через `terminal`; агентный цикл и HTTP-клиент (`add-native-executor`); `invoke_skill` и конденсация контекста; ограничение путей в аргументах `terminal` (как и у `CLIExecutor`, `cat ../x` не перехватывается — изоляция запуска в контейнере/песочнице, дизайн §5.14); номера строк в `read_file`; разбор кавычек шелла при проверке белого списка (проверяются только первые одно-два слова и флаги).

## Decisions

1. **API пакета `internal/core/native/tools`:**
   ```go
   type Spec struct {
       Name        string          `json:"name"`
       Description string          `json:"description"`
       InputSchema json.RawMessage `json:"input_schema"`
   }
   type Result struct {
       Content string // текст для модели
       IsError bool   // ошибка инструмента — модель видит её и продолжает
       Done    bool   // attempt_completion: Content — итог агента
   }
   type Options struct {
       Root            string        // корень рабочей копии (существующий каталог)
       Mode            executor.Mode // readonly — без write_file/edit_file
       TerminalTimeout time.Duration // 0 — 2 минуты
       MaxOutput       int           // 0 — 30000 байт
       Allow           []string      // nil — белый список режима; запись "go" или "git diff"
   }
   func New(opts Options) (*Set, error) // Root → абсолютный путь и EvalSymlinks; не каталог — ошибка
   func (s *Set) Specs() []Spec
   func (s *Set) Exec(ctx context.Context, name string, input json.RawMessage) Result
   ```
   Входы инструментов: `read_file {path, offset?, limit?}`, `write_file {path, content}`, `edit_file {path, old_string, new_string, replace_all?}`, `grep {pattern, path?, glob?}`, `glob {pattern}`, `terminal {command}`, `attempt_completion {result}`. Схемы — JSON Schema `object` с `required`. Ошибка `json.Unmarshal` (с `DisallowUnknownFields` не нужен) — `некорректный вход <имя>: <ошибка>`.
2. **Разрешение пути** `resolve(p string, write bool) (abs string, err error)`: относительный — от корня; `filepath.Clean`; `filepath.Rel(root, abs)` начинается с `..` — `вне рабочей копии`. Затем находится самый глубокий существующий предок (сам путь, если есть), `filepath.EvalSymlinks` его — снова проверка «внутри корня». Для записи: `os.Lstat(abs)` — символическая ссылка → ошибка `символическая ссылка`. Корень хранится после `EvalSymlinks` (на macOS `/var` → `/private/var`).
   *(fix1, ревью d5a3ba2)* Запрет `.git` проверяется по **разрешённому** пути: `filepath.Rel(root, resolved)`, и если любой его компонент `strings.EqualFold(c, ".git")` — ошибка `запись в .git запрещена` (ловит ссылку `g -> .git`, `.GIT/config` на нечувствительной к регистру ФС macOS, вложенный `sub/.git`, абсолютный путь в форме корня «как задан»). Абсолютный путь проверяется на вхождение в корень в любой из двух форм (`rootRaw` или `root`), дальше — как прежде.
3. **`edit_file`:** `strings.Count(text, old)`: 1 — замена; >1 — при `replace_all` `strings.ReplaceAll`, иначе `неоднозначн`; 0 — нечёткий поиск: строки `old` (после `strings.Split(strings.TrimRight(old, "\n"), "\n")`) сравниваются с окнами строк файла по `strings.TrimSpace`; ровно одно окно — оно заменяется строками `new_string` (после того же `TrimRight` перевода строки; хвостовой перевод строки файла сохраняется); 0 — `не найден`, >1 — `неоднозначн`. Пустой `old_string` — ошибка. Права файла сохраняются.
4. **`grep`/`glob`:** обход `filepath.WalkDir` от корня (для `grep` — от `path`), каталог `.git` — `SkipDir`, символические ссылки не обходятся (`WalkDir` их не раскрывает); пути в выводе — относительные со слэшами. `grep`: файлы больше 1 МиБ и с `0` в первых 8000 байтах пропускаются; фильтр `glob` — `path.Match` по базовому имени; более 200 совпадений — первые 200 и строка `[совпадений больше 200]`; нет совпадений — текст `совпадений нет` без признака ошибки. `glob`: шаблон разбивается по `/`, сегмент `**` совпадает с нулём и более каталогов, прочие — `path.Match`; нет файлов — `файлов нет`.
5. **`terminal`:** проверка `strings.ContainsAny(cmd, ";&|`><\n")` или `strings.Contains(cmd, "$(")` — `композиция команд запрещена`. *(fix1, ревью d5a3ba2)* Затем слово с любым из `'`, `"`, `\`, `$` — ошибка `кавычки и подстановки шелла не поддерживаются` (`sh -c` раскрывал `'-delete'`, `-de\lete`, `${IFS}` и выполнял подстановки в `${…}`, обходя проверку слов). Слова — `strings.Fields`; запись белого списка из одного слова совпадает с первым словом, из двух — с первыми двумя. Белый список `implement`/`test_only`: `go`, `gofmt`, `ls`, `cat`, `grep`, `rg`, `find`, `head`, `tail`, `wc`, `git diff`, `git status`, `git log`, `git show` (по образцу `CLIExecutor`; `sed -n` не включён — `sed` с командой `w` пишет файлы, для чтения есть `read_file`); `readonly` — `ls`, `cat`, `git diff`, `git status`, как у `CLIExecutor`. Опасные флаги: у `find` — слова `-exec`, `-execdir`, `-ok`, `-okdir`, `-delete`, `-fprint`, `-fprint0`, `-fprintf`, `-fls`; у `rg` — слово с префиксом `--pre` или *(fix1)* `--hostname-bin`; у `git` — слово с префиксом `--output`. Исполнение *(fix1)* — **без шелла**: `proc.Run(ctx(срок), root, env+GIT_PAGER=cat+PAGER=cat, nil, proc.DefaultGracePeriod, words[0], words[1:]...)` (шаблоны `*` не раскрываются — для поиска файлов есть `glob`); программа не запустилась (ошибка `proc.Run` без кода выхода процесса: `ExitCode ≤ 0`, не срок и не отмена) — ошибка `запуск <имя>: <ошибка>`; итог — `exit=<код>\n` + stdout + stderr; `TimedOut` — ошибка `срок <N> истёк` с уже полученным выводом; отмена `ctx` — ошибка `прервано`.
6. **Обрезка** `truncate(s string, max int) string`: длиннее `max` байт — первые `max` байт, откат к началу руны (`utf8.RuneStart`), затем `\n[вывод обрезан: <len(обрезка)> байт из <len(s)>]`. Применяется к `Content` любого результата в `Exec`.
7. **Режим `readonly`:** `Specs()` без `write_file` и `edit_file`; их вызов — `инструмент <имя> недоступен в режиме readonly`.
8. **Секреты** `isSecret(name string) bool` по базовому имени *(fix1)* в нижнем регистре (`strings.ToLower`; на macOS `.ENV` — тот же файл, что `.env`): `.env`, префикс `.env.`, суффиксы `.pem`/`.key`, префиксы `id_rsa`/`id_ed25519`/`id_ecdsa`. `read_file` и *(ревью 47beb35)* `edit_file` — ошибка `секрет`; `grep`/`glob` пропускают. `terminal` (`cat .env`) не перехватывается — как и у `CLIExecutor`; follow-up для обоих исполнителей.
9. **`read_file`:** каталог или несуществующий путь — ошибка; `offset` за концом — пустой результат; `limit` ≤ 0 — до конца файла.
10. *(fix1)* **Только обычные файлы:** `read_file` и `edit_file` после `resolve` делают `os.Stat(resolved)` и при `!Mode().IsRegular()` отказывают (`не обычный файл`) до открытия — именованный канал иначе вешает цикл навсегда. `grep` пропускает записи `WalkDir` с `!d.Type().IsRegular()` (ссылки, каналы, устройства).
11. *(fix1)* **`write_file` без `content`:** поле разбирается в `*string`; `nil` — ошибка `не задан content` (иначе файл молча обнуляется).
12. *(ревью 47beb35)* **`edit_file` без `new_string`:** так же `*string`; `nil` — ошибка `не задан new_string`, удаление фрагмента — явная пустая строка.

## Risks / Trade-offs

- [Белый список проверяет только начало команды] → `go run`/`go test` и так исполняют произвольный код агента; список защищает от случайных разрушительных команд и обхода через композицию, а не от злонамеренного агента — та же граница, что у `CLIExecutor`.
- [Гонка «проверка пути → запись» с подменой каталога ссылкой] → агентный цикл последовательный: между проверкой и записью другой инструмент не работает; фоновые процессы `terminal` убиваются по сроку вместе с группой.
