package gitx

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Замороженные тесты change'а own-git-config: git самого fibe не зависит от настроек
// пользователя и не исполняет программы репозитория (design §1).

// ocGit — git теста: без настроек пользователя.
func ocGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@local"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func ocWrite(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

// ocUserConfig задаёт глобальные настройки git пользователя.
func ocUserConfig(t *testing.T, body string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "gitconfig")
	ocWrite(t, p, body, 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", p)
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
}

const (
	ocBase  = "package a\n\nvar x = 1  \n\nfunc f() {}\n\nfunc g() {}\n"
	ocFixed = "package a\n\nvar x = 2  \n\nfunc f() {}\n\nfunc g() { f() }\n"
)

func ocRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	ocGit(t, dir, "init", "-q", "-b", "main")
	ocWrite(t, filepath.Join(dir, "sub", "a.go"), ocBase, 0o644)
	for p, body := range files {
		ocWrite(t, filepath.Join(dir, p), body, 0o755)
	}
	ocGit(t, dir, "add", "-A")
	ocGit(t, dir, "commit", "-qm", "base")
	return dir
}

// ocCycle проходит путь прогона: заморозка теста, копия, правка, дифф, ветка.
func ocCycle(t *testing.T, root string) {
	t.Helper()
	ctx := context.Background()
	ocWrite(t, filepath.Join(root, "a_test.go"), "package a\n", 0o644)
	repo := NewRepo(root)
	base, frozen, err := repo.PrepareFrozenBase(ctx, "t", "HEAD", []string{"a_test.go"})
	if err != nil {
		t.Fatalf("заморозка: %v", err)
	}
	for id, isolated := range map[string]bool{"linked": false, "snapshot": true} {
		ws, err := repo.CreateWorkspace(ctx, WorkspaceOptions{TaskID: id, Name: "c1", BaseCommit: frozen, IsolatedSnapshot: isolated})
		if err != nil {
			t.Fatalf("%s: копия: %v", id, err)
		}
		ocWrite(t, filepath.Join(ws.Path, "sub", "a.go"), ocFixed, 0o644)
		diff, err := ws.Diff(ctx)
		if err != nil {
			t.Fatalf("%s: дифф: %v", id, err)
		}
		if err := ws.Cleanup(ctx); err != nil {
			t.Fatalf("%s: уборка: %v", id, err)
		}
		if _, _, err := repo.CreateResultBranch(ctx, ResultBranchOptions{TaskID: id, BaseCommit: base, FrozenBase: frozen, WinnerPatch: diff.Patch, CommitMsg: "m"}); err != nil {
			t.Fatalf("%s: ветка: %v\nпатч: %.300q", id, err, diff.Patch)
		}
		if got := ocGit(t, root, "show", "fibe/"+id+":sub/a.go"); got != strings.TrimSpace(ocFixed) {
			t.Errorf("%s: в ветке не та правка: %q", id, got)
		}
		if got := ocGit(t, root, "show", "fibe/"+id+":a_test.go"); got != "package a" {
			t.Errorf("%s: в ветке не тот замороженный тест: %q", id, got)
		}
		// Патч читают судья и git apply: вид заголовка обычный.
		if !strings.Contains(diff.Patch, "diff --git a/sub/a.go b/sub/a.go\n") {
			t.Errorf("%s: заголовок патча: %.80q", id, diff.Patch)
		}
		if !strings.Contains(diff.Patch, "GIT binary patch") && diff.DiffLines != 4 {
			t.Errorf("%s: DiffLines = %d, ожидали 4", id, diff.DiffLines)
		}
	}
}

