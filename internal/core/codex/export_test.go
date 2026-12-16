package codex

// StrictSchemaForTest — экспорт strictSchema для внешнего теста: схема ревьюера
// приходит из review, а review зовёт stand, который теперь зовёт codex (5.1).

func StrictSchemaForTest(raw string) (string, error) { return strictSchema(raw) }
