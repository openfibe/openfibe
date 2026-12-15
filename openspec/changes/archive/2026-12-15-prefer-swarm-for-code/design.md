# Дизайн

## Context

Системный промпт диалога собирает `systemPrompt(turnModel)` (`internal/core/chat/request.go`), он общий для Claude и моделей по API. В нём уже есть `paidReadingPrompt`: платному оркестратору с доступным поиском. Рой объявлен ходу, когда `turnModel.swarm == ""`; у проекта без набора — вторым видом (`swarmToolchain`).

## Goals / Non-Goals

Цель — чтобы обычный код с проверяемым результатом писал рой, а кандидаты не тратили очередь на проверки, которые всё равно оборвутся. Не цель — запретить платной модели писать код и запускать рой без подтверждения.

## Decisions

### 1. Указание о коде
`paidCodePrompt` рядом с `paidReadingPrompt`; условие — `profile.Lane == paid` и `m.swarm == ""`. Отдельно от указания о чтении: рой бывает доступен без поиска и наоборот. Текст прямо говорит, что он важнее общего «do the task to the end: edit the files» из `basePrompt`, иначе два указания спорят.

Текст (английский, уходит модели):

> Writing costs: your own code is paid, while most of the swarm's code is written on a local model and the project's tests check it. When the task changes behavior that a test can check, propose it with start_swarm, even if the code is small; this comes before doing the task to the end yourself. Do it yourself only when: the edit changes one or two existing lines and you already know the place (a new function, method or branch is not such an edit, however short); no test can check it (texts, settings, comments); the task is only about tests; existing tests must change together with the behavior, because the swarm keeps them frozen; it continues uncommitted changes, because the swarm starts from the last commit; the user or the repository instructions ask you to do it here; or the user declined the swarm for this task or start_swarm returned an error that a corrected call cannot fix.

Готовность стенда в условие не входит: её проверка — запрос к сети на каждом ходе. О неотвечающем стенде пользователя предупреждает полоса над полем ввода (`warn-unavailable-helpers`), а прогон, остановленный на пробе проекта, ждёт пользователя на карточке: модель за него не берётся, иначе работа сделалась бы дважды.

### 2. Описания `start_swarm`
Общая часть (`startSwarmSpec.Description`) меняется одна, вторая собирается из неё. Правило о тестах — там же, а не в промпте: оно нужно и бесплатному оркестратору.

### 3. `commands`
Сопоставление по словам остаётся (`commandAllowed`): запись `make test` разрешает `make test T=…`. Для Maven это `./mvnw -B test` — та же команда, что и полная проверка, поэтому описание прямо разрешает такую запись: иначе модель могла бы не вписать ничего. Параметр `-Dtest=…` — одно слово, записать его началом нельзя. Такая запись пускает и весь набор тестов; от этого удерживает текст из п. 4.

Набор с перечисленными именами тестов, уже сохранённый в проекте, сам не меняется: его правят в настройках, раздел «Toolchain».

### 4. Долгая проверка
`run` берёт наибольшую длительность гейта на базе до кандидатов (предполётный и с принятыми тестами автора) и отдаёт её рою (каждый прогон меряет свою базу заново), рой — в `ExecRequest.CheckDuration`. Текст добавляет `native`: только он знает свой срок команды. У `cli` свои инструменты и сроки, ему поле ничего не меняет.

### 5. Отклонено
- Запретить кандидату команду, равную `check`: в живом наборе `check` и `commands` записаны по-разному (`./mvnw -B test` и `make check`), сравнение их не узнает; а у быстрой проверки запрет вреден.
- Увеличить срок команды до длительности проверки: при `serial` каждая такая команда держит очередь, и гейт потом повторяет ту же работу.
- Считать объём кода или спрашивать отдельную модель, отдавать ли задачу: лишний вызов ради решения, которое и так подтверждает пользователь.

## Risks / Trade-offs

- [Модель не послушает] → меряется вживую до и после на одних и тех же задачах (задача 3.2); не помогло — вернуться к тексту.
- [Рой предлагается на мелочь, и пользователь ждёт 20 минут] → перечень исключений и отказ одной кнопкой; после отказа модель делает сама.
- [Без просьбы о тестах их окажется мало] → задача требует примеров входа и результата, по ним пишет `test_author`.
