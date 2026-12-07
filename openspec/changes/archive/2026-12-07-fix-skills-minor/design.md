## Context

`Parse` (`skills.go`) делит файл на строки и требует `lines[0] == "---"`. `ShellCmds` считается `shellRe.FindAllString(body, -1)`, а `renderSkill` заменяет все совпадения `shellRe` в теле. `cmdSkills` не проверяет `fs.NArg()`.

## Goals / Non-Goals

**Goals:** правки из proposal.

**Non-Goals:** полная разметка CommonMark (отступы в 4 пробела как блок кода, вложенные ограждения); след исполненных вставок у скилла, пропущенного по лимиту; тесты срока и группы процессов `DefaultShell` (у истёкшего срока и ненулевого кода один путь ошибки в `renderSkill`, ненулевой код уже покрыт).

## Decisions

1. **BOM.** В начале `Parse`: `data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))`.
2. **`replaceShell(body string, fn func(match, cmd string) string) string`** в `skills.go`. Тело идёт по строкам (`strings.SplitAfter(body, "\n")`), состояние `inFence`. Строка, у которой после `strings.TrimLeft(line, " \t")` префикс ` ``` ` или `~~~`, вне блока открывает его и запоминает вид ограждения (`fence`), внутри блока закрывает его только при том же виде; такая строка копируется как есть. Незакрытый блок тянется до конца тела. Вне блока к строке применяется `shellRe.ReplaceAllStringFunc` с вызовом `fn`, внутри блока строка копируется как есть.
   - `ShellCmds` — число вызовов `fn` при `replaceShell(body, …)`, которая возвращает `match` без изменений.
   - `renderSkill` использует `replaceShell` вместо `shellRe.ReplaceAllStringFunc`.
3. **`fibe skills`.** После `fs.Parse`: `if fs.NArg() > 0 { fmt.Fprintf(stderr, "fibe skills: лишние аргументы: %s\n", …); return 2 }`.
4. **Документы.** Сценарий «Команда упала» — в дельте. В §5.3 дизайна (абзац «В v1a MVP (D-023)») — предложения: «Разрешение `allow_shell` действует только для скиллов глобального корня `~/.claude/skills`: одноимённый скилл репозитория получает заглушку. Вставки внутри огороженных блоков кода остаются текстом.»