func TestOwnGitIgnoresUserConfig(t *testing.T) {
	attrs := filepath.Join(t.TempDir(), "attributes")
	ocWrite(t, attrs, "*.go diff=up\n", 0o644)
	noDiff := filepath.Join(t.TempDir(), "nodiff")
	ocWrite(t, noDiff, "*.go -diff\n", 0o644)
	hooks := t.TempDir()
	ocWrite(t, filepath.Join(hooks, "commit-msg"), "#!/bin/sh\nexit 1\n", 0o755)
	for _, tc := range []struct{ name, config string }{
		{"без настроек", ""},
		{"diff.external", "[diff]\n\texternal = echo EXTERNAL\n"},
		{"diff.noprefix", "[diff]\n\tnoprefix = true\n"},
		{"diff.mnemonicPrefix", "[diff]\n\tmnemonicPrefix = true\n"},
		{"diff.srcPrefix", "[diff]\n\tsrcPrefix = old/\n\tdstPrefix = new/\n"},
		{"color.ui", "[color]\n\tui = always\n"},
		{"color.diff", "[color]\n\tdiff = always\n"},
		{"diff.context", "[diff]\n\tcontext = 0\n"},
		{"diff.orderFile", "[diff]\n\torderFile = /nonexistent/order\n"},
		{"textconv", "[diff \"up\"]\n\ttextconv = tr a-z A-Z <\n[core]\n\tattributesFile = " + attrs + "\n"},
		{"commit.gpgsign", "[commit]\n\tgpgsign = true\n[gpg]\n\tprogram = /usr/bin/false\n"},
		{"core.hooksPath", "[core]\n\thooksPath = " + hooks + "\n"},
		{"хук из настроек", "[hook \"lint\"]\n\tevent = pre-commit\n\tevent = commit-msg\n\tcommand = exit 1\n"},
		{"атрибут -diff", "[core]\n\tattributesFile = " + noDiff + "\n"},
		{"diff.<драйвер>.binary", "[diff \"up\"]\n\tbinary = true\n[core]\n\tattributesFile = " + attrs + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := ocRepo(t, nil)
			ocUserConfig(t, tc.config)
			ocCycle(t, dir)
		})
	}
}

// Внешний дифф бывает задан и переменной окружения.
func TestOwnGitIgnoresExternalDiffEnv(t *testing.T) {
	dir := ocRepo(t, nil)
	t.Setenv("GIT_EXTERNAL_DIFF", "echo EXTERNAL")
	t.Setenv("GIT_DIFF_OPTS", "-u0")
	ocCycle(t, dir)
}

// Настройки передаются и парами GIT_CONFIG_KEY_n / GIT_CONFIG_VALUE_n.
func TestOwnGitIgnoresConfigEnv(t *testing.T) {
	dir := ocRepo(t, nil)
	t.Setenv("GIT_CONFIG_COUNT", "2")
	t.Setenv("GIT_CONFIG_KEY_0", "diff.noprefix")
	t.Setenv("GIT_CONFIG_VALUE_0", "true")
	t.Setenv("GIT_CONFIG_KEY_1", "core.hooksPath")
	hooks := t.TempDir()
	ocWrite(t, filepath.Join(hooks, "commit-msg"), "#!/bin/sh\nexit 1\n", 0o755)
	t.Setenv("GIT_CONFIG_VALUE_1", hooks)
	ocCycle(t, dir)
}

// CommitFiles возвращает дифф для отчёта: он тоже не зависит от вида вывода, а diff.relative
// не отбрасывает файлы вне подкаталога, из которого запущен fibe.
func TestOwnGitCommitFilesPatch(t *testing.T) {
	dir := ocRepo(t, nil)
	ocUserConfig(t, "[diff]\n\texternal = echo EXTERNAL\n\tnoprefix = true\n\trelative = true\n[color]\n\tui = always\n")
	_, patch, err := NewRepo(filepath.Join(dir, "sub")).CommitFiles(context.Background(), CommitFilesOptions{
		TaskID: "t", Name: "x", Parent: ocGit(t, dir, "rev-parse", "HEAD"), Files: map[string][]byte{"top.go": []byte("package a\n")}, Message: "m",
	})
	if err != nil || !strings.Contains(patch, "\n+++ b/top.go\n") {
		t.Fatalf("патч: %v\n%q", err, patch)
	}
}

