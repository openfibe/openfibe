package skills

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// add-skills-loader: поиск, разбор, выбор и рендеринг скиллов (design §1).

func writeSkill(t *testing.T, root, dir, content string) string {
	t.Helper()
	d := filepath.Join(root, dir)
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	abs, err := filepath.Abs(d)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

func skillMD(name, body string, extra ...string) string {
	var b strings.Builder
	b.WriteString("---\n")
	if name != "" {
		b.WriteString("name: " + name + "\n")
	}
	b.WriteString("description: тестовый скилл\n")
	for _, e := range extra {
		b.WriteString(e + "\n")
	}
	b.WriteString("---\n\n")
	b.WriteString(body)
	return b.String()
}

func tFind(c *Catalog, name string) *Skill {
	for i := range c.Skills {
		if c.Skills[i].Name == name {
			return &c.Skills[i]
		}
	}
	return nil
}

func TestDefaultRoots(t *testing.T) {
	roots := DefaultRoots("/h", "/r")
	want := []Root{
		{Label: "global", Dir: filepath.Join("/h", ".claude", "skills")},
		{Label: "agents", Dir: filepath.Join("/r", ".agents", "skills")},
		{Label: "claude", Dir: filepath.Join("/r", ".claude", "skills")},
	}
	if len(roots) != len(want) {
		t.Fatalf("корни: %+v", roots)
	}
	for i := range want {
		if roots[i] != want[i] {
			t.Fatalf("корень %d: %+v, ожидали %+v", i, roots[i], want[i])
		}
	}
	if r := DefaultRoots("", "/r"); len(r) != 2 || r[0].Label != "agents" {
		t.Fatalf("без home глобального корня нет: %+v", r)
	}
}

func TestParse(t *testing.T) {
	s, err := Parse("db-rules", []byte("---\r\ndescription: БД\r\ntriggers: [SQL, \" \", postgres]\r\npaths: [\"db/**\"]\r\nlicense: MIT\r\n---\r\n\r\nТело !`echo 1` и !`date`.\r\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if s.Name != "db-rules" || s.Description != "БД" {
		t.Fatalf("имя из каталога и описание: %+v", s)
	}
	if strings.Join(s.Triggers, ",") != "SQL,postgres" || strings.Join(s.Paths, ",") != "db/**" {
		t.Fatalf("triggers/paths: %v %v", s.Triggers, s.Paths)
	}
	if !strings.HasPrefix(s.Body, "Тело") || s.ShellCmds != 2 {
		t.Fatalf("тело и вставки: %q %d", s.Body, s.ShellCmds)
	}
	for name, data := range map[string]string{
		"без фронтматтера": "# просто текст\n",
		"не закрыт":        "---\nname: x\n",
		"битый YAML":       "---\nname: [x\n---\nтело\n",
		"недопустимое имя": "---\nname: Go_Style\n---\nтело\n",
		"длинное имя":      "---\nname: " + strings.Repeat("a", 65) + "\n---\nтело\n",
	} {
		if _, err := Parse("x", []byte(data)); err == nil {
			t.Fatalf("%s: ожидали ошибку", name)
		}
	}
}

func TestDiscoverRootsShadowingAndProblems(t *testing.T) {
	global, agents := t.TempDir(), t.TempDir()
	claude := filepath.Join(t.TempDir(), "нет")
	gDir := writeSkill(t, global, "go-style", skillMD("go-style", "глобальный"))
	v1 := writeSkill(t, global, "go-style-v1", skillMD("go-style", "вторая копия"))
	aDir := writeSkill(t, agents, "go-style", skillMD("go-style", "репозиторный"))
	writeSkill(t, agents, "db", skillMD("", "БД", "triggers: [SQL]"))
	bad := writeSkill(t, agents, "bad", "без фронтматтера\n")
	if err := os.MkdirAll(filepath.Join(agents, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	cat, err := Discover([]Root{{"global", global}, {"agents", agents}, {"claude", claude}}, []string{"db", "ghost"})
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if len(cat.Skills) != 2 {
		t.Fatalf("выбираемые скиллы: %+v", cat.Skills)
	}
	gs := tFind(cat, "go-style")
	if gs == nil || gs.Dir != gDir || gs.Root != "global" || gs.Body != "глобальный" || gs.ShellAllowed {
		t.Fatalf("go-style должен быть глобальным: %+v", gs)
	}
	db := tFind(cat, "db")
	if db == nil || db.Root != "agents" || !db.ShellAllowed {
		t.Fatalf("db: %+v", db)
	}
	if len(cat.Shadowed) != 2 {
		t.Fatalf("перекрытые: %+v", cat.Shadowed)
	}
	for _, sh := range cat.Shadowed {
		if sh.Name != "go-style" || sh.By != gDir || (sh.Dir != v1 && sh.Dir != aDir) {
			t.Fatalf("перекрытый: %+v", sh)
		}
	}
	if len(cat.Problems) != 1 || cat.Problems[0].Dir != bad || cat.Problems[0].Name != "bad" || cat.Problems[0].Error == "" {
		t.Fatalf("проблемы: %+v", cat.Problems)
	}
	if len(cat.UnknownAllowShell) != 1 || cat.UnknownAllowShell[0] != "ghost" {
		t.Fatalf("unknown_allow_shell: %v", cat.UnknownAllowShell)
	}
}

func TestDiscoverEmptyAndFileRoot(t *testing.T) {
	cat, err := Discover([]Root{{"global", filepath.Join(t.TempDir(), "нет")}}, nil)
	if err != nil {
		t.Fatalf("отсутствующий корень — не ошибка: %v", err)
	}
	if cat.Skills == nil || cat.Shadowed == nil || cat.Problems == nil || cat.UnknownAllowShell == nil {
		t.Fatalf("срезы каталога не должны быть nil: %+v", cat)
	}
	file := filepath.Join(t.TempDir(), "skills")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Discover([]Root{{"claude", file}}, nil); err == nil || !strings.Contains(err.Error(), file) {
		t.Fatalf("корень-файл — ошибка с путём, получили %v", err)
	}
}

func catalogOf(t *testing.T, allow []string, skills map[string]string) *Catalog {
	t.Helper()
	root := t.TempDir()
	for dir, content := range skills {
		writeSkill(t, root, dir, content)
	}
	cat, err := Discover([]Root{{"global", root}}, allow)
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

func TestResolve(t *testing.T) {
	cat := catalogOf(t, nil, map[string]string{"ok": skillMD("ok", "x"), "bad": "плохо\n"})
	if err := Resolve(cat, []string{"ok"}); err != nil {
		t.Fatalf("известное имя: %v", err)
	}
	err := Resolve(cat, []string{"ok", "nope"})
	if !errors.Is(err, ErrUnknownSkill) || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("неизвестное имя: %v", err)
	}
	if err := Resolve(cat, []string{"bad"}); !errors.Is(err, ErrUnknownSkill) || !strings.Contains(err.Error(), "не разобран") {
		t.Fatalf("проблемный скилл: %v", err)
	}
	if err := Resolve(nil, []string{"ok"}); !errors.Is(err, ErrUnknownSkill) {
		t.Fatalf("без каталога: %v", err)
	}
	if err := Resolve(nil, nil); err != nil {
		t.Fatalf("без имён: %v", err)
	}
}

func TestPrepareOrderTriggersAndBlock(t *testing.T) {
	cat := catalogOf(t, nil, map[string]string{
		"zeta":      skillMD("zeta", "ТЕЛО-ZETA"),
		"sql-style": skillMD("sql-style", "ТЕЛО-SQL", "triggers: [postgres, SQL]"),
		"alpha":     skillMD("alpha", "ТЕЛО-ALPHA", "triggers: [отчёт]"),
		"never":     skillMD("never", "ТЕЛО-NEVER", "triggers: [kafka]"),
	})
	res, err := Prepare(context.Background(), Request{
		Catalog:  cat,
		Explicit: []string{"zeta", "sql-style", "zeta"},
		Task:     "Поправить sql-запрос ОТЧЁТА",
		RepoRoot: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	var got []string
	for _, a := range res.Applied {
		got = append(got, a.Name+"="+a.Reason)
	}
	if strings.Join(got, ",") != "zeta=explicit,sql-style=explicit,alpha=trigger:отчёт" {
		t.Fatalf("порядок и причины: %v", got)
	}
	if !strings.HasPrefix(res.Block, "\n\n") || strings.Contains(res.Block, "ТЕЛО-NEVER") {
		t.Fatalf("блок: %q", res.Block)
	}
	z := tFind(cat, "zeta")
	if !strings.Contains(res.Block, "ТЕЛО-ZETA") || !strings.Contains(res.Block, z.Dir) {
		t.Fatalf("блок должен содержать тело и каталог: %q", res.Block)
	}
	if strings.Index(res.Block, "ТЕЛО-ZETA") > strings.Index(res.Block, "ТЕЛО-SQL") || strings.Index(res.Block, "ТЕЛО-SQL") > strings.Index(res.Block, "ТЕЛО-ALPHA") {
		t.Fatalf("порядок элементов в блоке: %q", res.Block)
	}
	sum := 0
	for _, a := range res.Applied {
		if a.Bytes <= 0 || a.Dir == "" {
			t.Fatalf("элемент отчёта: %+v", a)
		}
		sum += a.Bytes
	}
	if sum >= len(res.Block) {
		t.Fatalf("сумма bytes (%d) не включает общий заголовок блока (%d)", sum, len(res.Block))
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("лишние предупреждения: %v", res.Warnings)
	}
}

func TestPrepareTriggerReasonFirstInList(t *testing.T) {
	cat := catalogOf(t, nil, map[string]string{"sql-style": skillMD("sql-style", "x", "triggers: [postgres, SQL]")})
	res, err := Prepare(context.Background(), Request{Catalog: cat, Task: "поправить sql-запрос отчёта для Postgres", RepoRoot: t.TempDir()})
	if err != nil || len(res.Applied) != 1 || res.Applied[0].Reason != "trigger:postgres" {
		t.Fatalf("причина — первый сработавший в порядке списка: %+v %v", res, err)
	}
}

func TestPrepareNothingSelected(t *testing.T) {
	cat := catalogOf(t, nil, map[string]string{"x": skillMD("x", "x", "triggers: [kafka]")})
	res, err := Prepare(context.Background(), Request{Catalog: cat, Task: "задача", RepoRoot: t.TempDir()})
	if err != nil || res.Block != "" || len(res.Applied) != 0 {
		t.Fatalf("ничего не выбрано: %+v %v", res, err)
	}
}

func TestPrepareUnknownExplicit(t *testing.T) {
	cat := catalogOf(t, nil, map[string]string{"x": skillMD("x", "x")})
	if _, err := Prepare(context.Background(), Request{Catalog: cat, Explicit: []string{"nope"}, Task: "t", RepoRoot: t.TempDir()}); !errors.Is(err, ErrUnknownSkill) {
		t.Fatalf("ожидали ErrUnknownSkill, получили %v", err)
	}
}

func TestPrepareSizeLimit(t *testing.T) {
	big := strings.Repeat("я", 10<<10) // 20 КиБ в UTF-8
	cat := catalogOf(t, nil, map[string]string{
		"a":     skillMD("a", "A"+big),
		"b":     skillMD("b", "B"+big),
		"small": skillMD("small", "МАЛЫЙ"),
	})
	res, err := Prepare(context.Background(), Request{Catalog: cat, Explicit: []string{"a", "b", "small"}, Task: "t", RepoRoot: t.TempDir()})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	var names []string
	total := 0
	for _, a := range res.Applied {
		names = append(names, a.Name)
		total += a.Bytes
	}
	if strings.Join(names, ",") != "a,small" || total > MaxInjectBytes {
		t.Fatalf("внедрены %v (%d байт)", names, total)
	}
	if strings.Contains(res.Block, "B"+big[:30]) || !strings.Contains(res.Block, "МАЛЫЙ") {
		t.Fatalf("b не должен попасть в блок, small — должен")
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "b") || !strings.Contains(res.Warnings[0], "32768") {
		t.Fatalf("предупреждение о лимите: %v", res.Warnings)
	}
}

func TestPrepareShellStubbed(t *testing.T) {
	cat := catalogOf(t, nil, map[string]string{"net": skillMD("net", "до !`curl example.com` после")})
	called := false
	res, err := Prepare(context.Background(), Request{
		Catalog: cat, Explicit: []string{"net"}, Task: "t", RepoRoot: t.TempDir(),
		Shell: func(context.Context, string, string) (string, error) { called = true; return "", nil },
	})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if called {
		t.Fatalf("вставка без allow_shell не должна исполняться")
	}
	if !strings.Contains(res.Block, "до "+ShellStub+" после") || strings.Contains(res.Block, "curl") {
		t.Fatalf("вставка должна замениться заглушкой: %q", res.Block)
	}
	if res.Applied[0].ShellStubbed != 1 || res.Applied[0].ShellRun != 0 {
		t.Fatalf("счётчики: %+v", res.Applied[0])
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "net") {
		t.Fatalf("предупреждение о заглушке: %v", res.Warnings)
	}
}

func TestPrepareShellAllowed(t *testing.T) {
	repo := t.TempDir()
	cat := catalogOf(t, []string{"ver"}, map[string]string{"ver": skillMD("ver", "версия: !`echo 42`; сбой: !`exit 3`.")})
	var dirs, cmds []string
	res, err := Prepare(context.Background(), Request{
		Catalog: cat, Explicit: []string{"ver"}, Task: "t", RepoRoot: repo,
		Shell: func(_ context.Context, dir, cmd string) (string, error) {
			dirs = append(dirs, dir)
			cmds = append(cmds, cmd)
			if cmd == "exit 3" {
				return "", errors.New("exit status 3")
			}
			return "42\n\n", nil
		},
	})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if strings.Join(cmds, "|") != "echo 42|exit 3" || dirs[0] != repo {
		t.Fatalf("вызовы: %v в %v", cmds, dirs)
	}
	if !strings.Contains(res.Block, "версия: 42; сбой: [shell command failed") {
		t.Fatalf("подстановка: %q", res.Block)
	}
	if res.Applied[0].ShellRun != 2 || res.Applied[0].ShellStubbed != 0 {
		t.Fatalf("счётчики: %+v", res.Applied[0])
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "ver") || !strings.Contains(res.Warnings[0], "exit 3") {
		t.Fatalf("предупреждение о сбое: %v", res.Warnings)
	}
}

func TestPrepareShellInterrupted(t *testing.T) {
	cat := catalogOf(t, []string{"ver"}, map[string]string{"ver": skillMD("ver", "!`sleep 100`")})
	ctx, cancel := context.WithCancel(context.Background())
	_, err := Prepare(ctx, Request{
		Catalog: cat, Explicit: []string{"ver"}, Task: "t", RepoRoot: t.TempDir(),
		Shell: func(context.Context, string, string) (string, error) { cancel(); return "", context.Canceled },
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("прерывание во время вставки — ошибка context.Canceled, получили %v", err)
	}
}

func TestDefaultShell(t *testing.T) {
	dir := t.TempDir()
	out, err := DefaultShell(context.Background(), dir, "echo 42; echo ошибка >&2")
	if err != nil || out != "42\n" {
		t.Fatalf("stdout без stderr: %q %v", out, err)
	}
	out, err = DefaultShell(context.Background(), dir, "pwd")
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(dir)
	if got, _ := filepath.EvalSymlinks(strings.TrimSpace(out)); got != want {
		t.Fatalf("каталог исполнения: %q, ожидали %q", got, want)
	}
	if _, err := DefaultShell(context.Background(), dir, "exit 3"); err == nil {
		t.Fatalf("ненулевой код — ошибка")
	}
}
