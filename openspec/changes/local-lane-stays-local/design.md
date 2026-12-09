# Design: local-lane-stays-local

## §1. Адрес стенда у `claude --bare`

`internal/core/executor/executor.go`, ветка `KindLocalStand` в `buildInvocation`. Переменные собираются один раз, списком пар «имя, значение», в порядке:

1. как сейчас: `ANTHROPIC_BASE_URL` (без завершающих `/`), `ANTHROPIC_API_KEY=local`, `ANTHROPIC_MODEL`, `ANTHROPIC_DEFAULT_OPUS_MODEL`, `ANTHROPIC_DEFAULT_SONNET_MODEL`, `ANTHROPIC_DEFAULT_HAIKU_MODEL`, `CLAUDE_CODE_SUBAGENT_MODEL`, `CLAUDE_CODE_MAX_CONTEXT_TOKENS`;
2. с пустым значением — список уровня пакета `standBlankEnv`: `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_CUSTOM_HEADERS`, `ANTHROPIC_UNIX_SOCKET`, `CLAUDE_CODE_USE_BEDROCK`, `CLAUDE_CODE_USE_VERTEX`, `CLAUDE_CODE_USE_FOUNDRY`, `CLAUDE_CODE_USE_MANTLE`, `CLAUDE_CODE_USE_ANTHROPIC_AWS`, `CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD`, `CLAUDE_CODE_USE_GATEWAY`.

Все пары идут:

- в окружение процесса (после `os.Environ()`: у повторённой переменной действует последнее значение);
- во флаг `--settings` со значением `{"env":{…}}` (`json.Marshal` от `map[string]map[string]string`), одним аргументом, до `--output-format`.

`--setting-sources` из change `sandbox-repo-trust` не меняется. Ветка платной полосы не меняется.

Проверено на `claude` 2.1.322 с заглушками: без флага переключатели Bedrock, Vertex, Foundry, Mantle, AWS и Google Cloud и `env` в настройках пользователя и репозитория уводят запросы со стенда, с флагом все запросы приходят на стенд. То же вместе с `--setting-sources user`, когда `ANTHROPIC_BASE_URL` задан в настройках пользователя: флаг сильнее. `CLAUDE_CODE_USE_GATEWAY` и сам по себе запросов не увёл, гасится на всякий случай; `ANTHROPIC_UNIX_SOCKET` флагом не гасится, поэтому нужен и пустой в окружении.

Change идёт после `sandbox-repo-trust`: «прежние» аргументы платной полосы — те, что останутся после него.

## §2. Полоса профиля

`internal/core/config/config.go`, `readLayer`, в цикле по профилям (профиль слоя заменяет профиль целиком, поэтому проверка слоя достаточна):

- `paid := prof.Kind != KindLocalStand && !(prof.Kind == KindCLITemplate && prof.Program != "")` — профиль запускает `claude` пользователя;
- `lane` пуст: `free` у `local_stand`, иначе `paid`; значение записывается в профиль слоя;
- `lane` не `free` и не `paid` — `profile %s: unknown lane %q (allowed: free, paid)`;
- `paid` и `lane: free` — `profile %s: kind %q runs the claude CLI on your paid account, lane must be paid`.

Порядок: проверки `executor` идут первыми, как сейчас.

## §3. `default_local`

`Load`, после слияния слоёв и заполнения имён: если `merged.DefaultLocal` не пуст, такой профиль есть и его `Lane` — `paid`, вернуть `load config: default_local %s is in the paid lane, the local lane must be free`. Отсутствующий профиль — не ошибка загрузки, как сейчас: о нём скажет прогон.

## §4. Тесты

`claude` не запускается: аргументы и окружение проверяются через `buildInvocation`, переменные пользователя — `t.Setenv`. Конфиг — файлы во временном каталоге; `examples/*.yaml` загружаются без ошибки.
