## 1. Среда исполнения

- [x] 1.1 Пакет `sandbox`: `Env`, `Info`, `Host`, `Options`, `NewContainer`, `ErrRuntime` (design §1)
- [x] 1.2 `Container.Run`: команда рантайма, снятие контейнера при отмене и сроке, код 125 (design §2, §3)
- [x] 1.3 `Container.Check` (design §4)

## 2. Гейт и конфиг

- [x] 2.1 `gate.RunIn`, `gate.PreflightIn`; прежние функции — обёртки (design §5)
- [x] 2.2 `config.SandboxConfig`: раздел только в общем конфиге, проверка `runtime` (design §9)

## 3. Исполнители

- [x] 3.1 `executor.ExecRequest.Sandbox`; список инструментов `cli` в режиме песочницы (design §8)
- [x] 3.2 `tools.Options.Sandbox`, `terminal` через среду; `native` передаёт среду запроса (design §7)

## 4. Прогон

- [x] 4.1 `RunSpec.Sandbox`: проверка среды до стенда; среда в предполётном гейте, рое, `test_author`, зондах, repair и эскалации; `RunReport.Sandbox` (design §6)
- [x] 4.2 `Engine.DoctorWith` с проверкой `sandbox` (design §10)
- [x] 4.3 `bench.Options.Sandbox` (design §6)

## 5. CLI

- [x] 5.1 Флаг `--sandbox` у `run`, `do`, `bench`, `doctor`; сборка среды из конфига; строка сводки (design §11)

## 6. Правки по ревью `8d536ab`

- [x] 6.1 `Container.Run`: записи `.git` каталога команды только на чтение, созданные командой — удаляются (design §13)
- [x] 6.2 `Container.Run`: пустые переменные прокси, `--http-proxy=false` у podman; результат команды не подменяется ошибкой срока (design §2, §3)
- [x] 6.3 Исполнитель `cli` в песочнице без `Bash(rg *)` и `Bash(sed -n *)` (design §8)
- [x] 6.4 Файл зонда не пишется по пути со ссылкой: ячейка `fail` (design §14)

## 7. Правки по ревью `334a16e`

- [x] 7.1 `Container.Run`: заражённая рабочая копия — в карантин, `ErrTainted`; выборочного удаления нет (design §13)
- [x] 7.2 Ошибка заражения не глотается: `gate.RunIn`, `terminal` и `Set.Tainted`, `native.Executor`, ячейки зондов (design §13)
- [x] 7.3 `gate.DQSandboxTainted`: дисквалификация кандидата в `swarm` (design §13)
- [x] 7.4 `DoctorWith` с песочницей — гейт во временной рабочей копии `HEAD` (design §10)
- [x] 7.5 Исполнитель `cli` в песочнице без `Bash(gofmt *)` (design §8)

## 8. Правки по ревью `1c143e8`

- [x] 8.1 Карантин внутрь каталога `.git` обёртки, уборка с возвратом прав, `Options.RemoveQuarantine`, путь остатка в ошибке заражения (design §13 шаг 3)
- [x] 8.2 `swarm`: текст ошибки заражения в `GateOutput` кандидата (design §13)

## 9. Правки по ревью `a40d510`

- [ ] 9.1 Копия, которую не удалось увести, очищается на месте и закрывается правами `0000`; текст ошибки (design §13 шаг 3, «Увести не удалось»)

## 10. Документы

- [ ] 10.1 README, `examples/*.yaml`, дизайн §5.14, `DECISIONS.md` D-039 (design §12)
