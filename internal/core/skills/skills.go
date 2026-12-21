// Package skills находит и разбирает скиллы формата Agent Skills (SKILL.md),
// выбирает скиллы прогона и рендерит их блок для текста задачи (design §5.3).
//
// Пакет ничего не печатает и не зависит от internal/core/run и cmd/fibe:
// вся диагностика возвращается типизированными структурами (Catalog, Result).
package skills

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/openfibe/openfibe/internal/core/proc"
)

// Root — корень поиска скиллов.
type Root struct {
	Label string // "global" | "agents" | "claude"
	Dir   string
}

// DefaultRoots — корни поиска дизайна §5.3 по порядку: ~/.claude/skills,
// <repo>/.agents/skills, <repo>/.claude/skills. Пустой home — без глобального корня.
func DefaultRoots(home, repoRoot string) []Root {
	roots := make([]Root, 0, 3)
	if home != "" {
		roots = append(roots, Root{Label: GlobalRoot, Dir: filepath.Join(home, ".claude", "skills")})
	}
	roots = append(roots,
		Root{Label: "agents", Dir: filepath.Join(repoRoot, ".agents", "skills")},
		Root{Label: "claude", Dir: filepath.Join(repoRoot, ".claude", "skills")},
	)
	return roots
}

// Skill — выбираемый скилл.
type Skill struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Root        string   `json:"root"` // Label корня
	Dir         string   `json:"dir"`  // абсолютный каталог скилла
	Triggers    []string `json:"triggers,omitempty"`
	Paths       []string `json:"paths,omitempty"`
	ShellCmds   int      `json:"shell_cmds"` // число shell-вставок в теле
	// ShellCommands — команды shell-вставок вне блоков кода, по порядку.
	ShellCommands []string `json:"shell_commands,omitempty"`
	ShellAllowed  bool     `json:"shell_allowed"` // скилл глобального корня, имя есть в skills.allow_shell
	Body          string   `json:"-"`
}

// Shadowed — перекрытый скилл: его имя уже занято выбранным ранее.
type Shadowed struct {
	Name string `json:"name"`
	Dir  string `json:"dir"`
	By   string `json:"by"` // каталог выигравшего
}

// Problem — скилл, который не удалось разобрать: он не выбирается ни явно, ни по триггеру.
type Problem struct {
	Name  string `json:"name"` // имя каталога
	Dir   string `json:"dir"`
	Error string `json:"error"`
}

// Catalog — итог поиска; срезы никогда не nil (в JSON — []).
type Catalog struct {
	Skills            []Skill    `json:"skills"`
	Shadowed          []Shadowed `json:"shadowed"`
	Problems          []Problem  `json:"problems"`
	UnknownAllowShell []string   `json:"unknown_allow_shell"` // имена без выбираемого глобального скилла
}

// GlobalRoot — метка корня ~/.claude/skills: только его скиллы получают skills.allow_shell.
const GlobalRoot = "global"

