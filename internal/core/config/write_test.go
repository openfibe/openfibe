package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// add-gui 5.7, спека app-settings «Запись конфига не портит его».

const wrGlobal = `# Общий конфиг fibe.
default_local: stand   # стенд
default_paid: claude-sonnet
custom_thing: 42 # поле, которого fibe не знает

profiles:
  stand:
    kind: local_stand
    family: qwen
    base_url: http://127.0.0.1:8004
    context_window: 600000 # окно

  claude-sonnet:
    kind: claude_sub
    family: claude
    lane: paid
    model: sonnet

  claude-opus:
    kind: claude_sub
    family: claude
    lane: paid
    model: opus

modes:
  cheap:
    candidates: 2

  # Power: свой платный профиль
  quality:
    paid: claude-opus
    candidates: 3

skills:
  allow_shell:
    - deploy
    - lint
`

func wrSetup(t *testing.T, global string) (dir string, path string) {
	t.Helper()
	dir = t.TempDir()
	path = filepath.Join(dir, "profiles.yaml")
	if global != "" {
		if err := os.WriteFile(path, []byte(global), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir, path
}

func wrSave(t *testing.T, dir string, edits ...Edit) File {
	t.Helper()
	cur, err := ReadFile(GlobalPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	f, err := Save(dir, "", false, cur.Version, edits)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	return f
}

func wrRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func wrNoTemp(t *testing.T, dir string) {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if e.Name() != "profiles.yaml" {
			t.Errorf("в каталоге остался %s", e.Name())
		}
	}
}

// Сценарий «Комментарии и незнакомые поля»: меняется только это значение.
func TestSaveChangesOnlyTheValue(t *testing.T) {
	cases := []struct {
		name  string
		edits []Edit
		want  string
	}{
		{"верхний ключ", []Edit{{Key: []string{"default_paid"}, Value: "claude-opus"}},
			strings.Replace(wrGlobal, "default_paid: claude-sonnet", "default_paid: claude-opus", 1)},
		{"ключ с комментарием", []Edit{{Key: []string{"default_local"}, Value: "claude-sonnet-free"}}, ""},
		{"вложенный ключ с комментарием", []Edit{{Key: []string{"profiles", "stand", "context_window"}, Value: 400000}},
			strings.Replace(wrGlobal, "context_window: 600000 # окно", "context_window: 400000 # окно", 1)},
		{"новый ключ профиля", []Edit{{Key: []string{"profiles", "stand", "timeout_min"}, Value: 20}},
			strings.Replace(wrGlobal, "    context_window: 600000 # окно\n", "    context_window: 600000 # окно\n    timeout_min: 20\n", 1)},
		{"новый режим", []Edit{{Key: []string{"modes", "balanced", "candidates"}, Value: 2}},
			strings.Replace(wrGlobal, "    candidates: 3\n", "    candidates: 3\n  balanced:\n    candidates: 2\n", 1)},
		{"сброс режима", []Edit{{Key: []string{"modes", "quality"}, Delete: true}},
			strings.Replace(wrGlobal, "\n  # Power: свой платный профиль\n  quality:\n    paid: claude-opus\n    candidates: 3\n", "", 1)},
		{"сброс единственного параметра", []Edit{{Key: []string{"modes", "cheap", "candidates"}, Delete: true}},
			strings.Replace(wrGlobal, "  cheap:\n    candidates: 2\n", "", 1)},
		{"список", []Edit{{Key: []string{"skills", "allow_shell"}, Value: []string{"deploy"}}},
			strings.Replace(wrGlobal, "    - deploy\n    - lint\n", "    - deploy\n", 1)},
		{"строка с кавычками", []Edit{{Key: []string{"gate_cmd"}, Value: "go test ./... # all: yes"}},
			wrGlobal + "gate_cmd: 'go test ./... # all: yes'\n"},
		{"новый профиль", []Edit{{Key: []string{"profiles", "mini"}, Value: map[string]any{"kind": "local_stand", "family": "qwen", "base_url": "http://127.0.0.1:8005"}}},
			strings.Replace(wrGlobal, "    model: opus\n", "    model: opus\n  mini:\n    base_url: http://127.0.0.1:8005\n    family: qwen\n    kind: local_stand\n", 1)},
		{"удаление профиля", []Edit{{Key: []string{"profiles", "claude-opus"}, Delete: true}, {Key: []string{"modes", "quality", "paid"}, Delete: true}},
			strings.Replace(strings.Replace(wrGlobal, "\n  claude-opus:\n    kind: claude_sub\n    family: claude\n    lane: paid\n    model: opus\n", "", 1), "    paid: claude-opus\n", "", 1)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir, path := wrSetup(t, wrGlobal)
			if c.name == "ключ с комментарием" {
				// Профиль для default_local — бесплатный: иначе правка не прошла бы проверку.
				wrSave(t, dir, Edit{Key: []string{"profiles", "claude-sonnet-free"}, Value: map[string]any{"kind": "local_stand", "family": "qwen"}})
				before := wrRead(t, path)
				f := wrSave(t, dir, c.edits...)
				want := strings.Replace(before, "default_local: stand   # стенд", "default_local: claude-sonnet-free   # стенд", 1)
				if got := wrRead(t, path); got != want || string(f.Data) != want {
					t.Fatalf("файл:\n%s\nждали:\n%s", got, want)
				}
				return
			}
			f := wrSave(t, dir, c.edits...)
			if got := wrRead(t, path); got != c.want {
				t.Fatalf("файл:\n%s\nждали:\n%s", got, c.want)
			}
			if string(f.Data) != c.want || f.Version != versionOf([]byte(c.want)) || f.Path != path {
				t.Errorf("File: %+v", f)
			}
			if _, err := Load(dir, ""); err != nil {
				t.Errorf("Load после записи: %v", err)
			}
			wrNoTemp(t, dir)
		})
	}
}

// Сценарий «Файл изменили снаружи»: запись не затирает чужое, новое содержимое — в ошибке.
func TestSaveRefusesAfterExternalChange(t *testing.T) {
	dir, path := wrSetup(t, wrGlobal)
	seen, err := ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	theirs := strings.Replace(wrGlobal, "custom_thing: 42", "custom_thing: 43", 1)
	if err := os.WriteFile(path, []byte(theirs), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = Save(dir, "", false, seen.Version, []Edit{{Key: []string{"default_paid"}, Value: "claude-opus"}})
	var ch *ChangedError
	if !errors.Is(err, ErrChanged) || !errors.As(err, &ch) || string(ch.Now.Data) != theirs || ch.Now.Version != versionOf([]byte(theirs)) {
		t.Fatalf("ошибка: %v", err)
	}
	if got := wrRead(t, path); got != theirs {
		t.Errorf("чужое изменение затёрто:\n%s", got)
	}
	// Файла не было, а теперь есть — тоже чужое изменение.
	if _, err := Save(dir, "", false, "", []Edit{{Key: []string{"default_paid"}, Value: "claude-opus"}}); !errors.Is(err, ErrChanged) {
		t.Errorf("запись поверх появившегося файла: %v", err)
	}
	wrNoTemp(t, dir)
}

// Сценарий «Файл с ошибкой»: файл и место названы, файл не перезаписан.
func TestSaveRefusesBrokenFile(t *testing.T) {
	broken := "default_paid: claude-sonnet\nprofiles:\n  stand:\n    kind: [local_stand\n"
	dir, path := wrSetup(t, broken)
	cur, err := ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Save(dir, "", false, cur.Version, []Edit{{Key: []string{"default_paid"}, Value: "claude-opus"}})
	if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "line ") {
		t.Fatalf("ошибка без файла и места: %v", err)
	}
	if got := wrRead(t, path); got != broken {
		t.Errorf("файл с ошибкой перезаписан:\n%s", got)
	}
	if _, err := Load(dir, ""); err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "line ") {
		t.Errorf("Load без файла и места: %v", err)
	}
}

