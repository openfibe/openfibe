package bench

import (
	"strings"
	"testing"
)

// add-fibe-bench: набор задач, проверка задачи, текст и гейт (design §3).

const btaskLine1 = `{"id":"3f637922","commit":"3f637922a1437492317050e6cce372705b1f6932","base":"77be74651c5821dd42927aed5819b09b47b0685c","msg":"fix: слово не делится\n\nПодробности.\n\nCo-Authored-By: Claude <noreply@anthropic.com>","tests":["internal/do/catalog_test.go"],"srcs":["internal/do/resolve.go"],"pkgs":["./internal/do"],"red":"test","failing":["TestA","TestB"],"fix_lines":31,"extra":"игнорируется"}`

const btaskLine2 = `{"id":"9d436229","commit":"9d43622","base":"aaaaaaa","msg":"feat: новое","tests":["p/new_test.go"],"srcs":["p/new.go"],"pkgs":["./p"],"red":"build","failing":[],"fix_lines":5}`

func btaskWith(t *testing.T, field, value string) string {
	t.Helper()
	// Подменяет значение поля во второй задаче (value — готовый JSON).
	start := strings.Index(btaskLine2, `"`+field+`":`)
	if start < 0 {
		t.Fatalf("поля %s нет в образце", field)
	}
	rest := btaskLine2[start+len(field)+3:]
	end := 0
	depth := 0
	inStr := false
	for i, r := range rest {
		switch {
		case inStr:
			if r == '"' && rest[i-1] != '\\' {
				inStr = false
			}
		case r == '"':
			inStr = true
		case r == '[':
			depth++
		case r == ']':
			depth--
		case (r == ',' || r == '}') && depth == 0:
			end = i
		}
		if end > 0 {
			break
		}
	}
	return btaskLine2[:start+len(field)+3] + value + rest[end:]
}

func TestLoadTasksValidSet(t *testing.T) {
	tasks, err := LoadTasks(strings.NewReader(btaskLine1 + "\n\n" + btaskLine2 + "\n"))
	if err != nil {
		t.Fatalf("LoadTasks: %v", err)
	}
	if len(tasks) != 2 {
		t.Fatalf("задач: %d", len(tasks))
	}
	a, b := tasks[0], tasks[1]
	if a.ID != "3f637922" || a.Red != "test" || len(a.Failing) != 2 || a.Failing[1] != "TestB" {
		t.Fatalf("первая задача: %+v", a)
	}
	if a.Commit == "" || a.Base == "" || len(a.Tests) != 1 || a.Pkgs[0] != "./internal/do" || a.FixLines != 31 {
		t.Fatalf("поля первой задачи: %+v", a)
	}
	if b.ID != "9d436229" || b.Red != "build" || len(b.Failing) != 0 || b.Tests[0] != "p/new_test.go" {
		t.Fatalf("вторая задача: %+v", b)
	}
}

func TestLoadTasksDuplicateID(t *testing.T) {
	_, err := LoadTasks(strings.NewReader(btaskLine2 + "\n" + btaskLine1 + "\n" + btaskLine2 + "\n"))
	if err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Fatalf("ожидалась ошибка «строка 3», получено %v", err)
	}
}

func TestLoadTasksBrokenLine(t *testing.T) {
	_, err := LoadTasks(strings.NewReader(btaskLine1 + "\n" + btaskLine2 + "\n{не json\n"))
	if err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Fatalf("ожидалась ошибка «строка 3», получено %v", err)
	}
}

func TestLoadTasksRejectsInvalid(t *testing.T) {
	cases := []struct {
		name, field, value, mention string
	}{
		{"пакет с командой", "pkgs", `["./x; rm -rf ~"]`, "./x; rm -rf ~"},
		{"пакет без ./", "pkgs", `["internal/x"]`, "internal/x"},
		{"пакет с ..", "pkgs", `["./../x"]`, "./../x"},
		{"пустые пакеты", "pkgs", `[]`, ""},
		{"тест вне репозитория", "tests", `["../outside_test.go"]`, "../outside_test.go"},
		{"абсолютный тест", "tests", `["/etc/x_test.go"]`, "/etc/x_test.go"},
		{"неочищенный тест", "tests", `["p//x_test.go"]`, "p//x_test.go"},
		{"пустые тесты", "tests", `[]`, ""},
		{"плохой red", "red", `"lint"`, "lint"},
		{"плохой commit", "commit", `"XYZ"`, "XYZ"},
		{"короткий base", "base", `"abc"`, "abc"},
		{"плохой id", "id", `"../evil"`, "../evil"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			line := btaskWith(t, tc.field, tc.value)
			_, err := LoadTasks(strings.NewReader(line + "\n"))
			if err == nil {
				t.Fatalf("задача должна отвергаться: %s", line)
			}
			if tc.mention != "" && !strings.Contains(err.Error(), tc.mention) {
				t.Fatalf("ошибка не называет %q: %v", tc.mention, err)
			}
		})
	}
}

func TestLoadTasksAcceptsEllipsisPackages(t *testing.T) {
	line := btaskWith(t, "pkgs", `["./...","./internal/x/..."]`)
	tasks, err := LoadTasks(strings.NewReader(line + "\n"))
	if err != nil {
		t.Fatalf("пакеты с многоточием должны приниматься: %v", err)
	}
	if len(tasks[0].Pkgs) != 2 {
		t.Fatalf("пакеты: %v", tasks[0].Pkgs)
	}
}

func TestPromptStripsTrailers(t *testing.T) {
	tasks, err := LoadTasks(strings.NewReader(btaskLine1 + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	tk := tasks[0]
	tk.Msg += "\nsigned-off-by: Someone <s@x>"
	p := Prompt(tk)
	for _, want := range []string{
		"A task in a Go repository: fix the code so that the tests pass.",
		"fix: слово не делится",
		"Currently failing: TestA, TestB",
		"./internal/do",
		GateCmd(tk),
		"*_test.go",
		"testdata",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("текст задачи без %q:\n%s", want, p)
		}
	}
	low := strings.ToLower(p)
	if strings.Contains(low, "co-authored-by") || strings.Contains(low, "signed-off-by") {
		t.Fatalf("трейлеры не убраны:\n%s", p)
	}
}

func TestPromptBuildTask(t *testing.T) {
	tasks, err := LoadTasks(strings.NewReader(btaskLine2 + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	tk := tasks[0]
	tk.Failing = []string{"TestStale"}
	p := Prompt(tk)
	if !strings.Contains(p, "the package does not build") {
		t.Fatalf("нет пометки о сборке:\n%s", p)
	}
	if strings.Contains(p, "TestStale") {
		t.Fatalf("имена failing в задаче на сборку:\n%s", p)
	}
}

func TestGateCmdTwoPackages(t *testing.T) {
	got := GateCmd(Task{Pkgs: []string{"./a", "./b"}})
	want := "go build ./... && go vet ./a ./b && go test -count=1 ./a ./b"
	if got != want {
		t.Fatalf("гейт %q, ожидался %q", got, want)
	}
}