// Discover обходит корни по порядку и разбирает найденные SKILL.md.
// Коллизия имён решается в порядке поиска: выигрывает первый найденный скилл.
func Discover(roots []Root, allowShell []string) (*Catalog, error) {
	cat := &Catalog{
		Skills:            []Skill{},
		Shadowed:          []Shadowed{},
		Problems:          []Problem{},
		UnknownAllowShell: []string{},
	}
	globalWinner := map[string]bool{} // выигравшие скиллы глобального корня
	// taken — занятые имена: выигравшие скиллы и проблемные каталоги (по имени каталога).
	// Проблемный каталог не уступает имя позже найденной копии: сломанный глобальный
	// скилл не подменяется молча одноимённым из репозитория.
	taken := map[string]string{}
	for _, root := range roots {
		entries, err := os.ReadDir(root.Dir)
		if err != nil {
			// Отсутствующий корень — штатная ситуация: скиллы оттуда просто не берутся.
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("read skills root %s: %w", root.Dir, err)
		}
		// ReadDir отдаёт записи по возрастанию имени: порядок обхода детерминирован.
		for _, entry := range entries {
			dir := filepath.Join(root.Dir, entry.Name())
			abs, aErr := filepath.Abs(dir)
			if aErr != nil {
				cat.Problems = append(cat.Problems, Problem{Name: entry.Name(), Dir: dir, Error: aErr.Error()})
				continue
			}
			problem := func(err error) {
				cat.Problems = append(cat.Problems, Problem{Name: entry.Name(), Dir: dir, Error: err.Error()})
				if _, ok := taken[entry.Name()]; !ok {
					taken[entry.Name()] = abs
				}
			}
			info, statErr := os.Stat(dir) // символьные ссылки разрешаются
			if statErr != nil {
				// Запись есть в корне, но не открывается (висячая ссылка, нет прав):
				// это сломанный скилл, его имя не должно перейти к копии из следующих корней.
				problem(fmt.Errorf("skill directory is unavailable: %w", statErr))
				continue
			}
			if !info.IsDir() {
				continue // обычный файл в корне — не скилл
			}
			skillPath := filepath.Join(dir, "SKILL.md")
			data, rErr := readSkillFile(skillPath)
			if rErr != nil {
				if errors.Is(rErr, os.ErrNotExist) {
					if _, lErr := os.Lstat(skillPath); lErr == nil {
						problem(errors.New("SKILL.md is a dangling link"))
					}
					continue // каталог без SKILL.md — не скилл
				}
				problem(rErr)
				continue
			}
			s, pErr := Parse(entry.Name(), data)
			if pErr != nil {
				problem(pErr)
				continue
			}
			s.Dir = abs
			s.Root = root.Label
			// Разрешение выдаёт владелец своим скиллам: одноимённый скилл из чужого
			// репозитория его не получает, даже если глобального скилла с этим именем нет.
			s.ShellAllowed = root.Label == GlobalRoot && containsString(allowShell, s.Name)
			if by, ok := taken[s.Name]; ok {
				cat.Shadowed = append(cat.Shadowed, Shadowed{Name: s.Name, Dir: abs, By: by})
				continue
			}
			taken[s.Name] = abs
			if root.Label == GlobalRoot {
				globalWinner[s.Name] = true
			}
			cat.Skills = append(cat.Skills, s)
		}
	}
	for _, name := range allowShell {
		if !globalWinner[name] {
			cat.UnknownAllowShell = append(cat.UnknownAllowShell, name)
		}
	}
	return cat, nil
}

// MaxSkillBytes — предел размера SKILL.md; файл больше — проблема разбора.
const MaxSkillBytes = 1 << 20

// readSkillFile читает SKILL.md, только если это обычный файл не больше MaxSkillBytes:
// FIFO или ссылка на устройство не должны вешать поиск или читаться бесконечно.
func readSkillFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("SKILL.md is not a regular file: %s", info.Mode().Type())
	}
	// O_NONBLOCK: FIFO, подложенный между Stat и открытием, не блокирует открытие.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("open SKILL.md: %w", err)
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil {
		return nil, fmt.Errorf("SKILL.md: %w", err)
	} else if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("SKILL.md is not a regular file: %s", fi.Mode().Type())
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxSkillBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read SKILL.md: %w", err)
	}
	if len(data) > MaxSkillBytes {
		return nil, fmt.Errorf("SKILL.md is larger than %d bytes", MaxSkillBytes)
	}
	return data, nil
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// nameRe — допустимое имя скилла: строчные латинские буквы, цифры и дефисы.
var nameRe = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

// shellRe — shell-вставка в теле скилла.
var shellRe = regexp.MustCompile("!`([^`\n]+)`")

