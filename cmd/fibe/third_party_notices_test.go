package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// Сторожевой тест уведомлений сторонних лицензий (D-035 follow-up 2): каждый модуль
// из require в go.mod назван в THIRD_PARTY_NOTICES.md с той же версией, а его тексты
// лицензий лежат в third_party/licenses/<модуль>/. Обновил зависимость — перегенерируй:
// scripts/third-party-notices.sh.

// tpnModule — строка require из go.mod.
type tpnModule struct{ path, version string }

// tpnRequires читает require-строки go.mod (блочные и однострочные).
func tpnRequires(t *testing.T, root string) []tpnModule {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	var mods []tpnModule
	inBlock := false
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if i := strings.Index(line, "//"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		switch {
		case line == "require (":
			inBlock = true
			continue
		case line == ")":
			inBlock = false
			continue
		case strings.HasPrefix(line, "require "):
			line = strings.TrimPrefix(line, "require ")
		case !inBlock:
			continue
		}
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		mods = append(mods, tpnModule{path: f[0], version: f[1]})
	}
	if len(mods) == 0 {
		t.Fatal("в go.mod не найдено ни одной строки require")
	}
	return mods
}

// tpnLicenseDirs — каталоги под third_party/licenses, в которых есть файлы
// (пути от этого каталога, через «/»).
func tpnLicenseDirs(t *testing.T, base string) map[string][]string {
	t.Helper()
	dirs := map[string][]string{}
	err := filepath.WalkDir(base, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(base, filepath.Dir(p))
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		dirs[rel] = append(dirs[rel], d.Name())
		return nil
	})
	if err != nil {
		t.Fatalf("обход %s: %v", base, err)
	}
	return dirs
}

// tpnHasLicense — среди файлов каталога есть непустой текст лицензии.
func tpnHasLicense(t *testing.T, dir string, names []string) bool {
	t.Helper()
	for _, n := range names {
		up := strings.ToUpper(n)
		if !strings.HasPrefix(up, "LICENSE") && !strings.HasPrefix(up, "LICENCE") && !strings.HasPrefix(up, "COPYING") {
			continue
		}
		if st, err := os.Stat(filepath.Join(dir, n)); err == nil && st.Size() > 0 {
			return true
		}
	}
	return false
}

func TestThirdPartyNoticesCoverGoMod(t *testing.T) {
	root := filepath.Join("..", "..")
	mods := tpnRequires(t, root)

	raw, err := os.ReadFile(filepath.Join(root, "THIRD_PARTY_NOTICES.md"))
	if err != nil {
		t.Fatalf("нет файла уведомлений: %v", err)
	}
	notices := string(raw)

	base := filepath.Join(root, "third_party", "licenses")
	dirs := tpnLicenseDirs(t, base)

	want := map[string]bool{"go": true}
	for _, m := range mods {
		want[m.path] = true
		row := "| `" + m.path + "` | " + m.version + " |"
		if !strings.Contains(notices, row) {
			t.Errorf("в THIRD_PARTY_NOTICES.md нет строки %q", row)
		}
		names, ok := dirs[m.path]
		if !ok {
			t.Errorf("нет каталога third_party/licenses/%s", m.path)
			continue
		}
		if !tpnHasLicense(t, filepath.Join(base, filepath.FromSlash(m.path)), names) {
			t.Errorf("в third_party/licenses/%s нет текста лицензии: %v", m.path, names)
		}
	}

	// Стандартная библиотека и рантайм Go тоже входят в бинарник.
	if !tpnHasLicense(t, filepath.Join(base, "go"), dirs["go"]) {
		t.Errorf("нет текста лицензии Go в third_party/licenses/go: %v", dirs["go"])
	}
	if !strings.Contains(notices, "| Go standard library and runtime |") {
		t.Error("в THIRD_PARTY_NOTICES.md нет строки о стандартной библиотеке Go")
	}

	// Устаревшее: каталоги и строки таблицы для модулей, которых в go.mod уже нет.
	var stale []string
	for d := range dirs {
		if !want[d] {
			stale = append(stale, d)
		}
	}
	sort.Strings(stale)
	if len(stale) > 0 {
		t.Errorf("лишние каталоги в third_party/licenses: %v", stale)
	}
	rows := 0
	for _, line := range strings.Split(notices, "\n") {
		if strings.HasPrefix(line, "| `") {
			rows++
		}
	}
	if rows != len(mods) {
		t.Errorf("строк модулей в таблице %d, а require в go.mod — %d", rows, len(mods))
	}
}
