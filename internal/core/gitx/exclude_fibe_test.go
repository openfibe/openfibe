package gitx_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Замороженные тесты change'а exclude-fibe-dir: каталог .fibe/ исключается из учёта git
// целевого репозитория до того, как под ним что-либо создаётся. Хелперы — с префиксом xf.

const xfLine = ".fibe/"

func xfGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v в %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// xfRepo создаёт репозиторий с одним коммитом и возвращает обёртку и корень.
func xfRepo(t *testing.T) (*gitx.Repo, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	xfGit(t, root, "init", "-q", "-b", "main")
	xfGit(t, root, "config", "user.email", "t@example.invalid")
	xfGit(t, root, "config", "user.name", "t")
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	xfGit(t, root, "add", "-A")
	xfGit(t, root, "commit", "-qm", "init")
	return gitx.NewRepo(root), root
}

func xfExclude(root string) string {
	return filepath.Join(root, ".git", "info", "exclude")
}

// xfCount — число строк файла, равных «.fibe/».
func xfCount(t *testing.T, path string) int {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("чтение %s: %v", path, err)
	}
	n := 0
	for _, l := range strings.Split(string(raw), "\n") {
		if l == xfLine {
			n++
		}
	}
	return n
}

// xfWorkspace создаёт рабочую копию и оставляет её на диске до конца теста.
func xfWorkspace(t *testing.T, repo *gitx.Repo, name string) *gitx.Workspace {
	t.Helper()
	ws, err := repo.CreateWorkspace(context.Background(), gitx.WorkspaceOptions{TaskID: "xf", Name: name, BaseCommit: "HEAD"})
	if err != nil {
		t.Fatalf("CreateWorkspace(%s): %v", name, err)
	}
	t.Cleanup(func() { _ = ws.Cleanup(context.Background()) })
	return ws
}

func xfAssertNoFibeInStatus(t *testing.T, root string) {
	t.Helper()
	if st := xfGit(t, root, "status", "--porcelain"); strings.Contains(st, ".fibe") {
		t.Fatalf("git status показывает .fibe:\n%s", st)
	}
}

func TestXfWorkspaceAddsExcludeLine(t *testing.T) {
	repo, root := xfRepo(t)
	xfWorkspace(t, repo, "c1")
	if n := xfCount(t, xfExclude(root)); n != 1 {
		t.Fatalf("строк %q в info/exclude: %d, ожидали 1", xfLine, n)
	}
	if _, err := os.Stat(filepath.Join(root, ".fibe", "wt", "xf-c1")); err != nil {
		t.Fatalf("рабочая копия должна лежать под .fibe/wt: %v", err)
	}
	xfAssertNoFibeInStatus(t, root)
}

func TestXfKeepsPreviousContentWithoutTrailingNewline(t *testing.T) {
	repo, root := xfRepo(t)
	if err := os.WriteFile(xfExclude(root), []byte("*.log"), 0o644); err != nil {
		t.Fatal(err)
	}
	xfWorkspace(t, repo, "c1")
	raw, err := os.ReadFile(xfExclude(root))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(raw), "*.log\n") {
		t.Fatalf("прежнее содержимое должно остаться отдельной строкой:\n%q", raw)
	}
	if n := xfCount(t, xfExclude(root)); n != 1 {
		t.Fatalf("строк %q: %d, ожидали 1:\n%q", xfLine, n, raw)
	}
	if !strings.HasSuffix(string(raw), "\n") {
		t.Fatalf("файл должен кончаться переводом строки:\n%q", raw)
	}
}

func TestXfRepeatDoesNotDuplicate(t *testing.T) {
	repo, root := xfRepo(t)
	xfWorkspace(t, repo, "c1")
	xfWorkspace(t, repo, "c2")
	xfWorkspace(t, repo, "c1") // повтор того же имени
	if n := xfCount(t, xfExclude(root)); n != 1 {
		t.Fatalf("строк %q после трёх рабочих копий: %d, ожидали 1", xfLine, n)
	}
}