// replaceShell применяет fn к shell-вставкам вне огороженных блоков кода.
// Строка, начинающаяся после отступа с ``` или ~~~, копируется как есть: вне блока
// она открывает огороженный блок и запоминает его вид, внутри блока закрывает блок
// только ограждение того же вида (~~~ внутри ```-блока его не закрывает).
// Незакрытый блок тянется до конца тела. Строки внутри блока копируются как есть:
// вставки в них остаются текстом (design §5.3).
func replaceShell(body string, fn func(match string) string) string {
	var out strings.Builder
	inFence := false
	fence := ""
	for _, line := range strings.SplitAfter(body, "\n") {
		trimmed := strings.TrimLeft(line, " \t")
		switch {
		case strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~"):
			if !inFence {
				inFence = true
				fence = trimmed[:3]
			} else if trimmed[:3] == fence {
				inFence = false
			}
			out.WriteString(line)
			continue
		case inFence:
			out.WriteString(line)
			continue
		}
		out.WriteString(shellRe.ReplaceAllStringFunc(line, fn))
	}
	return out.String()
}

// frontmatter — поля SKILL.md, читаемые этим пакетом; прочие поля стандарта игнорируются.
type frontmatter struct {
	Name        string   `yaml:"name"`
	Description string   `yaml:"description"`
	Triggers    []string `yaml:"triggers"`
	Paths       []string `yaml:"paths"`
}

// Parse разбирает содержимое SKILL.md; dirName — имя каталога скилла
// (имя скилла, если во фронтматтере нет поля name).
func Parse(dirName string, data []byte) (Skill, error) {
	// Редакторы Windows сохраняют SKILL.md с BOM: метка не должна ломать фронтматтер.
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if lines[0] != "---" {
		return Skill{}, errors.New("no YAML front matter")
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if lines[i] == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		return Skill{}, errors.New("front matter is not closed")
	}
	var fm frontmatter
	if err := yaml.Unmarshal([]byte(strings.Join(lines[1:end], "\n")), &fm); err != nil {
		return Skill{}, fmt.Errorf("parse front matter: %w", err)
	}
	name := strings.TrimSpace(fm.Name)
	if name == "" {
		name = dirName
	}
	if !nameRe.MatchString(name) {
		return Skill{}, fmt.Errorf("invalid name %q: lower-case Latin letters, digits and hyphens, up to 64 characters", name)
	}
	var triggers []string
	for _, t := range fm.Triggers {
		if strings.TrimSpace(t) != "" {
			triggers = append(triggers, strings.TrimSpace(t))
		}
	}
	body := strings.TrimLeft(strings.Join(lines[end+1:], "\n"), "\n")
	// Вставки внутри огороженных блоков кода не считаются (design §5.3).
	var cmds []string
	replaceShell(body, func(match string) string {
		cmds = append(cmds, shellRe.FindStringSubmatch(match)[1])
		return match
	})
	return Skill{
		Name:          name,
		Description:   strings.TrimSpace(fm.Description),
		Triggers:      triggers,
		Paths:         fm.Paths,
		ShellCmds:     len(cmds),
		ShellCommands: cmds,
		Body:          body,
	}, nil
}

// StubBody возвращает тело скилла для каталога: shell-вставки вне огороженных
// блоков заменяются заглушкой независимо от ShellAllowed, команды не исполняются.
func StubBody(s Skill) string {
	return replaceShell(s.Body, func(string) string { return ShellStub })
}

const (
	// MaxInjectBytes — потолок суммы размеров элементов скиллов в блоке (без общего заголовка).
	MaxInjectBytes = 32 << 10
	// ShellTimeout — срок исполнения разрешённой shell-вставки.
	ShellTimeout = 30 * time.Second
	// ShellStub — подстановка вместо вставки, не разрешённой skills.allow_shell.
	ShellStub = "[shell execution disabled by policy]"
)

// ErrUnknownSkill — имя из --skill не найдено среди выбираемых скиллов.
var ErrUnknownSkill = errors.New("skill not found")

// ShellRunner исполняет разрешённую вставку в каталоге dir и возвращает stdout.
type ShellRunner func(ctx context.Context, dir, cmd string) (string, error)

