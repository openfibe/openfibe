package toolchain

// Подпроекты монорепозитория (swarm-subprojects): каталоги с манифестом одного
// встроенного набора, когда в корне манифеста нет.

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// listLimit — сколько подпроектов называют ошибка и сводка.
const listLimit = 20

// dirCharsRe — допустимый путь подпроекта: имя попадает в команду оболочки.
var dirCharsRe = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

// skipDirs — каталоги, где подпроекты не ищутся: зависимости и данные тестов.
var skipDirs = []string{"node_modules", "vendor", "testdata"}

// ProjectsError — в корне нет манифеста, а подпроектов несколько: нужен выбор.
// Разворачивается в ErrNoToolchain: набора проекта как такового нет.
type ProjectsError struct {
	Projects []Toolchain
}

func (e *ProjectsError) Error() string {
	return fmt.Sprintf("%s: several projects in the repository: %s; choose one with fibe run --project <dir>, let the planner of fibe plan and fibe do choose it, or %s",
		ErrNoToolchain, listProjects(e.Projects), toolchainKeyHint)
}

func (e *ProjectsError) Unwrap() error { return ErrNoToolchain }

// listProjects — «a (go), b (node)», не больше listLimit, с общим числом.
func listProjects(ps []Toolchain) string {
	var parts []string
	for i, p := range ps {
		if i == listLimit {
			break
		}
		parts = append(parts, p.Dir+" ("+p.Name+")")
	}
	s := strings.Join(parts, ", ")
	if len(ps) > listLimit {
		s += fmt.Sprintf(" and %d more, %d in total", len(ps)-listLimit, len(ps))
	}
	return s
}

// Summary — строка подпроектов для fibe doctor и настроек приложения.
func Summary(ps []Toolchain) string {
	return fmt.Sprintf("subprojects (%d): %s", len(ps), listProjects(ps))
}

// Projects — подпроекты репозитория repo по коммиту ref ("" — HEAD), по порядку путей.
// Корень в список не входит.
func Projects(ctx context.Context, repo, ref string) ([]Toolchain, error) {
	if ref == "" {
		ref = "HEAD"
	}
	res, err := gitx.Run(ctx, repo, nil, nil, "ls-tree", "-r", "--name-only", "-z", ref+"^{tree}", "--")
	if err != nil || res.ExitCode != 0 {
		msg := strings.TrimSpace(string(res.Stderr))
		if err != nil {
			return nil, fmt.Errorf("list the project files in %s: %s: %w", ref, msg, err)
		}
		return nil, fmt.Errorf("list the project files in %s: %s (exit code %d)", ref, msg, res.ExitCode)
	}
	byDir := map[string][]string{}
	for _, p := range strings.Split(string(res.Stdout), "\x00") {
		dir, name := path.Split(p)
		dir = strings.TrimSuffix(dir, "/")
		if dir == "" || !manifestName(name) || !projectDir(dir) {
			continue
		}
		byDir[dir] = append(byDir[dir], name)
	}
	// lock-файл node ищется среди всех файлов каталога: нужен второй проход.
	locks := map[string]bool{}
	for _, p := range strings.Split(string(res.Stdout), "\x00") {
		if dir, name := path.Split(p); name == nodeLock {
			locks[strings.TrimSuffix(dir, "/")] = true
		}
	}
	var out []Toolchain
	for dir, names := range byDir {
		hits := detect(names)
		if len(hits) != 1 {
			continue
		}
		var files []string
		for _, f := range hits[0].files {
			files = append(files, dir+"/"+f)
		}
		var lock []string
		if locks[dir] {
			lock = []string{nodeLock}
		}
		tc := inDir(withLock(clone(hits[0].tc), lock), dir)
		tc.Source = sourceManifest + strings.Join(files, ", ")
		out = append(out, tc)
	}
	slices.SortFunc(out, func(a, b Toolchain) int { return strings.Compare(a.Dir, b.Dir) })
	return out, nil
}

// manifestName — имя манифеста какого-либо встроенного набора.
func manifestName(name string) bool {
	for _, b := range builtins {
		if slices.Contains(b.manifests, name) || slices.Contains(b.weak, name) {
			return true
		}
	}
	return false
}

// projectDir — каталог годится в подпроекты: без зависимостей, скрытых
// каталогов и символов, опасных для оболочки.
func projectDir(dir string) bool {
	if !dirCharsRe.MatchString(dir) {
		return false
	}
	for _, seg := range strings.Split(dir, "/") {
		if seg == "" || strings.HasPrefix(seg, ".") || strings.HasPrefix(seg, "-") || slices.Contains(skipDirs, seg) {
			return false
		}
	}
	return true
}

// inDir — набор, работающий в каталоге dir: проверка и setup там же, зависимости
// в нём, подсказка о тестах называет каталог, зондов нет.
func inDir(tc Toolchain, dir string) Toolchain {
	tc.Dir = dir
	tc.Check = tc.Cmd(tc.Check)
	if tc.Setup != "" {
		tc.Setup = tc.Cmd(tc.Setup)
	}
	for i, d := range tc.Deps {
		tc.Deps[i] = dir + "/" + d
	}
	tc.TestHint = "The project is in " + dir + "/: its check and commands run there. " + tc.TestHint
	tc.Probes = false
	return tc
}

// Cmd — команда оболочки c в каталоге набора; у корня — без изменений.
func (t Toolchain) Cmd(c string) string {
	if t.Dir == "" {
		return c
	}
	// "./" — иначе cd искал бы каталог по CDPATH пользователя (ревью).
	return "cd './" + t.Dir + "' && " + c
}

// Pick — подпроект с каталогом dir из списка ps.
func Pick(ps []Toolchain, dir string) (Toolchain, error) {
	dir = strings.Trim(strings.TrimPrefix(strings.TrimSpace(dir), "./"), "/")
	for _, p := range ps {
		if p.Dir == dir {
			return clone(p), nil
		}
	}
	if len(ps) == 0 {
		return Toolchain{}, fmt.Errorf("project %q not found: the repository has no subprojects", dir)
	}
	return Toolchain{}, fmt.Errorf("project %q not found; the repository projects: %s", dir, listProjects(ps))
}

// anywhere — шаблоны тестов всех встроенных наборов, действующие в любом каталоге.
func anywhere() []string {
	var out []string
	for _, b := range builtins {
		for _, p := range b.tc.Tests {
			if strings.HasPrefix(p, "**/") {
				out = append(out, p)
			}
		}
	}
	return out
}
