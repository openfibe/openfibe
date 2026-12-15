# Design

## Context

Зачем — в `proposal.md`. Что есть в коде:

- `scoutOf` (`internal/core/chat/agents.go`) берёт буквально `default_local`; негодный профиль даёт пустого `scout`, и `specs()` не объявляет `explore`.
- `Service.active` не спрашивает стенд, если в профиле задана модель: выключенный стенд виден только по сбою `explore`.
- `swarmUnavailable` знает о наборе инструментов, но не о профиле кандидатов и стенде. Прогон с неизвестным профилем отказывает уже после подтверждения (`run.resolveProfiles`).
- Конфиг с неизвестным `default_local` загружается намеренно (спека `stand-profiles`, «Профиля нет»), это не меняется.

## Goals / Non-Goals

**Goals:** один запрос готовности; типизированный ответ без готового текста; диалог не ждёт сеть.

**Non-Goals:** фоновый опрос стенда; правка конфига; изменение `Config.Mode`.

## Decisions

### 1. Профиль поиска

`scoutOf(cfg)` возвращает `scout` и причину. Годный профиль: `lane: free`, `kind: local_stand`, непустой `base_url`. Порядок: `default_local`, затем единственный годный. Запасной выбор не кладётся в `Config.Mode`: после подстановки проверка семейств при загрузке могла бы отказать всему конфигу, и чат перестал бы открываться.

### 2. Готовность — отдельный метод

`(*Service).Helpers(ctx, id) (Helpers, error)`, а не поле `State`: `Open` не должен ждать сеть. Замок диалога метод не берёт: иначе отправка сообщения ждала бы стенд.

```go
type HelperProblem string // "" — готов
const (
	HelperUnset       HelperProblem = "unset"       // не настроен: ни имени, ни профилей
	HelperNotChosen   HelperProblem = "not_chosen"  // default_local не годится, замены нет или их несколько
	HelperMissing     HelperProblem = "missing"     // профиля с таким именем нет
	HelperUnusable    HelperProblem = "unusable"    // не бесплатный local_stand с адресом
	HelperUnreachable HelperProblem = "unreachable" // стенд не отвечает
	HelperConfig      HelperProblem = "config"      // CheckRepoTrust отказал: недоверие или сбой git
	HelperProject     HelperProblem = "project"     // рой недоступен в проекте
)
type Helper struct { Profile, Address string; Problem HelperProblem; Detail string }
type Helpers struct {
	DefaultLocal   string        // как в конфиге
	DefaultProblem HelperProblem // "", unset, missing, unusable
	Explore, Swarm Helper
}
```

Поиск: `config` → профиль не выбран (`unset` или `not_chosen`) → стенд. `DefaultProblem` отдельно от `Explore.Problem`: поиск на запасном профиле готов, но окно должно знать, что не так с `default_local`.

Рой: в Plan готов. В Build по порядку: `config`; `swarmUnavailable` без `propose` → `project`; профиль кандидатов `Mode(slider).Local`, затем платный `Mode(slider).Paid` (планировщик нужен и у `cheap`): имени нет → `unset`, нет в конфиге → `missing`; `local_stand` без адреса → `unusable`; стенд. У кандидатов другого вида адрес не проверяется.

Ошибка загрузки конфига — ошибка метода: её показывает сам ход. `Detail` — английский текст ошибки ядра.

### 3. Проверка стенда

`run.CheckRepoTrust` до сети, затем `stand.Client.Probe` с общим сроком 5 с; срок — поле сервиса, тест ставит короткий. Адреса сравниваются без хвостового `/`: одинаковые — один запрос, разные — два параллельных. Результат не кэшируется: кнопка «Check again» должна видеть текущее состояние.

Альтернатива — помечать стенд недоступным по сбою `explore` — отвергнута: предупреждение пришло бы после того, как платная модель уже начала читать.

### 4. Окно

`HelpersNotice` в `Composer`, `role="status"`, класс `notice`. Видна только при платной модели (та же платность, что у пометки `paid`). Тексты английские, строит их окно. Метка `search` у моделей значит веб-поиск, поэтому здесь — «project search».

Причины — предложения; одинаковые предложения поиска и роя пишутся один раз:

| Когда | Текст |
|---|---|
| `unreachable` | The local model server `<address>` does not answer. Start it, then check again. |
| `missing`, профиль — `default_local`; `not_chosen` при `DefaultProblem` `missing` | default_local names `<x>`, but there is no such profile. |
| `not_chosen` при `unusable` | default_local names `<x>`, which is not a free local model server with an address. |
| `not_chosen` при `unset` | default_local is not set. |
| `not_chosen`, следом за причиной | There is no single local profile to use instead. |
| `missing`, другой профиль | The swarm needs the profile `<p>`, but there is no such profile. |
| `unusable` у роя | The swarm profile `<p>` has no server address. |
| `config`, `project` | `Detail` |

Если поиск взял запасной профиль при `DefaultProblem` `missing` или `unusable`, следом, если ещё не названо, — что не так с `default_local`, и «Project search uses `<y>` instead.»: рой бывает неготов по другой причине, и без этого запасной профиль читался бы заменой не тому.

Предупреждение есть, когда у поиска или роя есть причина, кроме `unset`. Одного `DefaultProblem` мало: в Plan с запасным профилем ничего не сломано.

Следствие, одно: неготов поиск — «The paid model reads the project itself.», неготов рой — «The swarm cannot start.», оба — «The paid model reads the project itself and the swarm cannot start.»

Кнопки: «Check again», «Hide», а для `missing`, `unusable`, `not_chosen` и при запасном профиле поиска — «Open Settings».

Запрос уходит по состоянию из события `session`, а не по клику: ядро читает режим, модель и переключатель само и до записи увидело бы прежние. Запросы нумеруются, применяется ответ только последнего.

У бесплатной модели запроса нет. Настройки закрывают диалог целиком, поэтому после них он запрашивает готовность как при открытии.

Скрытое — в памяти окна: проект → набор ключей причин. Ключ: причина, профиль, адрес; `Detail` — только у `config` и `project`, где он и есть причина. У ключа записано, называл ли его поиск. Предупреждение видно, если среди причин ответа есть нескрытая. Ответ убирает из набора причины, которых в нём нет: в Build любые, в Plan — только названные поиском. Ошибка запроса и бесплатная модель набора не трогают.

## Risks / Trade-offs

- [Лишний запрос `/v1/models` на каждый ход] → дешёвый, без генерации, до 5 с в стороне от хода.
- [Стенд упал посреди хода] → предупреждение появится в конце хода; сбой `explore` виден в ленте, как и раньше.
- [Стенд отвечает, но загружена другая модель] → не ловится; записано в «Чего не делаем».
