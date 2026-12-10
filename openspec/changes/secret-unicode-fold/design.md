# Design: secret-unicode-fold

`isSecret`: вместо `strings.ToLower(name)` — `strings.ToLower(strings.ToUpper(name))`. `ToUpper` переводит `ſ` в `S`, `ToLower` — в `s`; знак кельвина по-прежнему сводится к `k`. Шаблоны имён и вызовы `isSecret` не меняются.

Не `strings.EqualFold`: сравниваются приставки и окончания, а не имя целиком.