// Неверное значение не записывается: те же правила, что у Load, для обоих слоёв.
func TestSaveRefusesInvalidResult(t *testing.T) {
	dir, path := wrSetup(t, wrGlobal)
	for name, e := range map[string]Edit{
		"платный локальный":    {Key: []string{"default_local"}, Value: "claude-opus"},
		"неизвестный параметр": {Key: []string{"modes", "cheap", "judge"}, Value: "x"},
		"семейство судьи":      {Key: []string{"modes", "quality", "local"}, Value: "claude-sonnet"},
		"отрицательный срок":   {Key: []string{"gate_timeout_min"}, Value: -1},
		"не тот тип":           {Key: []string{"profiles", "stand", "context_window"}, Value: "много"},
		"удаление занятого":    {Key: []string{"profiles", "claude-opus"}, Delete: true},
		"ключ внутри скаляра":  {Key: []string{"default_paid", "x"}, Value: 1},
		"пустой путь":          {Key: nil, Value: 1},
	} {
		cur, err := ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Save(dir, "", false, cur.Version, []Edit{e}); err == nil {
			t.Errorf("%s: записано", name)
		}
		if got := wrRead(t, path); got != wrGlobal {
			t.Fatalf("%s: файл изменён:\n%s", name, got)
		}
	}
	wrNoTemp(t, dir)

	// Слой репозитория: modes там запрещены, а с правилами общего слоя — разрешены бы.
	repo := t.TempDir()
	if _, err := Save(dir, repo, true, "", []Edit{{Key: []string{"modes", "cheap", "candidates"}, Value: 2}}); err == nil {
		t.Error("modes записаны в конфиг репозитория")
	}
	if _, err := os.Stat(RepoPath(repo)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("файл репозитория создан: %v", err)
	}
	// Слои проверяются вместе: default_local репозитория указывает на платный профиль общего.
	if _, err := Save(dir, repo, true, "", []Edit{{Key: []string{"default_local"}, Value: "claude-opus"}}); err == nil {
		t.Error("default_local репозитория на платный профиль записан")
	}
}