// DefaultShell исполняет команду через sh -c в каталоге dir (своя группа процессов,
// срок ShellTimeout); stderr не подставляется.
func DefaultShell(ctx context.Context, dir, cmd string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, ShellTimeout)
	defer cancel()
	res, err := proc.Run(ctx, dir, nil, nil, 0, "sh", "-c", cmd)
	if err != nil {
		return "", fmt.Errorf("run shell insert %q: %w", cmd, err)
	}
	return string(res.Stdout), nil
}

// Applied — внедрённый скилл (поле отчёта прогона).
type Applied struct {
	Name string `json:"name"`
	Dir  string `json:"dir"`
	// Reason — причина выбора: "explicit" или "trigger:<слово>".
	Reason       string `json:"reason"`
	Bytes        int    `json:"bytes"`
	ShellRun     int    `json:"shell_run"`
	ShellStubbed int    `json:"shell_stubbed"`
}

// Request — входные данные выбора и рендеринга скиллов.
type Request struct {
	Catalog  *Catalog
	Explicit []string    // имена --skill по порядку
	Task     string      // исходный текст задачи (для триггеров)
	RepoRoot string      // каталог исполнения вставок
	Shell    ShellRunner // nil — DefaultShell
}

// Result — выбранные скиллы и блок для текста задачи.
type Result struct {
	Applied  []Applied
	Warnings []string
	Block    string // "" — ничего не внедрено
}

// selection — скилл и причина выбора.
type selection struct {
	Skill  Skill
	Reason string
}

// Resolve проверяет явные имена --skill без рендеринга: неизвестное имя — ошибка,
// проблемному скиллу к ошибке добавляется причина разбора.
func Resolve(c *Catalog, explicit []string) error {
	if len(explicit) == 0 {
		return nil
	}
	var problems []Problem
	if c != nil {
		problems = c.Problems
	}
	for _, name := range explicit {
		if c != nil && findSkill(c, name) != nil {
			continue
		}
		for _, p := range problems {
			if p.Name == name {
				return fmt.Errorf("%w: %q (not parsed: %s)", ErrUnknownSkill, name, p.Error)
			}
		}
		return fmt.Errorf("%w: %q", ErrUnknownSkill, name)
	}
	return nil
}

func findSkill(c *Catalog, name string) *Skill {
	for i := range c.Skills {
		if c.Skills[i].Name == name {
			return &c.Skills[i]
		}
	}
	return nil
}

// Applies проверяет выбор без чтения тела навыка и запуска команд.
func (c *Catalog) Applies(explicit []string, task string) bool {
	return len(selectSkills(c, explicit, task)) > 0
}

// selectSkills выбирает скиллы: сначала явные имена в порядке флагов без повторов,
// затем остальные по возрастанию имени — у которых сработал триггер.
func selectSkills(c *Catalog, explicit []string, task string) []selection {
	var out []selection
	taken := map[string]bool{}
	for _, name := range explicit {
		s := findSkill(c, name)
		if s == nil || taken[s.Name] {
			continue
		}
		taken[s.Name] = true
		out = append(out, selection{Skill: *s, Reason: "explicit"})
	}
	rest := make([]Skill, 0, len(c.Skills))
	for _, s := range c.Skills {
		if !taken[s.Name] {
			rest = append(rest, s)
		}
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i].Name < rest[j].Name })
	for _, s := range rest {
		if trig := matchedTrigger(task, s.Triggers); trig != "" {
			taken[s.Name] = true
			out = append(out, selection{Skill: s, Reason: "trigger:" + trig})
		}
	}
	return out
}

// matchedTrigger возвращает первый сработавший триггер (подстрока без учёта регистра).
func matchedTrigger(task string, triggers []string) string {
	lowerTask := strings.ToLower(task)
	for _, trig := range triggers {
		if trig != "" && strings.Contains(lowerTask, strings.ToLower(trig)) {
			return trig
		}
	}
	return ""
}