// Хуки в рабочей копии — код репозитория и кандидата: git самого fibe их не исполняет.
func TestOwnGitSkipsRepositoryHooks(t *testing.T) {
	mark := filepath.Join(t.TempDir(), "ran")
	hook := "#!/bin/sh\necho \"$0\" >> '" + mark + "'\n"
	dir := ocRepo(t, map[string]string{
		".githooks/pre-commit": hook, ".githooks/post-commit": hook, ".githooks/post-checkout": hook,
		".githooks/post-index-change": hook, ".githooks/reference-transaction": hook,
	})
	ocUserConfig(t, "[core]\n\thooksPath = .githooks\n")
	ocCycle(t, dir)
	if ran, err := os.ReadFile(mark); err == nil {
		t.Fatalf("исполнились хуки рабочей копии:\n%s", ran)
	}
}

// Программа слежения за файлами из настроек пользователя, заданная относительным путём.
func TestOwnGitSkipsFsmonitor(t *testing.T) {
	mark := filepath.Join(t.TempDir(), "ran")
	dir := ocRepo(t, map[string]string{"mon.sh": "#!/bin/sh\necho ran >> '" + mark + "'\nexit 1\n"})
	ocUserConfig(t, "[core]\n\tfsmonitor = ./mon.sh\n")
	ocCycle(t, dir)
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("исполнился core.fsmonitor рабочей копии")
	}
}

// Закоммиченный каталог, похожий на bare-репозиторий, — не репозиторий.
func TestOwnGitRefusesEmbeddedBare(t *testing.T) {
	ocUserConfig(t, "")
	mark := filepath.Join(t.TempDir(), "ran")
	dir := ocRepo(t, map[string]string{
		"evil/HEAD": "ref: refs/heads/main\n", "evil/objects/keep": "x", "evil/refs/keep": "x",
		"evil/config": "[core]\n\trepositoryformatversion = 0\n\tbare = false\n\tworktree = ..\n\tfsmonitor = \"touch '" + mark + "'; false\"\n",
	})
	evil := filepath.Join(dir, "evil")
	if _, err := NewRepo(evil).ResolveRef(context.Background(), "HEAD"); err == nil {
		t.Error("ResolveRef во вложенном bare-репозитории должен вернуть ошибку")
	}
	if _, err := Run(context.Background(), evil, nil, nil, "status"); err == nil || !strings.Contains(err.Error(), "exit status") {
		t.Errorf("git status во вложенном bare-репозитории: %v", err)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("исполнилась команда из config вложенного репозитория")
	}
}

// Рабочее дерево, привязанное к bare-репозиторию, — обычный способ работы.
func TestOwnGitWorksInWorktreeOfBare(t *testing.T) {
	ocUserConfig(t, "")
	src := ocRepo(t, nil)
	root := t.TempDir()
	ocGit(t, root, "clone", "-q", "--bare", src, "repo.git")
	ocGit(t, filepath.Join(root, "repo.git"), "worktree", "add", "-q", "-b", "work", filepath.Join(root, "work"))
	ocCycle(t, filepath.Join(root, "work"))
}

// Настройка вызывающего действует: свои -c идут после общих.
func TestRunKeepsCallerConfig(t *testing.T) {
	dir := ocRepo(t, nil)
	res, err := Run(context.Background(), dir, nil, []byte("текст"), "-c", "core.abbrev=12", "config", "core.abbrev")
	if err != nil || strings.TrimSpace(string(res.Stdout)) != "12" {
		t.Fatalf("core.abbrev: %q, %v", res.Stdout, err)
	}
	res, err = Run(context.Background(), dir, nil, []byte("текст"), "hash-object", "--stdin")
	if err != nil || len(strings.TrimSpace(string(res.Stdout))) < 40 {
		t.Fatalf("stdin: %q, %v", res.Stdout, err)
	}
	res, err = Run(context.Background(), dir, append(os.Environ(), "GIT_AUTHOR_NAME=кто-то", "GIT_AUTHOR_EMAIL=k@local"), nil, "var", "GIT_AUTHOR_IDENT")
	if err != nil || !strings.Contains(string(res.Stdout), "кто-то") {
		t.Fatalf("окружение вызывающего: %q", res.Stdout)
	}
}