// Нового файла не было: каталог и файл создаются; права прежнего файла сохраняются.
func TestSaveCreatesAndKeepsMode(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "fibe")
	f, err := Save(dir, "", false, "", []Edit{{Key: []string{"gate_timeout_min"}, Value: 15}})
	if err != nil {
		t.Fatal(err)
	}
	if string(f.Data) != "gate_timeout_min: 15\n" {
		t.Errorf("новый файл:\n%s", f.Data)
	}
	repo := t.TempDir()
	if _, err := Save(dir, repo, true, "", []Edit{{Key: []string{"gate_cmd"}, Value: "make check"}}); err != nil {
		t.Fatal(err)
	}
	if got := wrRead(t, RepoPath(repo)); got != "gate_cmd: make check\n" {
		t.Errorf("конфиг репозитория:\n%s", got)
	}
	cfg, err := Load(dir, repo)
	if err != nil || cfg.GateCmd != "make check" || cfg.GateTimeoutMin != 15 {
		t.Fatalf("Load: %+v %v", cfg, err)
	}

	d2, path := wrSetup(t, wrGlobal)
	wrSave(t, d2, Edit{Key: []string{"custom_thing"}, Value: 7})
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("права: %v %v", st.Mode(), err)
	}
}

// Поток YAML без отступов у списка и с flow-разделом тоже правится без порчи.
func TestSaveOddLayouts(t *testing.T) {
	src := "skills:\n  allow_shell:\n  - deploy\n  - lint\nsandbox: {runtime: docker}\njournal_min_n: 3\n"
	dir, path := wrSetup(t, src)
	wrSave(t, dir, Edit{Key: []string{"skills", "allow_shell"}, Delete: true})
	if got := wrRead(t, path); got != "sandbox: {runtime: docker}\njournal_min_n: 3\n" {
		t.Errorf("список без отступа:\n%s", got)
	}
	wrSave(t, dir, Edit{Key: []string{"sandbox", "runtime"}, Value: "podman"})
	if got := wrRead(t, path); got != "sandbox: {runtime: podman}\njournal_min_n: 3\n" {
		t.Errorf("flow-раздел, значение:\n%s", got)
	}
	wrSave(t, dir, Edit{Key: []string{"sandbox", "image"}, Value: "golang:1.27"})
	cfg, err := Load(dir, "")
	if err != nil || cfg.Sandbox.Runtime != "podman" || cfg.Sandbox.Image != "golang:1.27" || cfg.JournalMinN != 3 {
		t.Fatalf("flow-раздел, новый ключ: %+v %v\n%s", cfg, err, wrRead(t, path))
	}
	if got := wrRead(t, path); !strings.HasSuffix(got, "journal_min_n: 3\n") {
		t.Errorf("соседний ключ задет:\n%s", got)
	}
}