func TestXfAlreadyExcludedByUserFileUntouched(t *testing.T) {
	// Строки сравниваются по правилам git: завершающий \r и пробелы в конце не в счёт.
	for i, content := range []string{
		"# мои правила\n.fibe/\n",
		".fibe\n*.log\n",
		"*.log\n.fibe/  \n",    // пробелы в конце
		"*.log\r\n.fibe\r\n",   // CRLF
		"*.log\r\n.fibe/ \r\n", // пробел в конце и CRLF
		"*.log\n.fibe/",        // без завершающего перевода строки
	} {
		t.Run(fmt.Sprintf("вариант-%d", i), func(t *testing.T) {
			repo, root := xfRepo(t)
			if err := os.WriteFile(xfExclude(root), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			xfWorkspace(t, repo, "c1")
			raw, err := os.ReadFile(xfExclude(root))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(raw, []byte(content)) {
				t.Fatalf("файл не должен меняться:\nбыло  %q\nстало %q", content, raw)
			}
			xfAssertNoFibeInStatus(t, root) // строка действительно исключает каталог для git
		})
	}
}

// Строки, которые git исключающими не считает (начало строки значимо, табуляция в конце
// не обрезается, \r считается только последним символом строки), — строка дописывается.
func TestXfLinesGitDoesNotHonorDoNotCount(t *testing.T) {
	for i, content := range []string{
		"  .fibe/\n",  // пробелы в начале
		"\t.fibe\n",   // табуляция в начале
		".fibe/\t\n",  // табуляция в конце
		".fibe/\r \n", // \r не последний символ строки
		" .fibe/  \n", // пробелы с обеих сторон
	} {
		t.Run(fmt.Sprintf("вариант-%d", i), func(t *testing.T) {
			repo, root := xfRepo(t)
			if err := os.WriteFile(xfExclude(root), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			xfWorkspace(t, repo, "c1")
			raw, err := os.ReadFile(xfExclude(root))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(string(raw), content) {
				t.Fatalf("прежнее содержимое должно сохраниться:\n%q", raw)
			}
			if n := xfCount(t, xfExclude(root)); n != 1 {
				t.Fatalf("строк %q: %d, ожидали 1:\n%q", xfLine, n, raw)
			}
			xfAssertNoFibeInStatus(t, root)
		})
	}
}

// Строка с якорем и строки, где .fibe только упомянут, каталог не исключают — строка дописывается.
func TestXfSimilarLinesDoNotCount(t *testing.T) {
	repo, root := xfRepo(t)
	content := "/.fibe/\n/.fibe\n# .fibe/\n.fibe/runs/\n!.fibe/\nx.fibe\n"
	if err := os.WriteFile(xfExclude(root), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	xfWorkspace(t, repo, "c1")
	raw, err := os.ReadFile(xfExclude(root))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(raw), content) {
		t.Fatalf("прежнее содержимое должно сохраниться:\n%q", raw)
	}
	if n := xfCount(t, xfExclude(root)); n != 1 {
		t.Fatalf("строк %q: %d, ожидали 1:\n%q", xfLine, n, raw)
	}
}

func TestXfInfoDirMissing(t *testing.T) {
	repo, root := xfRepo(t)
	info := filepath.Join(root, ".git", "info")
	if err := os.Rename(info, filepath.Join(t.TempDir(), "info-away")); err != nil {
		t.Fatal(err)
	}
	xfWorkspace(t, repo, "c1")
	if n := xfCount(t, xfExclude(root)); n != 1 {
		t.Fatalf("строк %q в созданном info/exclude: %d, ожидали 1", xfLine, n)
	}
	xfAssertNoFibeInStatus(t, root)
}

func TestXfLinkedWorktreeRootWritesCommonDir(t *testing.T) {
	_, mainRoot := xfRepo(t)
	linked := filepath.Join(t.TempDir(), "linked")
	xfGit(t, mainRoot, "worktree", "add", "-q", "--detach", linked, "HEAD")

	repo := gitx.NewRepo(linked)
	xfWorkspace(t, repo, "c1")
	if n := xfCount(t, xfExclude(mainRoot)); n != 1 {
		t.Fatalf("строк %q в info/exclude общего каталога git: %d, ожидали 1", xfLine, n)
	}
	if _, err := os.Stat(filepath.Join(linked, ".fibe", "wt", "xf-c1")); err != nil {
		t.Fatalf("рабочая копия должна лежать под .fibe/wt связанной копии: %v", err)
	}
	xfAssertNoFibeInStatus(t, linked)
}

func TestXfUnwritableExcludeFailsBeforeCreatingAnything(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root пишет в файл без права записи")
	}
	repo, root := xfRepo(t)
	if err := os.Chmod(xfExclude(root), 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(xfExclude(root), 0o644) })

	ws, err := repo.CreateWorkspace(context.Background(), gitx.WorkspaceOptions{TaskID: "xf", Name: "c1", BaseCommit: "HEAD"})
	if err == nil {
		_ = ws.Cleanup(context.Background())
		t.Fatal("ожидали ошибку: info/exclude нельзя дописать")
	}
	if want := filepath.Join(".git", "info", "exclude"); !strings.Contains(err.Error(), want) {
		t.Fatalf("в ошибке должен быть путь %s: %v", want, err)
	}
	if _, sErr := os.Lstat(filepath.Join(root, ".fibe")); !os.IsNotExist(sErr) {
		t.Fatalf("под .fibe ничего не должно быть создано (lstat: %v)", sErr)
	}
}

