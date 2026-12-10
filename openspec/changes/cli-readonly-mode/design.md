# Design: cli-readonly-mode

В `buildInvocation`, ветка `ModeReadOnly`: перед `--allowedTools` ставятся `"--permission-mode", "default"` — на том же месте, где в пишущих режимах стоит `"--permission-mode", "acceptEdits"`. Списки инструментов не меняются.

Тест сверяет список аргументов для всех режимов, обеих полос, с песочницей и без неё: флаг ровно один, значение — своё для режима.
