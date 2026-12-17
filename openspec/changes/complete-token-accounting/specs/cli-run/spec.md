# Spec Delta

## ADDED Requirements

### Requirement: Детализация расхода прогона

События и report.json SHALL отражать единый накопленный расход по агентам, моделям и Paid/Free для planner, test_author, candidate, critic, judge, probe_author, repair, escalation и reviewers. Счётчики обращений к модели и запусков инструментов независимы от Calls, PaidCalls и local_in_tokens/local_out_tokens.

#### Scenario: Параллельные агенты

- **WHEN** два бесплатных кандидата одной модели потратили 7 и 9 входных, платный судья другой модели 4
- **THEN** последнее событие и отчёт дают 16 Free и 4 Paid, сумма по моделям и исполнителям равна 20

#### Scenario: Повтор внутри агента

- **WHEN** один агент отправил три запроса и дважды исполнил инструмент
- **THEN** Calls увеличен на один, обращения на три, инструменты на два