// Временный файл не остаётся, если запись отказала на последней сверке версии.
func TestWriteAtomicCleansUp(t *testing.T) {
	dir, path := wrSetup(t, wrGlobal)
	err := writeAtomic(path, []byte("x: 1\n"), "stale")
	if !errors.Is(err, ErrChanged) {
		t.Fatalf("ошибка: %v", err)
	}
	if got := wrRead(t, path); got != wrGlobal {
		t.Errorf("файл изменён:\n%s", got)
	}
	wrNoTemp(t, dir)
}

// Края разметки: каждая правка точная, соседний текст не тронут.
func TestSaveTextEdges(t *testing.T) {
	cases := []struct {
		name, src string
		edit      Edit
		want      string
	}{
		{"новый файл с вложенным ключом", "", Edit{Key: []string{"modes", "cheap", "candidates"}, Value: 2},
			"modes:\n  cheap:\n    candidates: 2\n"},
		{"комментарий внутри записи", "custom:\n  a: 1\n# про b\n  b: 2\njournal_min_n: 3\n", Edit{Key: []string{"custom"}, Delete: true},
			"journal_min_n: 3\n"},
		{"последний ключ файла", "# проект\n\nprofiles:\n  mini:\n    kind: local_stand\n", Edit{Key: []string{"profiles", "mini"}, Delete: true},
			"# проект\n"},
		{"последний ключ с его комментарием", "# про профили\nprofiles:\n  mini:\n    kind: local_stand\n", Edit{Key: []string{"profiles", "mini"}, Delete: true},
			""},
		{"без перевода строки в конце", "journal_min_n: 3", Edit{Key: []string{"gate_cmd"}, Value: "make"},
			"journal_min_n: 3\ngate_cmd: make\n"},
		{"только комментарий без перевода строки", "# пусто", Edit{Key: []string{"gate_cmd"}, Value: "make"},
			"# пусто\ngate_cmd: make\n"},
		{"кириллический ключ", "заметка: старое   # не трогать\n", Edit{Key: []string{"заметка"}, Value: "новое"},
			"заметка: новое   # не трогать\n"},
		{"кавычки с экранированием", "custom: \"a\\\"b\"   # c\n", Edit{Key: []string{"custom"}, Value: "z"},
			"custom: z   # c\n"},
		{"одинарные кавычки с удвоением", "custom: 'it''s'   # c\n", Edit{Key: []string{"custom"}, Value: "z"},
			"custom: z   # c\n"},
		{"удаление во flow-разделе", "sandbox: {runtime: podman}\njournal_min_n: 3\n", Edit{Key: []string{"sandbox", "runtime"}, Delete: true},
			"journal_min_n: 3\n"},
		{"удаление в глубине flow-раздела", "custom: {a: {b: 1}, c: 2}\njournal_min_n: 3\n", Edit{Key: []string{"custom", "a", "b"}, Delete: true},
			"custom: {c: 2}\njournal_min_n: 3\n"},
		{"пустое промежуточное значение", "custom:\n  a: 1\n\n  b:\njournal_min_n: 3\n", Edit{Key: []string{"custom", "b", "c"}, Value: 1},
			"custom:\n  a: 1\n\n  b:\n    c: 1\njournal_min_n: 3\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir, path := wrSetup(t, c.src)
			if c.src == "" {
				dir = t.TempDir()
				path = GlobalPath(dir)
			}
			f := wrSave(t, dir, c.edit)
			if got := wrRead(t, path); got != c.want || string(f.Data) != c.want {
				t.Fatalf("файл:\n%q\nждали:\n%q", got, c.want)
			}
		})
	}
}

