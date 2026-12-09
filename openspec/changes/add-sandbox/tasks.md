## 1. Среда исполнения

- [ ] 1.1 Пакет `sandbox`: `Env`, `Info`, `Host`, `Options`, `NewContainer`, `ErrRuntime` (design §1)
- [ ] 1.2 `Container.Run`: команда рантайма, снятие контейнера при отмене и сроке, код 125 (design §2, §3)
- [ ] 1.3 `Container.Check` (design §4)

## 2. Гейт и конфиг

- [ ] 2.1 `gate.RunIn`, `gate.PreflightIn`; прежние функции — обёртки (design §5)
- [ ] 2.2 `config.SandboxConfig`: раздел только в общем конфиге, проверка `runtime` (design §9)

## 3. Исполнители

- [ ] 3.1 `executor.ExecRequest.Sandbox`; список инструментов `cli` в режиме песочницы (design §8)
- [ ] 3.2 `tools.Options.Sandbox`, `terminal` через среду; `native` передаёт среду запроса (design §7)

## 4. Прогон

- [ ] 4.1 `RunSpec.Sandbox`: проверка среды до стенда; среда в предполётном гейте, рое, `test_author`, зондах, repair и эскалации; `RunReport.Sandbox` (design §6)
- [ ] 4.2 `Engine.DoctorWith` с проверкой `sandbox` (design §10)
- [ ] 4.3 `bench.Options.Sandbox` (design §6)

## 5. CLI

- [ ] 5.1 Флаг `--sandbox` у `run`, `do`, `bench`, `doctor`; сборка среды из конфига; строка сводки (design §11)

## 6. Документы

- [ ] 6.1 README, `examples/*.yaml`, дизайн §5.14, `DECISIONS.md` D-039 (design §12)
