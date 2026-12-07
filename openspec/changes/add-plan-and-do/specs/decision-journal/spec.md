## MODIFIED Requirements

### Requirement: Содержимое строки журнала
Строка SHALL содержать: `run_id`, `task_id`, `repo` (абсолютный путь корня без символических ссылок), `class`, `entry_mode` (`run` или `do`), `slider`, `workflow` (`best_of_n`), `local_model`, `jobs`, `gate_mode`, `candidates_total`, `candidates_green`, `used_test_author`, `probes_total`, `probes_passed`, `judge_verdict`, `judge_rejected_green`, `used_repair`, `used_escalate`, `final_status`, `local_in_tokens`, `local_out_tokens`, `paid_calls` (вместе с вызовами планировщика), `wall_sec`, `started_at`, `updated_at`.

#### Scenario: Поля совпадают с отчётом
- **WHEN** `fibe run --class bugfix` с тремя кандидатами, из которых два зелёных, завершился `READY_FOR_REVIEW` с вердиктом `winner`
- **THEN** строка MUST содержать `class = bugfix`, `entry_mode = run`, `workflow = best_of_n`, `candidates_total = 3`, `candidates_green = 2`, `judge_verdict = winner`, `judge_rejected_green = false`, `final_status = READY_FOR_REVIEW`, а `slider`, `gate_mode`, `paid_calls`, `local_in_tokens`, `local_out_tokens`, `wall_sec` и `started_at` MUST совпадать с `report.json`

#### Scenario: Строка прогона `fibe do`
- **WHEN** прогон `fibe do` с `plan_paid_calls = 1` и `paid_calls = 1` в `report.json` завершился
- **THEN** строка MUST содержать `entry_mode = do` и `paid_calls = 2`
