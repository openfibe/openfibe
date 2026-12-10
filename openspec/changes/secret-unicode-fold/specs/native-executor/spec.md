## MODIFIED Requirements

### Requirement: Файлы секретов
`read_file` и `edit_file` SHALL отказывать с текстом `секрет` для файла, имя которого без учёта регистра, в том числе регистра Unicode (`ſ` — это `s`), — `.env` или начинается с `.env.`, оканчивается на `.pem` или `.key` либо начинается с `id_rsa`, `id_ed25519`, `id_ecdsa`; `grep` и `glob` SHALL такие файлы пропускать (дизайн §5.14).

#### Scenario: Чтение секрета
- **WHEN** в корне есть `.env` с текстом `TOKEN=abc` и `cfg/.env.local`
- **THEN** `read_file` обоих MUST иметь признак ошибки с текстом `секрет`, `grep` с шаблоном `TOKEN` MUST вернуть `совпадений нет`, а `glob` с шаблоном `**/.env*` — `файлов нет`

#### Scenario: Регистр имени секрета
- **WHEN** в корне есть `.ENV` и `keys/SERVER.PEM`
- **THEN** `read_file` обоих MUST иметь признак ошибки с текстом `секрет`

#### Scenario: Правка секрета
- **WHEN** в корне есть `.env` с текстом `TOKEN=abc`, и `edit_file` вызван с путём `.env`
- **THEN** результат MUST иметь признак ошибки с текстом `секрет`, а `.env` MUST остаться прежним

#### Scenario: Буква `ſ` в имени секрета
- **WHEN** в корне есть `id_rſa` и `ID_ECDſA.pub`
- **THEN** `read_file` и `edit_file` обоих и команда `cat id_rſa` в `terminal` MUST вернуть ошибку с текстом `секрет`, инструмент `grep` MUST их пропустить, а `glob` с шаблоном `*` MUST NOT их назвать
