# Design: local-lane-edges

## §1. `config.readLayer`

- `runsClaude` истинно и для `KindCLITemplate`, если `strings.EqualFold(filepath.Base(prof.Program), "claude")`. Текст ошибки прежний.
- Для профиля с непустым `base_url` (любой `kind`) — `url.Parse`:
  - ошибка разбора, схема не `http` и не `https` или пустой хост: `profile <имя>: base_url is not a valid http or https URL`. Исходная ошибка не подставляется: в её тексте есть сам адрес;
  - `u.User != nil`: `profile <имя>: base_url must not contain a user name or password, it would show up in reports and in the process list`.

Проверка адреса — после проверки `executor` и до проверки полосы.

## §2. Сохранённый вход

`buildInvocation`, ветка `KindLocalStand`: в список пар добавляется `CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST` = `1`, в `standBlankEnv` — `CLAUDE_CODE_HOST_CREDS_FILE`. Обе идут, как остальные, и в окружение, и в `--settings`. Платная полоса не меняется: там вход пользователя и нужен.

## §3. `CLIExecutor.Run`

До сборки аргументов: `KindLocalStand` и `strings.TrimSpace(BaseURL) == ""` — ошибка `cli executor: profile has no base_url`, процесс не запускается. Профиль со своей `program` — не исключение.