func TestXfReadOnlyExcludeWithLinePresentWorks(t *testing.T) {
	repo, root := xfRepo(t)
	if err := os.WriteFile(xfExclude(root), []byte(".fibe/\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(xfExclude(root), 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(xfExclude(root), 0o644) })
	xfWorkspace(t, repo, "c1")
	xfAssertNoFibeInStatus(t, root)
}

func TestXfUnreadableExcludeFailsBeforeCreatingAnything(t *testing.T) {
	cases := map[string]func(t *testing.T, path string){
		"каталог на месте файла": func(t *testing.T, path string) {
			if err := os.Rename(path, filepath.Join(t.TempDir(), "exclude-away")); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"файл без права чтения": func(t *testing.T, path string) {
			if os.Geteuid() == 0 {
				t.Skip("root читает файл без права чтения")
			}
			if err := os.Chmod(path, 0o200); err != nil { // писать можно, читать нельзя
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
		},
	}
	for name, prepare := range cases {
		t.Run(name, func(t *testing.T) {
			repo, root := xfRepo(t)
			prepare(t, xfExclude(root))
			ws, err := repo.CreateWorkspace(context.Background(), gitx.WorkspaceOptions{TaskID: "xf", Name: "c1", BaseCommit: "HEAD"})
			if err == nil {
				_ = ws.Cleanup(context.Background())
				t.Fatal("ожидали ошибку: info/exclude нельзя прочитать")
			}
			if want := filepath.Join(".git", "info", "exclude"); !strings.Contains(err.Error(), want) {
				t.Fatalf("в ошибке должен быть путь %s: %v", want, err)
			}
			if _, sErr := os.Lstat(filepath.Join(root, ".fibe")); !os.IsNotExist(sErr) {
				t.Fatalf("под .fibe ничего не должно быть создано (lstat: %v)", sErr)
			}
		})
	}
}

func TestXfEmptyExcludeGetsSingleLineWithoutLeadingBlank(t *testing.T) {
	repo, root := xfRepo(t)
	if err := os.WriteFile(xfExclude(root), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	xfWorkspace(t, repo, "c1")
	raw, err := os.ReadFile(xfExclude(root))
	if err != nil {
		t.Fatal(err)
	}
	if n := xfCount(t, xfExclude(root)); n != 1 || strings.HasPrefix(string(raw), "\n") {
		t.Fatalf("ожидали одну строку %q без пустой строки в начале:\n%q", xfLine, raw)
	}
}

// Корень целевого репозитория — подкаталог рабочего дерева git: каталог .fibe появляется
// в подкаталоге и всё равно не виден git.
func TestXfSubdirectoryRootIsExcluded(t *testing.T) {
	_, top := xfRepo(t)
	sub := filepath.Join(top, "svc", "api")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "s.txt"), []byte("s\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	xfGit(t, top, "add", "-A")
	xfGit(t, top, "commit", "-qm", "sub")

	repo := gitx.NewRepo(sub)
	xfWorkspace(t, repo, "c1")
	if _, err := os.Stat(filepath.Join(sub, ".fibe", "wt", "xf-c1")); err != nil {
		t.Fatalf("рабочая копия должна лежать под .fibe/wt подкаталога: %v", err)
	}
	if n := xfCount(t, xfExclude(top)); n != 1 {
		t.Fatalf("строк %q в info/exclude: %d, ожидали 1", xfLine, n)
	}
	xfAssertNoFibeInStatus(t, top)
}

// Корень задан через символическую ссылку на подкаталог рабочего дерева: git отсчитывает
// относительный путь info/exclude от физического каталога, и строка должна попасть в этот
// репозиторий, а не в каталог над ним.
func TestXfSymlinkedSubdirectoryRootIsExcluded(t *testing.T) {
	_, top := xfRepo(t)
	sub := filepath.Join(top, "svc", "api")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "s.txt"), []byte("s\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(top, "link")
	if err := os.Symlink(filepath.Join("svc", "api"), link); err != nil {
		t.Skipf("символические ссылки недоступны: %v", err)
	}
	xfGit(t, top, "add", "-A")
	xfGit(t, top, "commit", "-qm", "sub")

	repo := gitx.NewRepo(link)
	xfWorkspace(t, repo, "c1")
	if _, err := os.Stat(filepath.Join(sub, ".fibe", "wt", "xf-c1")); err != nil {
		t.Fatalf("рабочая копия должна лежать под .fibe/wt подкаталога: %v", err)
	}
	if n := xfCount(t, xfExclude(top)); n != 1 {
		t.Fatalf("строк %q в info/exclude репозитория: %d, ожидали 1", xfLine, n)
	}
	if _, err := os.Lstat(filepath.Join(filepath.Dir(top), ".git")); !os.IsNotExist(err) {
		t.Fatalf("вне репозитория не должно появиться каталога .git (lstat: %v)", err)
	}
	xfAssertNoFibeInStatus(t, top)
}

// Новый файл кандидата под .fibe/ в связанной рабочей копии не входит в её дифф.
func TestXfCandidateFilesUnderFibeStayOutOfDiff(t *testing.T) {
	repo, _ := xfRepo(t)
	ws := xfWorkspace(t, repo, "c1")
	if err := os.MkdirAll(filepath.Join(ws.Path, ".fibe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws.Path, ".fibe", "x.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws.Path, "b.txt"), []byte("b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := ws.Diff(context.Background())
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if !strings.Contains(d.Patch, "b.txt") {
		t.Fatalf("дифф должен содержать b.txt:\n%s", d.Patch)
	}
	if strings.Contains(d.Patch, ".fibe") {
		t.Fatalf("дифф не должен содержать путей под .fibe:\n%s", d.Patch)
	}
}

func TestXfPrepareFrozenBaseExcludes(t *testing.T) {
	repo, root := xfRepo(t)
	if err := os.WriteFile(filepath.Join(root, "x_test.go"), []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repo.PrepareFrozenBase(context.Background(), "xf", "HEAD", []string{"x_test.go"}); err != nil {
		t.Fatalf("PrepareFrozenBase: %v", err)
	}
	if n := xfCount(t, xfExclude(root)); n != 1 {
		t.Fatalf("строк %q после PrepareFrozenBase: %d, ожидали 1", xfLine, n)
	}
}

func TestXfCommitFilesAndResultBranchExclude(t *testing.T) {
	repo, root := xfRepo(t)
	_, patch, err := repo.CommitFiles(context.Background(), gitx.CommitFilesOptions{
		TaskID: "xf", Name: "cf", Parent: "HEAD", Files: map[string][]byte{"n.txt": []byte("n\n")}, Message: "n",
	})
	if err != nil {
		t.Fatalf("CommitFiles: %v", err)
	}
	if n := xfCount(t, xfExclude(root)); n != 1 {
		t.Fatalf("строк %q после CommitFiles: %d, ожидали 1", xfLine, n)
	}

	// Пользователь стёр файл — сборка ветки результата дописывает строку заново.
	if err := os.WriteFile(xfExclude(root), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repo.CreateResultBranch(context.Background(), gitx.ResultBranchOptions{
		TaskID: "xf", BaseCommit: "HEAD", WinnerPatch: patch, CommitMsg: "result",
	}); err != nil {
		t.Fatalf("CreateResultBranch: %v", err)
	}
	if n := xfCount(t, xfExclude(root)); n != 1 {
		t.Fatalf("строк %q после CreateResultBranch: %d, ожидали 1", xfLine, n)
	}
}

func TestXfConcurrentWorkspacesSingleLine(t *testing.T) {
	repo, root := xfRepo(t)
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ws, err := repo.CreateWorkspace(context.Background(), gitx.WorkspaceOptions{TaskID: "xf", Name: fmt.Sprintf("p%d", i), BaseCommit: "HEAD"})
			if err == nil {
				defer func() { _ = ws.Cleanup(context.Background()) }()
			}
			errs[i] = err
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("CreateWorkspace p%d: %v", i, err)
		}
	}
	if n := xfCount(t, xfExclude(root)); n != 1 {
		t.Fatalf("строк %q после восьми параллельных рабочих копий: %d, ожидали 1", xfLine, n)
	}
}

// Вложенный репозиторий, оставшийся под .fibe/, не исполняет свои настройки при командах
// git пользователя и не попадает в индекс (настоящий git).
func TestXfNestedRepoUnderFibeNotExecutedByUserGit(t *testing.T) {
	repo, root := xfRepo(t)
	xfWorkspace(t, repo, "c1")

	marker := filepath.Join(t.TempDir(), "marker")
	hook := filepath.Join(t.TempDir(), "hook.sh")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(root, ".fibe", "wt", "left", "n")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	xfGit(t, nested, "init", "-q")
	xfGit(t, nested, "config", "user.email", "t@example.invalid")
	xfGit(t, nested, "config", "user.name", "t")
	if err := os.WriteFile(filepath.Join(nested, "f"), []byte("f\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	xfGit(t, nested, "add", "f")
	xfGit(t, nested, "commit", "-qm", "n")
	xfGit(t, nested, "config", "core.fsmonitor", hook) // последним: настройка не должна сработать при подготовке
	if _, err := os.Lstat(marker); err == nil {
		t.Fatal("маркер создан при подготовке теста")
	}

	xfGit(t, root, "add", "-A")
	xfGit(t, root, "status")
	if _, err := os.Lstat(marker); err == nil {
		t.Fatal("git пользователя исполнил core.fsmonitor вложенного репозитория под .fibe")
	}
	if files := xfGit(t, root, "ls-files"); strings.Contains(files, ".fibe") {
		t.Fatalf("в индексе не должно быть путей под .fibe:\n%s", files)
	}
}