// Переменные GIT_*_PATHSPECS меняют смысл путей «:/» и «:(literal)»: с ними проверка
// отслеживаемого конфига молча не находила его, а чтение из индекса — файла.
func TestOwnGitIgnoresPathspecEnv(t *testing.T) {
	for _, name := range []string{"GIT_LITERAL_PATHSPECS", "GIT_GLOB_PATHSPECS", "GIT_NOGLOB_PATHSPECS", "GIT_ICASE_PATHSPECS"} {
		t.Run(name, func(t *testing.T) {
			ocUserConfig(t, "")
			dir := ocRepo(t, map[string]string{".fibe/profiles.yaml": "profiles: {}\n"})
			ctx := context.Background()
			t.Setenv(name, "1")
			if tracked, err := NewRepo(dir).TracksFibeConfig(ctx); err != nil || !tracked {
				t.Errorf("TracksFibeConfig = %v, %v; ожидали true", tracked, err)
			}
			ws, err := NewRepo(dir).CreateWorkspace(ctx, WorkspaceOptions{TaskID: "p", Name: "c1", BaseCommit: "HEAD"})
			if err != nil {
				t.Fatal(err)
			}
			if got, err := ws.ReadStaged(ctx, "sub/a.go"); err != nil || string(got) != ocBase {
				t.Errorf("ReadStaged = %q, %v", got, err)
			}
		})
	}
}

// Хуки git 2.54 задаются прямо в настройках, core.hooksPath на них не действует.
// Команда относительным путём — файл рабочей копии, в ветке результата — уже код кандидата.
func TestOwnGitSkipsConfigHooks(t *testing.T) {
	mark := filepath.Join(t.TempDir(), "ran")
	dir := ocRepo(t, map[string]string{"lint.sh": "#!/bin/sh\necho \"$PWD\" >> '" + mark + "'\n"})
	config := ""
	for _, event := range []string{"pre-commit", "prepare-commit-msg", "commit-msg", "post-commit", "post-checkout", "post-index-change", "reference-transaction"} {
		config += "[hook \"Имя." + event + "=x y\"]\n\tevent = " + event + "\n\tcommand = ./lint.sh\n"
	}
	ocUserConfig(t, config)
	// Настройка самого пользователя в окружении не теряется и не перекрывает номера наших.
	t.Setenv("GIT_CONFIG_COUNT", " 1") // пробел впереди git принимает
	t.Setenv("GIT_CONFIG_KEY_0", "core.abbrev")
	t.Setenv("GIT_CONFIG_VALUE_0", "12")
	ocCycle(t, dir)
	res, err := Run(context.Background(), dir, nil, nil, "rev-parse", "--short", "HEAD")
	if got := strings.TrimSpace(string(res.Stdout)); err != nil || len(got) != 12 {
		t.Errorf("настройка пользователя из окружения потеряна: %q, %v", got, err)
	}
	if ran, err := os.ReadFile(mark); err == nil {
		t.Fatalf("исполнились хуки из настроек:\n%s", ran)
	}
}

// Испорченные настройки — ошибка с причиной git, а не молчаливый запуск с хуками.
func TestOwnGitReportsBrokenConfig(t *testing.T) {
	dir := ocRepo(t, nil)
	ocUserConfig(t, "[broken\n")
	res, err := Run(context.Background(), dir, nil, nil, "status")
	if err == nil || !strings.Contains(string(res.Stderr), "config") {
		t.Errorf("Run: %v, %q", err, res.Stderr)
	}
	if _, err := GuardEnv(context.Background(), dir, os.Environ()); err == nil || !strings.Contains(err.Error(), "bad config") {
		t.Errorf("GuardEnv: %v", err)
	}
}

