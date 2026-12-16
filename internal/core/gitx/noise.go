package gitx

// noiseDirs — каталоги зависимостей и кэшей. Вне репозитория git правил игнорирования
// нет, и без этого списка они попали бы в дерево, снимки и первый коммит. Каталогов
// вроде build и vendor здесь нет: там бывают свои исходники.
var noiseDirs = []string{"node_modules", ".venv", "venv", "__pycache__", ".tox", ".mypy_cache", ".pytest_cache", ".gradle", ".next"}

// NoiseDirs — копия списка каталогов зависимостей и кэшей.
func NoiseDirs() []string { return append([]string(nil), noiseDirs...) }

// IsNoiseDir — name — каталог зависимостей или кэша.
func IsNoiseDir(name string) bool {
	for _, n := range noiseDirs {
		if n == name {
			return true
		}
	}
	return false
}