// Ревью этапа 5: правки из окна приходят через JSON, где числа — float64; целые
// пишутся целыми, а не 1.048576e+06.
func TestSaveJSONNumbers(t *testing.T) {
	global, path := wrSetup(t, wrGlobal)
	cur, _ := ReadFile(path)
	var edits []Edit
	src := `[{"Key":["profiles","stand","context_window"],"Value":1048576},
		{"Key":["profiles","mini"],"Value":{"kind":"local_stand","family":"qwen","base_url":"http://127.0.0.1:8005","context_window":2000000,"timeout_min":20}},
		{"Key":["modes","balanced","candidates"],"Value":2}]`
	if err := json.Unmarshal([]byte(src), &edits); err != nil {
		t.Fatal(err)
	}
	if _, err := Save(global, "", false, cur.Version, edits); err != nil {
		t.Fatal(err)
	}
	got := wrRead(t, path)
	for _, want := range []string{"context_window: 1048576 # окно\n", "    context_window: 2000000\n", "    timeout_min: 20\n", "    candidates: 2\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("нет %q в\n%s", want, got)
		}
	}
	if strings.Contains(got, "e+") {
		t.Errorf("экспонента:\n%s", got)
	}
	if v := jsonInts(map[string]any{"x": []any{1.5, 3.0}}); v.(map[string]any)["x"].([]any)[0] != 1.5 || v.(map[string]any)["x"].([]any)[1] != int64(3) {
		t.Errorf("дробь и целое: %v", v)
	}
}

// Ревью этапа 5: конфиг — ссылка (dotfiles); запись идёт в её цель, ссылка остаётся.
func TestSaveThroughSymlink(t *testing.T) {
	dots := t.TempDir()
	target := filepath.Join(dots, "fibe.yaml")
	if err := os.WriteFile(target, []byte(wrGlobal), 0o600); err != nil {
		t.Fatal(err)
	}
	global := t.TempDir()
	if err := os.Symlink(target, GlobalPath(global)); err != nil {
		t.Fatal(err)
	}
	cur, _ := ReadFile(GlobalPath(global))
	if _, err := Save(global, "", false, cur.Version, []Edit{{Key: []string{"default_paid"}, Value: "claude-opus"}}); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(GlobalPath(global)); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("ссылка заменена файлом: %v %v", st, err)
	}
	if got := wrRead(t, target); !strings.Contains(got, "default_paid: claude-opus") {
		t.Errorf("цель не изменена:\n%s", got)
	}
	if ents, _ := os.ReadDir(global); len(ents) != 1 {
		t.Errorf("лишние файлы: %v", ents)
	}
}

// Повторное ревью этапа 5: конфиг проекта — ссылка (её может закоммитить чужой
// репозиторий) или .fibe — ссылка: запись отказывает, файл снаружи не меняется.
func TestSaveRepoLayerLinkRefused(t *testing.T) {
	global, _ := wrSetup(t, wrGlobal)
	const kube = "apiVersion: v1\n"
	for _, name := range []string{"file", "dir"} {
		t.Run(name, func(t *testing.T) {
			// file: ссылка — сам profiles.yaml; dir: ссылка — .fibe, файл в нём обычный.
			dir := t.TempDir()
			outside := filepath.Join(dir, "profiles.yaml")
			if err := os.WriteFile(outside, []byte(kube), 0o600); err != nil {
				t.Fatal(err)
			}
			repo := t.TempDir()
			if name == "file" {
				if err := os.MkdirAll(filepath.Join(repo, ".fibe"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, RepoPath(repo)); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Symlink(dir, filepath.Join(repo, ".fibe")); err != nil {
				t.Fatal(err)
			}
			cur, _ := ReadFile(RepoPath(repo))
			_, err := Save(global, repo, true, cur.Version, []Edit{{Key: []string{"gate_cmd"}, Value: "make check"}})
			if err == nil || !strings.Contains(err.Error(), "is a link") {
				t.Errorf("запись по ссылке: %v", err)
			}
			if got := wrRead(t, outside); got != kube {
				t.Errorf("файл снаружи изменён:\n%s", got)
			}
		})
	}
}