// skillBlockHeader — заголовок блока скиллов в тексте задачи; в лимит объёма не входит.
const skillBlockHeader = "\n\n## Project skills\n\nFollow the instructions of the skills below. " +
	"The files they refer to are in the directory given by the dir attribute.\n\n"

// Prepare выбирает скиллы, рендерит их тела (shell-вставки по политике allow_shell)
// и собирает блок для текста задачи.
func Prepare(ctx context.Context, req Request) (*Result, error) {
	if err := Resolve(req.Catalog, req.Explicit); err != nil {
		return nil, err
	}
	res := &Result{}
	if req.Catalog == nil {
		return res, nil
	}
	shell := req.Shell
	if shell == nil {
		shell = DefaultShell
	}
	var items strings.Builder
	total := 0
	for _, sel := range selectSkills(req.Catalog, req.Explicit, req.Task) {
		r, rErr := renderSkill(ctx, shell, req.RepoRoot, sel.Skill)
		if rErr != nil {
			return nil, rErr
		}
		item := fmt.Sprintf("<skill name=%q dir=%q>\n%s\n</skill>\n", sel.Skill.Name, sel.Skill.Dir, r.body)
		// Скилл, не помещающийся в лимит, пропускается; его прочие предупреждения не пишутся.
		if total+len(item) > MaxInjectBytes {
			res.Warnings = append(res.Warnings, fmt.Sprintf(
				"skill %s skipped: skills block would exceed %d bytes", sel.Skill.Name, MaxInjectBytes))
			continue
		}
		total += len(item)
		items.WriteString(item)
		res.Applied = append(res.Applied, Applied{
			Name:         sel.Skill.Name,
			Dir:          sel.Skill.Dir,
			Reason:       sel.Reason,
			Bytes:        len(item),
			ShellRun:     r.run,
			ShellStubbed: r.stubbed,
		})
		res.Warnings = append(res.Warnings, r.warnings...)
	}
	if len(res.Applied) == 0 {
		return res, nil
	}
	res.Block = skillBlockHeader + items.String()
	return res, nil
}

// rendered — результат рендеринга тела одного скилла.
type rendered struct {
	body     string
	warnings []string
	run      int // исполненных разрешённых вставок
	stubbed  int // вставок, заменённых заглушкой
}

// renderSkill заменяет shell-вставки в теле скилла. Без разрешения (ShellAllowed) вставка
// становится заглушкой; разрешённая исполняется в repoRoot, её stdout подставляется.
func renderSkill(ctx context.Context, shell ShellRunner, repoRoot string, s Skill) (rendered, error) {
	var r rendered
	r.body = replaceShell(s.Body, func(match string) string {
		m := shellRe.FindStringSubmatch(match)
		if len(m) < 2 {
			return match
		}
		cmd := m[1]
		if !s.ShellAllowed {
			r.stubbed++
			return ShellStub
		}
		r.run++
		out, err := shell(ctx, repoRoot, cmd)
		if ctxErr := ctx.Err(); ctxErr != nil {
			// Прерывание во время вставки видно вызывающему сразу: рендеринг не продолжается.
			err = fmt.Errorf("run shell insert of skill %s: %w", s.Name, ctxErr)
		}
		if err != nil {
			r.warnings = append(r.warnings, fmt.Sprintf(
				"skill %s: shell insert !`%s` failed: %v", s.Name, cmd, err))
			return "[shell command failed: " + err.Error() + "]"
		}
		return strings.TrimRight(out, "\n")
	})
	if ctxErr := ctx.Err(); ctxErr != nil {
		return rendered{}, fmt.Errorf("skill rendering interrupted: %w", ctxErr)
	}
	if r.stubbed > 0 {
		r.warnings = append(r.warnings, fmt.Sprintf(
			"skill %s: %d shell inserts replaced with a stub (shell is allowed only for skills from ~/.claude/skills named in skills.allow_shell)", s.Name, r.stubbed))
	}
	return r, nil
}