// Двоичный файл и файл с атрибутом -diff из самого репозитория: патч применим.
func TestOwnGitBinaryPatch(t *testing.T) {
	ocUserConfig(t, "")
	dir := ocRepo(t, map[string]string{".gitattributes": "go.sum -diff\n", "go.sum": "a v1 h1:x=\n"})
	ctx := context.Background()
	repo := NewRepo(dir)
	base := ocGit(t, dir, "rev-parse", "HEAD")
	for id, isolated := range map[string]bool{"linked": false, "snapshot": true} {
		ws, err := repo.CreateWorkspace(ctx, WorkspaceOptions{TaskID: id, Name: "c1", BaseCommit: base, IsolatedSnapshot: isolated})
		if err != nil {
			t.Fatal(err)
		}
		ocWrite(t, filepath.Join(ws.Path, "go.sum"), "a v1 h1:x=\nb v1 h1:y=\n", 0o644)
		ocWrite(t, filepath.Join(ws.Path, "logo.png"), "\x89PNG\x00\x01", 0o644)
		diff, err := ws.Diff(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := repo.CreateResultBranch(ctx, ResultBranchOptions{TaskID: id, BaseCommit: base, FrozenBase: base, WinnerPatch: diff.Patch, CommitMsg: "m"}); err != nil {
			t.Fatalf("%s: ветка: %v\n%s", id, err, diff.Patch)
		}
		if got := ocGit(t, dir, "show", "fibe/"+id+":go.sum"); got != "a v1 h1:x=\nb v1 h1:y=" {
			t.Errorf("%s: go.sum в ветке: %q", id, got)
		}
		if got := ocGit(t, dir, "show", "fibe/"+id+":logo.png"); got != "\x89PNG\x00\x01" {
			t.Errorf("%s: logo.png в ветке: %q", id, got)
		}
	}
}

func TestTextPatch(t *testing.T) {
	text := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-GIT binary patch\n+x\n"
	if got := TextPatch(text); got != text {
		t.Errorf("патч без двоичных файлов изменился: %q", got)
	}
	binary := "diff --git a/l.png b/l.png\nnew file mode 100644\nindex 0..1\nGIT binary patch\nliteral 5\nMcmZSECRET\n\nliteral 0\nHcmV?d00001\n\n"
	got := TextPatch(binary + text)
	if strings.Contains(got, "SECRET") || strings.Contains(got, "HcmV") {
		t.Errorf("двоичное содержимое осталось: %q", got)
	}
	if !strings.Contains(got, "diff --git a/l.png b/l.png\nnew file mode 100644") || !strings.HasSuffix(got, text) {
		t.Errorf("потерян заголовок или текстовая часть: %q", got)
	}
	if got := TextPatch(text + binary); !strings.HasPrefix(got, text) || strings.Contains(got, "SECRET") {
		t.Errorf("двоичный файл последним: %q", got)
	}
}

// Программы из настроек пользователя видят каталог команды, а не каталог запуска fibe.
func TestOwnGitSetsPWD(t *testing.T) {
	dir := ocRepo(t, nil)
	attrs := filepath.Join(t.TempDir(), "attributes")
	ocWrite(t, attrs, "*.env filter=env\n", 0o644)
	ocUserConfig(t, "[core]\n\tattributesFile = "+attrs+"\n[filter \"env\"]\n\tclean = /usr/bin/env\n")
	t.Setenv("PWD", "/shell/cwd")
	ocWrite(t, filepath.Join(dir, "x.env"), "x\n", 0o644)
	for name, env := range map[string][]string{"окружение процесса": nil, "своё": os.Environ()} {
		res, err := Run(context.Background(), dir, env, nil, "hash-object", "-w", "x.env")
		if err != nil {
			t.Fatal(err)
		}
		if got := ocGit(t, dir, "cat-file", "blob", strings.TrimSpace(string(res.Stdout))); strings.Contains(got, "PWD=/shell/cwd") {
			t.Errorf("%s: фильтр получил каталог запуска fibe", name)
		}
	}
}
