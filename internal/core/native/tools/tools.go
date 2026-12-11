// Package tools — детерминированные инструменты нативного агентного цикла:
// чтение и правка файлов, поиск, терминал и завершение. Сеть не используется,
// все пути ограничены корнем рабочей копии.
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

const (
	defaultTerminalTimeout = 2 * time.Minute
	defaultMaxOutput       = 30000
	maxMatches             = 200
	maxGrepFileSize        = 1 << 20 // файлы больше 1 МиБ в grep не читаются
	grepBinaryProbe        = 8000    // окно проверки на двоичный файл
)

// compositionChars — символы, через которые одна команда склеивается в несколько:
// точка с запятой, амперсанд, вертикальная черта, обратная кавычка, угловые скобки
// и перевод строки.
var compositionChars = ";|&`><\n"

// Spec — описание инструмента для модели: имя, описание и JSON-схема входа.
type Spec struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// Result — итог вызова инструмента. Ошибка инструмента — это результат,
// а не ошибка Go: модель видит текст и продолжает работу.
type Result struct {
	Content string // текст для модели
	IsError bool   // ошибка инструмента — модель видит её и продолжает
	Done    bool   // attempt_completion: Content — итог агента
}

// Options — настройки набора инструментов.
type Options struct {
	Root            string        // корень рабочей копии (существующий каталог)
	Mode            executor.Mode // readonly — без write_file/edit_file
	TerminalTimeout time.Duration // 0 — 2 минуты
	MaxOutput       int           // 0 — 30000 байт
	Allow           []string      // nil — белый список режима; запись "go" или "git diff"
	// Sandbox — среда исполнения команд terminal (design add-sandbox §7);
	// nil — машина пользователя.
	Sandbox sandbox.Env
}

// Set — набор инструментов, привязанный к корню рабочей копии.
// Состояние после New меняется в двух случаях: набор запоминает ошибку
// заражения terminal и отклоняет все последующие вызовы; write_file отмечает
// созданные файлы для rm (design candidate-guardrails §2).
// Set пригоден для одного последовательного агентного цикла без гонок.
type Set struct {
	root            string // корень после EvalSymlinks
	rootRaw         string // корень как задан (до разрешения ссылок: на macOS /var → /private/var)
	mode            executor.Mode
	terminalTimeout time.Duration
	maxOutput       int
	allow           []string
	// sandboxEnv — среда terminal; имя не sandbox, чтобы не затенять пакет в методах.
	sandboxEnv sandbox.Env
	// tainted — ошибка заражения от terminal (design add-sandbox §13):
	// запомнена до конца цикла, каждый следующий вызов отклоняется ею же.
	tainted error
	// created — файлы, созданные write_file (ключ — разрешённый путь от resolve):
	// их может удалять rm (design candidate-guardrails §2).
	created map[string]bool
}

// New создаёт набор инструментов. Root — существующий каталог; корень хранится
// после EvalSymlinks (на macOS /var → /private/var), иначе проверка «внутри корня»
// для разрешённых путей давала бы ложные отказы.
func New(opts Options) (*Set, error) {
	if opts.Root == "" {
		return nil, errors.New("tools: working copy root is not set")
	}
	abs, err := filepath.Abs(opts.Root)
	if err != nil {
		return nil, fmt.Errorf("tools: root %q: %w", opts.Root, err)
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("tools: root %q: %w", opts.Root, err)
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("tools: root %q is not a directory", opts.Root)
	}
	root, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, fmt.Errorf("tools: root %q: %w", opts.Root, err)
	}
	s := &Set{root: root, rootRaw: abs, mode: opts.Mode, terminalTimeout: opts.TerminalTimeout, maxOutput: opts.MaxOutput, allow: opts.Allow, sandboxEnv: opts.Sandbox, created: map[string]bool{}}
	if s.terminalTimeout <= 0 {
		s.terminalTimeout = defaultTerminalTimeout
	}
	if s.maxOutput <= 0 {
		s.maxOutput = defaultMaxOutput
	}
	return s, nil
}

// --- схемы и описания инструментов ---------------------------------------------

// schema собирает JSON-схему входа: object со свойствами и списком обязательных.
func schema(properties, required string) json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":` + properties + `,"required":[` + required + `]}`)
}

func strProp(description string) string {
	if description == "" {
		return `{"type":"string"}`
	}
	return `{"type":"string","description":` + jsonQuote(description) + `}`
}

func boolProp(description string) string {
	return `{"type":"boolean","description":` + jsonQuote(description) + `}`
}

func intProp(description string) string {
	return `{"type":"integer","description":` + jsonQuote(description) + `}`
}

// jsonQuote кодирует строку в JSON-строку с кавычками.
func jsonQuote(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	return string(b)
}

var schemas = map[string]json.RawMessage{
	"read_file": schema(
		`{"path":`+strProp("file path from the working copy root")+
			`,"offset":`+intProp("number of the first line, starting at 1")+
			`,"limit":`+intProp("number of lines, 0 means to the end of the file")+`}`,
		jsonQuote("path")),
	"write_file": schema(
		`{"path":`+strProp("file path from the working copy root")+
			`,"content":`+strProp("new content of the whole file")+`}`,
		jsonQuote("path")+","+jsonQuote("content")),
	"edit_file": schema(
		`{"path":`+strProp("")+
			`,"old_string":`+strProp("fragment to replace")+
			`,"new_string":`+strProp("replacement")+
			`,"replace_all":`+boolProp("replace every exact occurrence")+`}`,
		jsonQuote("path")+","+jsonQuote("old_string")+","+jsonQuote("new_string")),
	"grep": schema(
		`{"pattern":`+strProp("Go regular expression")+
			`,"path":`+strProp("subdirectory to search, the root by default")+
			`,"glob":`+strProp("filter by file base name, for example *.go")+`}`,
		jsonQuote("pattern")),
	"glob": schema(
		`{"pattern":`+strProp("path pattern; a ** segment matches any number of directories")+`}`,
		jsonQuote("pattern")),
	"terminal": schema(
		`{"command":`+strProp("one command, run without a shell in the working copy root")+`}`,
		jsonQuote("command")),
	"attempt_completion": schema(
		`{"result":`+strProp("summary of the agent's work")+`}`,
		jsonQuote("result")),
}

var descriptions = map[string]string{
	"read_file":          "Read a text file of the working copy; offset/limit select a range of lines (numbered from 1).",
	"write_file":         "Write a whole file, creating missing directories; existing content is overwritten.",
	"edit_file":          "Replace the fragment old_string with new_string in a file: an exact replacement or, if there is no exact occurrence, the only block of lines that matches when indentation is ignored.",
	"grep":               "Search the contents of working copy files with a Go regular expression; the result is lines of the form path:number:text.",
	"glob":               "Find files by a path pattern; a ** segment matches any number of directories.",
	"terminal":           "Run one command in the working copy root with a time limit; the command runs without a shell: quotes, `$` and `*` patterns are not supported, composition (;, &&, |, >) is forbidden, commands come from an allow list; paths in arguments must stay inside the working copy, secret files are unavailable; `go` works without network access, `go get` and `go install` are unavailable; `rm` deletes only files you created with write_file.",
	"attempt_completion": "Finish the agent's work and report the summary.",
}

var toolOrder = []string{"read_file", "write_file", "edit_file", "grep", "glob", "terminal", "attempt_completion"}

// Specs возвращает описания инструментов в фиксированном порядке;
// в режиме readonly write_file и edit_file не объявляются.
func (s *Set) Specs() []Spec {
	out := make([]Spec, 0, len(toolOrder))
	for _, name := range toolOrder {
		if s.mode == executor.ModeReadOnly && (name == "write_file" || name == "edit_file") {
			continue
		}
		out = append(out, Spec{Name: name, Description: descriptions[name], InputSchema: schemas[name]})
	}
	return out
}

// Tainted возвращает запомненную ошибку заражения рабочей копии (она оборачивает
// sandbox.ErrTainted); nil — копия чиста (design add-sandbox §13).
func (s *Set) Tainted() error { return s.tainted }

// Exec вызывает инструмент по имени. Любая ошибка — это Result с IsError:
// Go-ошибки наружу не возвращаются. Content любого результата обрезается
// по пределу набора.
func (s *Set) Exec(ctx context.Context, name string, input json.RawMessage) Result {
	res := s.exec(ctx, name, input)
	res.Content = truncate(res.Content, s.maxOutput)
	return res
}

func (s *Set) exec(ctx context.Context, name string, input json.RawMessage) Result {
	// После заражения рабочая копия уведена в карантин: ни git на машине,
	// ни чтение и запись копии (design add-sandbox §13) — любой вызов любого
	// инструмента сразу отклоняется запомненной ошибкой, ничего не исполняя.
	if s.tainted != nil {
		return errRes(s.tainted)
	}
	switch name {
	case "read_file":
		return s.readFile(input)
	case "write_file", "edit_file":
		if s.mode == executor.ModeReadOnly {
			return errRes(fmt.Errorf("tool %s is not available in readonly mode", name))
		}
		if name == "write_file" {
			return s.writeFile(input)
		}
		return s.editFile(input)
	case "grep":
		return s.grep(input)
	case "glob":
		return s.glob(input)
	case "terminal":
		return s.terminal(ctx, input)
	case "attempt_completion":
		var in struct {
			Result string `json:"result"`
		}
		if bad := badInput("attempt_completion", input, &in); bad != nil {
			return *bad
		}
		return Result{Content: in.Result, Done: true}
	default:
		return errRes(fmt.Errorf("unknown tool: %s", name))
	}
}

func errRes(err error) Result {
	return Result{Content: err.Error(), IsError: true}
}

// badInput разбирает вход инструмента; ошибка разбора — ошибка инструмента
// с именем инструмента в тексте (nil — вход корректен).
func badInput[R any](name string, input json.RawMessage, v *R) *Result {
	if err := json.Unmarshal(input, v); err != nil {
		r := errRes(fmt.Errorf("invalid input of %s: %w", name, err))
		return &r
	}
	return nil
}

// --- входы инструментов ---------------------------------------------------------

type readFileInput struct {
	Path   string `json:"path"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

type writeFileInput struct {
	Path    string  `json:"path"`
	Content *string `json:"content"`
}

type editFileInput struct {
	Path       string  `json:"path"`
	OldString  string  `json:"old_string"`
	NewString  *string `json:"new_string"`
	ReplaceAll bool    `json:"replace_all"`
}

type grepInput struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
	Glob    string `json:"glob"`
}

type globInput struct {
	Pattern string `json:"pattern"`
}

type terminalInput struct {
	Command string `json:"command"`
}

// --- разрешение пути (дизайн §2) --------------------------------------------------

func (s *Set) resolve(p string, write bool) (string, error) {
	if p == "" {
		return "", errors.New("empty path")
	}
	abs := p
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(s.root, p)
	}
	abs = filepath.Clean(abs)
	// Абсолютный путь принимается, если внутри корня в любой из двух форм:
	// вызывающий может передать путь и «как задан», и через разрешённую
	// ссылку (/var против /private/var).
	if filepath.IsAbs(p) {
		if errRaw := checkInside(s.rootRaw, abs, p); errRaw != nil {
			if err := checkInside(s.root, abs, p); err != nil {
				return "", errRaw
			}
		}
	} else if err := checkInside(s.root, abs, p); err != nil {
		return "", err
	}
	if write {
		// Запись через путь-ссылку запрещена: цель могла бы уйти из-под контроля.
		if fi, err := os.Lstat(abs); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("path %q: writing through a symbolic link is forbidden", p)
		}
	}
	// Самый глубокий существующий предок разрешается по символическим ссылкам,
	// после чего разрешённый путь снова проверяется на принадлежность корню.
	cur := abs
	var missing []string
	for {
		if _, err := os.Lstat(cur); err == nil {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", fmt.Errorf("path %q: not found", p)
		}
		missing = append([]string{filepath.Base(cur)}, missing...)
		cur = parent
	}
	resolved, err := filepath.EvalSymlinks(cur)
	if err != nil {
		return "", fmt.Errorf("path %q: %w", p, err)
	}
	for _, m := range missing {
		resolved = filepath.Join(resolved, m)
	}
	if err := checkInside(s.root, resolved, p); err != nil {
		return "", err
	}
	if write {
		// Запрет .git проверяется по РАЗРЕШЁННОМУ пути и по любому компоненту
		// без учёта регистра: ловит ссылку g -> .git, .GIT на нечувствительной
		// к регистру ФС и вложенный sub/.git.
		if rel, relErr := filepath.Rel(s.root, resolved); relErr == nil {
			for _, c := range strings.Split(rel, string(os.PathSeparator)) {
				if strings.EqualFold(c, ".git") {
					return "", fmt.Errorf("writing to .git is forbidden: %s", p)
				}
			}
		}
	}
	return resolved, nil
}

func checkInside(root, abs, original string) error {
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return fmt.Errorf("path %q is outside the working copy", original)
	}
	return nil
}

// --- файлы секретов (дизайн §8) ----------------------------------------------------

func isSecret(name string) bool {
	// Имя сравнивается в нижнем регистре: на macOS ФС нечувствительна
	// к регистру, .ENV — тот же файл, что .env. Свёртка начинается с ToUpper:
	// «ſ» (U+017F) на APFS эквивалентна «s», а ToLower её не трогает,
	// ToUpper — переводит в «S», и только потом в «s».
	name = strings.ToLower(strings.ToUpper(name))
	if name == ".env" || strings.HasPrefix(name, ".env.") {
		return true
	}
	if strings.HasSuffix(name, ".pem") || strings.HasSuffix(name, ".key") {
		return true
	}
	return strings.HasPrefix(name, "id_rsa") || strings.HasPrefix(name, "id_ed25519") || strings.HasPrefix(name, "id_ecdsa")
}

// --- read_file (дизайн §9) -----------------------------------------------------------

func (s *Set) readFile(input json.RawMessage) Result {
	var in readFileInput
	if bad := badInput("read_file", input, &in); bad != nil {
		return *bad
	}
	abs, err := s.resolve(in.Path, false)
	if err != nil {
		return errRes(err)
	}
	if isSecret(filepath.Base(abs)) {
		return errRes(fmt.Errorf("file %q is a secret: reading is forbidden", in.Path))
	}
	// Только обычный файл и до открытия: каталог, именованный канал или
	// устройство иначе подвесили бы цикл на открытии.
	fi, err := os.Stat(abs)
	if err != nil {
		return errRes(fmt.Errorf("file %q: %w", in.Path, err))
	}
	if !fi.Mode().IsRegular() {
		return errRes(fmt.Errorf("%q is not a regular file: read_file reads only regular files", in.Path))
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return errRes(fmt.Errorf("read %q: %w", in.Path, err))
	}
	lines := splitKeepNewline(string(data))
	start := in.Offset - 1
	if start < 0 {
		start = 0
	}
	if start >= len(lines) {
		return Result{Content: ""} // offset за концом — пустой результат
	}
	end := len(lines)
	if in.Limit > 0 && start+in.Limit < end {
		end = start + in.Limit
	}
	return Result{Content: strings.Join(lines[start:end], "")}
}

// splitKeepNewline режет текст на строки с сохранением переводов строк.
func splitKeepNewline(text string) []string {
	if text == "" {
		return nil
	}
	var lines []string
	for len(text) > 0 {
		i := strings.IndexByte(text, '\n')
		if i < 0 {
			lines = append(lines, text)
			break
		}
		lines = append(lines, text[:i+1])
		text = text[i+1:]
	}
	return lines
}

// --- write_file -----------------------------------------------------------------------

func (s *Set) writeFile(input json.RawMessage) Result {
	var in writeFileInput
	if bad := badInput("write_file", input, &in); bad != nil {
		return *bad
	}
	// Без поля content файл не трогается: иначе он молча обнулился бы.
	if in.Content == nil {
		return errRes(errors.New("write_file: content is not set"))
	}
	abs, err := s.resolve(in.Path, true)
	if err != nil {
		return errRes(err)
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return errRes(fmt.Errorf("create directories for %q: %w", in.Path, err))
	}
	// Файл становится своим для rm, только если до записи его не было:
	// перезапись существующего файла своим его не делает.
	_, statErr := os.Lstat(abs)
	if err := os.WriteFile(abs, []byte(*in.Content), 0o644); err != nil {
		return errRes(fmt.Errorf("write %q: %w", in.Path, err))
	}
	if errors.Is(statErr, fs.ErrNotExist) {
		s.created[abs] = true
	}
	return Result{Content: fmt.Sprintf("wrote %d bytes to %s", len(*in.Content), filepath.ToSlash(in.Path))}
}

// --- edit_file (дизайн §3) ---------------------------------------------------------------

func (s *Set) editFile(input json.RawMessage) Result {
	var in editFileInput
	if bad := badInput("edit_file", input, &in); bad != nil {
		return *bad
	}
	if in.OldString == "" {
		return errRes(errors.New("edit_file: empty old_string"))
	}
	// Без поля new_string фрагмент не удаляется молча; удаление — явная пустая строка.
	if in.NewString == nil {
		return errRes(errors.New("edit_file: new_string is not set"))
	}
	abs, err := s.resolve(in.Path, true)
	if err != nil {
		return errRes(err)
	}
	// Секрет не правится: иначе правка служила бы оракулом его содержимого.
	if isSecret(filepath.Base(abs)) {
		return errRes(fmt.Errorf("file %q is a secret: editing is forbidden", in.Path))
	}
	// Только обычный файл и до чтения: именованный канал иначе подвесил бы цикл.
	fi, err := os.Stat(abs)
	if err != nil {
		return errRes(fmt.Errorf("file %q: %w", in.Path, err))
	}
	if !fi.Mode().IsRegular() {
		return errRes(fmt.Errorf("%q is not a regular file: edit_file edits only regular files", in.Path))
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return errRes(fmt.Errorf("read %q: %w", in.Path, err))
	}
	text := string(data)
	newText, err := applyEdit(text, in.OldString, *in.NewString, in.ReplaceAll)
	if err != nil {
		return errRes(fmt.Errorf("edit_file %q: %w", in.Path, err))
	}
	// WriteFile для существующего файла сохраняет его права.
	if err := os.WriteFile(abs, []byte(newText), 0o644); err != nil {
		return errRes(fmt.Errorf("write %q: %w", in.Path, err))
	}
	return Result{Content: fmt.Sprintf("edit applied: %s", filepath.ToSlash(in.Path))}
}

func applyEdit(text, oldStr, newStr string, replaceAll bool) (string, error) {
	if n := strings.Count(text, oldStr); n > 0 {
		if n == 1 || replaceAll {
			return strings.ReplaceAll(text, oldStr, newStr), nil
		}
		return "", fmt.Errorf("several exact occurrences (%d): the edit is ambiguous, make old_string more specific or set replace_all", n)
	}
	// Нечёткий поиск: единственное окно строк, совпадающее с old_string
	// построчно без учёта начальных и хвостовых пробелов и табов.
	oldLines := strings.Split(strings.TrimRight(oldStr, "\n"), "\n")
	fileLines := splitKeepNewline(text)
	n := len(oldLines)
	found, count := -1, 0
	for i := 0; i+n <= len(fileLines); i++ {
		ok := true
		for j := 0; j < n; j++ {
			if strings.TrimSpace(fileLines[i+j]) != strings.TrimSpace(oldLines[j]) {
				ok = false
				break
			}
		}
		if ok {
			count++
			found = i
			if count > 1 {
				break
			}
		}
	}
	if count == 0 {
		return "", errors.New("block to replace not found")
	}
	if count > 1 {
		return "", errors.New("several matching blocks: the edit is ambiguous, make old_string more specific")
	}
	newLines := strings.Split(strings.TrimRight(newStr, "\n"), "\n")
	// Хвостовой перевод строки окна сохраняется.
	if strings.HasSuffix(fileLines[found+n-1], "\n") {
		newLines = append(slices.Clone(newLines), "")
	}
	replacement := strings.Join(newLines, "\n")
	prefix := strings.Join(fileLines[:found], "")
	suffix := strings.Join(fileLines[found+n:], "")
	return prefix + replacement + suffix, nil
}

// --- grep (дизайн §4) ---------------------------------------------------------------------

var errStopWalk = errors.New("stop: match limit reached")

func (s *Set) grep(input json.RawMessage) Result {
	var in grepInput
	if bad := badInput("grep", input, &in); bad != nil {
		return *bad
	}
	re, err := regexp.Compile(in.Pattern)
	if err != nil {
		return errRes(fmt.Errorf("invalid regular expression %q: %w", in.Pattern, err))
	}
	start := s.root
	if in.Path != "" {
		start, err = s.resolve(in.Path, false)
		if err != nil {
			return errRes(err)
		}
	}
	var matches []string
	truncated := false
	walkErr := filepath.WalkDir(start, func(p string, d fs.DirEntry, stepErr error) error {
		if stepErr != nil {
			return stepErr
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		// Только обычные файлы: ссылки, каналы и устройства пропускаем —
		// чтение канала подвесило бы обход.
		if !d.Type().IsRegular() || isSecret(d.Name()) {
			return nil
		}
		if in.Glob != "" {
			if ok, mErr := path.Match(in.Glob, d.Name()); mErr != nil || !ok {
				return nil
			}
		}
		if fi, infoErr := d.Info(); infoErr == nil && fi.Size() > maxGrepFileSize {
			return nil
		}
		data, readErr := os.ReadFile(p)
		if readErr != nil {
			return nil // нечитаемый файл пропускаем
		}
		head := data
		if len(head) > grepBinaryProbe {
			head = head[:grepBinaryProbe]
		}
		if bytes.IndexByte(head, 0) >= 0 {
			return nil // двоичный файл пропускаем
		}
		for i, line := range strings.Split(string(data), "\n") {
			if re.MatchString(line) {
				matches = append(matches, fmt.Sprintf("%s:%d:%s", s.rel(p), i+1, line))
				if len(matches) >= maxMatches {
					truncated = true
					return errStopWalk
				}
			}
		}
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, errStopWalk) {
		return errRes(fmt.Errorf("grep: %w", walkErr))
	}
	if len(matches) == 0 {
		return Result{Content: "no matches"}
	}
	out := strings.Join(matches, "\n")
	if truncated {
		out += "\n[more than 200 matches]"
	}
	return Result{Content: out}
}

// --- glob (дизайн §4) ------------------------------------------------------------------------

func (s *Set) glob(input json.RawMessage) Result {
	var in globInput
	if bad := badInput("glob", input, &in); bad != nil {
		return *bad
	}
	parts := strings.Split(filepath.ToSlash(in.Pattern), "/")
	var found []string
	walkErr := filepath.WalkDir(s.root, func(p string, d fs.DirEntry, stepErr error) error {
		if stepErr != nil {
			return stepErr
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 || isSecret(d.Name()) {
			return nil
		}
		rel := filepath.ToSlash(s.rel(p))
		if matchGlobParts(parts, strings.Split(rel, "/")) {
			found = append(found, rel)
		}
		return nil
	})
	if walkErr != nil {
		return errRes(fmt.Errorf("glob: %w", walkErr))
	}
	if len(found) == 0 {
		return Result{Content: "no files"}
	}
	slices.Sort(found)
	return Result{Content: strings.Join(found, "\n")}
}

// matchGlobParts сопоставляет сегменты шаблона с сегментами пути:
// ** совпадает с нулём и более каталогов, прочие сегменты — path.Match.
func matchGlobParts(parts, segs []string) bool {
	for len(parts) > 0 && parts[0] == "**" {
		parts = parts[1:]
		if len(parts) == 0 {
			return len(segs) > 0
		}
		for i := 0; i <= len(segs); i++ {
			if matchGlobParts(parts, segs[i:]) {
				return true
			}
		}
		return false
	}
	if len(parts) == 0 {
		return len(segs) == 0
	}
	if len(segs) == 0 {
		return false
	}
	ok, err := path.Match(parts[0], segs[0])
	if err != nil || !ok {
		return false
	}
	return matchGlobParts(parts[1:], segs[1:])
}

func (s *Set) rel(p string) string {
	rel, err := filepath.Rel(s.root, p)
	if err != nil {
		return filepath.ToSlash(p)
	}
	return rel
}

// --- terminal (дизайн §5) ----------------------------------------------------------------------

// У go в списке только подкоманды: go get, go install, go tool и другие
// записи не совпадают (commandAllowed сравнивает первые слова).
var writeModeWhitelist = []string{
	"go build", "go clean", "go doc", "go env", "go fix", "go fmt", "go generate", "go help",
	"go list", "go mod", "go run", "go test", "go version", "go vet", "go work",
	"gofmt", "ls", "cat", "grep", "rg", "find", "head", "tail", "wc", "git diff", "git status", "git log", "git show", "rm",
}

var modeWhitelist = map[executor.Mode][]string{
	executor.ModeImplement: writeModeWhitelist,
	executor.ModeTestOnly:  writeModeWhitelist,
	executor.ModeReadOnly:  {"ls", "cat", "git diff", "git status"},
}

// Сеть у go выключена: модули не скачиваются, база контрольных сумм не опрашивается.
var goOfflineEnv = []string{"GOPROXY=off", "GONOPROXY=none", "GOSUMDB=off"}

// goWork — значение GOWORK для команд на машине: off, если go.work в корне
// рабочей копии есть и это не обычный файл либо его там нет и go.work есть выше
// копии (design workspace-boundaries §2); во всех остальных случаях — пустая
// строка (пустое значение go считает unset: go.work копии обнаруживается сам,
// а go.work и GOWORK из окружения пользователя не действуют).
func goWork(root string) string {
	p := filepath.Join(root, "go.work")
	if fi, err := os.Lstat(p); err == nil {
		if fi.Mode().IsRegular() {
			return ""
		}
		return "off"
	}
	if sandbox.GoWorkAbove(root) {
		return "off"
	}
	return ""
}

var findBadFlags = []string{"-exec", "-execdir", "-ok", "-okdir", "-delete", "-fprint", "-fprint0", "-fprintf", "-fls"}

// Исключения файлов секретов для рекурсивного поиска: регистронезависимые
// образцы, чтобы ловить .ENV, server.PEM, X.KEY и на нечувствительной к регистру ФС.
var grepSecretExcludes = []string{
	"--exclude=.[eE][nN][vV]", "--exclude=.[eE][nN][vV].*",
	"--exclude=*.[pP][eE][mM]", "--exclude=*.[kK][eE][yY]",
	"--exclude=[iI][dD]_[rR][sS][aA]*", "--exclude=[iI][dD]_[eE][dD]25519*", "--exclude=[iI][dD]_[eE][cC][dD][sS][aA]*",
}

var rgSecretExcludes = []string{
	"--iglob=!.env", "--iglob=!.env.*", "--iglob=!*.pem", "--iglob=!*.key",
	"--iglob=!id_rsa*", "--iglob=!id_ed25519*", "--iglob=!id_ecdsa*",
}

// devNull — слово, которое пропускается без проверки пути (go build -o /dev/null).
const devNull = "/dev/null"

// checkTerminalArgs проверяет слова команды: путь — внутри рабочей копии,
// секрет — под запретом чтения, компонент ".." — под запретом (ОС идёт по
// ссылке раньше, чем поднимается на ".."). Проверяются и слова на "-":
// после "--" (у программ BSD — и после имени файла) это имя файла.
// Значение флага проверяется так же, кроме флагов исключения.
func (s *Set) checkTerminalArgs(words []string) error {
	check := func(p string, write, excluding bool) error {
		abs, err := s.resolve(p, write)
		if err != nil {
			return err
		}
		// Имя разрешённого пути (у ссылки — имя цели) либо имя самого слова,
		// у git — часть после последнего «:» (git show HEAD:.env).
		name := filepath.Base(p[strings.LastIndex(p, ":")+1:])
		if !excluding && (isSecret(filepath.Base(abs)) || isSecret(name)) {
			return fmt.Errorf("file %q is a secret: reading is forbidden", p)
		}
		// resolve сокращает «..» по тексту, а ОС сначала идёт по ссылке.
		if slices.Contains(strings.Split(p, "/"), "..") {
			return fmt.Errorf("path %q: \"..\" in a path is not supported, give a path from the working copy root", p)
		}
		return nil
	}
	// У go второе слово — подкоманда, а не путь (в корне могут быть ссылки
	// с именами build, test); у остальных команд слова проверяются все.
	args := words[1:]
	if words[0] == "go" {
		if len(words) < 2 {
			return nil
		}
		args = words[2:]
	}
	write := words[0] == "gofmt" || words[0] == "go"
	for _, w := range args {
		excluding := false
		if strings.HasPrefix(w, "-") {
			flag, val, _ := strings.Cut(w, "=")
			excluding = excludingFlag(flag, val)
			// Значение флага — цепочка (-ldflags=-o=...): каждая часть
			// и значение целиком проверяются как путь и как имя секрета.
			for _, part := range append(strings.Split(val, "="), val) {
				if part == "" || part == devNull {
					continue
				}
				if err := check(part, write, excluding); err != nil {
					return err
				}
			}
		}
		if w == devNull {
			continue
		}
		if err := check(w, write, excluding); err != nil {
			return err
		}
	}
	return nil
}

func (s *Set) terminal(ctx context.Context, input json.RawMessage) Result {
	var in terminalInput
	if bad := badInput("terminal", input, &in); bad != nil {
		return *bad
	}
	cmd := in.Command
	if strings.ContainsAny(cmd, compositionChars) || strings.Contains(cmd, "$(") {
		return errRes(fmt.Errorf("command composition is forbidden: %q", cmd))
	}
	words := strings.Fields(cmd)
	if len(words) == 0 {
		return errRes(errors.New("empty command"))
	}
	// Команда исполняется без шелла, но кавычки и подстановки в входе всё равно
	// означают попытку обхода разбора слов ('-delete', -de\lete, ${IFS}).
	if slices.ContainsFunc(words, func(w string) bool { return strings.ContainsAny(w, "'\"\\$") }) {
		return errRes(errors.New("shell quotes and substitutions are not supported"))
	}
	allow := s.allow
	if len(allow) == 0 {
		allow = modeWhitelist[s.mode]
	}
	if !commandAllowed(words, allow) || hasDangerousFlags(words) {
		return errRes(fmt.Errorf("command not allowed: %q", cmd))
	}
	// Слова проверяются у всех команд и до запуска: и на машине, и в песочнице.
	if err := s.checkTerminalArgs(words); err != nil {
		return errRes(err)
	}
	// rm работает внутри набора и в контейнер не уходит (design candidate-guardrails §2).
	if words[0] == "rm" {
		return s.removeOwn(cmd, words[1:])
	}
	args := searchArgs(words)
	tctx, cancel := context.WithTimeout(ctx, s.terminalTimeout)
	defer cancel()
	// Исполнение без шелла: слова становятся аргументами программы напрямую,
	// шаблоны `*` не раскрываются (для поиска файлов есть glob).
	// При заданной песочнице команда уходит в контейнер, кроме git: его аргументы
	// не проверяются (D-037), а рабочая копия нужна на машине (design add-sandbox §7).
	var res proc.Result
	var err error
	if s.sandboxEnv != nil && words[0] != "git" {
		res, err = s.sandboxEnv.Run(tctx, s.root, words[0], args...)
	} else {
		// Без POSIXLY_CORRECT: с ней флаги после первого имени файла
		// стали бы именами файлов и исключения поиска перестали бы работать.
		// Без GREP_OPTIONS: у BSD grep переменная добавляет флаги
		// (-S — переход по ссылкам) в обход исключений поиска.
		env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
			return strings.HasPrefix(kv, "POSIXLY_CORRECT=") || strings.HasPrefix(kv, "GREP_OPTIONS=")
		})
		env = append(env, "GIT_PAGER=cat", "PAGER=cat")
		// Копия внутри репозитория пользователя: git и go не поднимаются в него
		// (design workspace-boundaries §2). GOWORK остаётся последним — он перекрывает
		// GOWORK из HostEnv и окружения fibe.
		env = append(env, sandbox.HostEnv(s.root)...)
		// Сеть у go выключена: добавленное в конец перекрывает окружение процесса.
		env = append(env, goOfflineEnv...)
		env = append(env, "GOWORK="+goWork(s.root))
		// В песочнице на машине остаётся только git (design own-git-config §2):
		// его окружение защищается настройками, а у подкоманд кроме status
		// отключаются внешний дифф и textconv.
		if s.sandboxEnv != nil {
			guarded, gErr := gitx.GuardEnv(tctx, s.root, env)
			if gErr != nil {
				return errRes(fmt.Errorf("prepare git settings: %w", gErr))
			}
			env = guarded
			if len(args) > 0 && args[0] != "status" {
				// Вставка в копию: срез слов команды не портим.
				newArgs := make([]string, 0, len(args)+2)
				newArgs = append(newArgs, args[0], "--no-ext-diff", "--no-textconv")
				newArgs = append(newArgs, args[1:]...)
				args = newArgs
			}
		}
		res, err = proc.Run(tctx, s.root, env, nil, proc.DefaultGracePeriod, words[0], args...)
	}
	out := fmt.Sprintf("exit=%d\n%s%s", res.ExitCode, res.Stdout, res.Stderr)
	// Заражение рабочей копии проверяется первым — при любом коде выхода и сроке
	// (design add-sandbox §13): ошибка инструмента с её текстом, набор её запоминает.
	if errors.Is(err, sandbox.ErrTainted) {
		s.tainted = err
		return errRes(err)
	}
	if res.TimedOut || errors.Is(err, context.DeadlineExceeded) {
		return errRes(fmt.Errorf("timed out after %s:\n%s", s.terminalTimeout, out))
	}
	if errors.Is(err, context.Canceled) {
		return errRes(fmt.Errorf("interrupted: %w\n%s", err, out))
	}
	// Сбой песочницы (контейнер не запустился) — ошибка инструмента с её текстом.
	if errors.Is(err, sandbox.ErrRuntime) {
		return errRes(err)
	}
	if err != nil && res.ExitCode <= 0 {
		// Программа не запустилась (например, не найдена): proc.Run заворачивает
		// ошибку в форму «start <имя>: …» — иначе это был бы ложный exit=0/127.
		return errRes(err)
	}
	// Ненулевой код выхода — не ошибка инструмента: модель видит вывод и решает.
	return Result{Content: out}
}

// errRmOwn — содержимое каталога не своё для rm (сигнал отказа обходу).
var errRmOwn = errors.New("rm: directory holds foreign content")

// removeOwn — rm в terminal (design candidate-guardrails §2): программа не
// запускается, работают правила набора. Отказ по флагам, чужим файлам,
// чужому содержимому каталогов и корню копии — один текст; сначала проверяются
// все пути команды, и отказ по одному не удаляет ничего. Удаление — только
// через os.OpenRoot и Root.Remove (RemoveAll не используется: в каталоге
// могло появиться чужое); fs.ErrNotExist при удалении не ошибка (путь могли
// назвать дважды).
func (s *Set) removeOwn(cmd string, args []string) Result {
	reject := func() Result {
		return errRes(fmt.Errorf("command not allowed: %q: rm removes only files you created with write_file (and directories that hold nothing else)", cmd))
	}
	// Разбор флагов: допустимы --recursive, --force и короткие из букв r, R, f.
	recursive := false
	var paths []string
	onlyPaths := false
	for _, w := range args {
		if onlyPaths {
			paths = append(paths, w)
			continue
		}
		switch {
		case w == "--":
			onlyPaths = true
		case w == "--recursive":
			recursive = true
		case w == "--force":
			// force ни на что не влияет: отказ решает множество created.
		case strings.HasPrefix(w, "-") && len(w) > 1:
			for _, c := range w[1:] {
				if !strings.ContainsRune("rRf", c) {
					return reject()
				}
			}
			if strings.ContainsAny(w, "rR") {
				recursive = true
			}
		default:
			paths = append(paths, w)
		}
	}
	if len(paths) == 0 {
		return reject()
	}
	// Проверка всех путей: resolve отклоняет выход из копии, .git и ссылки,
	// корень копии отклоняется здесь же. seen убирает повторы пути команды.
	var files, dirs, origs []string
	seen := map[string]bool{}
	add := func(list *[]string, p, orig string) {
		if seen[p] {
			return
		}
		seen[p] = true
		*list = append(*list, p)
		origs = append(origs, orig)
	}
	for _, p := range paths {
		abs, err := s.resolve(p, true)
		if err != nil {
			return errRes(err)
		}
		if abs == s.root {
			return reject()
		}
		fi, lErr := os.Lstat(abs)
		if lErr != nil {
			// Файла нет: своим он был после записи; удаление такого пути
			// ErrNotExist не считается ошибкой (путь могли назвать дважды).
			if !s.created[abs] {
				return reject()
			}
			add(&files, abs, p)
			continue
		}
		if fi.IsDir() {
			if !recursive {
				return reject()
			}
			// Каталог годится, если в нём нет ничего, кроме каталогов
			// и обычных файлов из множества (обход ссылки не проходит).
			walkErr := filepath.WalkDir(abs, func(wp string, d fs.DirEntry, stepErr error) error {
				if stepErr != nil {
					return stepErr
				}
				if d.IsDir() {
					if wp != abs {
						add(&dirs, wp, p)
					}
					return nil
				}
				if !d.Type().IsRegular() || !s.created[wp] {
					return errRmOwn
				}
				add(&files, wp, p)
				return nil
			})
			if walkErr != nil {
				if errors.Is(walkErr, errRmOwn) {
					return reject()
				}
				return errRes(fmt.Errorf("rm %q: %w", p, walkErr))
			}
			add(&dirs, abs, p)
			continue
		}
		if !fi.Mode().IsRegular() || !s.created[abs] {
			return reject()
		}
		add(&files, abs, p)
	}
	// Каталоги — снизу вверх: вложенные раньше родителей.
	slices.SortFunc(dirs, func(a, b string) int {
		return strings.Count(b, string(os.PathSeparator)) - strings.Count(a, string(os.PathSeparator))
	})
	openRoot, err := os.OpenRoot(s.root)
	if err != nil {
		return errRes(fmt.Errorf("open working copy root: %w", err))
	}
	defer openRoot.Close()
	removeAll := func(list []string) error {
		for _, p := range list {
			rel, relErr := filepath.Rel(s.root, p)
			if relErr != nil {
				return fmt.Errorf("remove %q: %w", p, relErr)
			}
			if rmErr := openRoot.Remove(rel); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
				return fmt.Errorf("remove %q: %w", p, rmErr)
			}
			delete(s.created, p)
		}
		return nil
	}
	// Файлы — первыми, каталоги — после: Root.Remove не трогает непустой каталог.
	if err := removeAll(files); err != nil {
		return errRes(err)
	}
	if err := removeAll(dirs); err != nil {
		return errRes(err)
	}
	return Result{Content: "exit=0\nremoved " + strings.Join(origs, " ")}
}

// searchArgs — аргументы программы: у поиска к аргументам модели добавляются
// исключения файлов секретов. У grep и rg побеждает последний совпавший шаблон,
// поэтому исключения встают ПОСЛЕ аргументов модели, но ПЕРЕД словом "--":
// после него grep принял бы их за имена файлов. rg дополнительно получает
// --no-config первым аргументом: пользовательский конфиг мог бы включить --follow.
func searchArgs(words []string) []string {
	var excludes []string
	switch words[0] {
	case "grep":
		excludes = grepSecretExcludes
	case "rg":
		excludes = rgSecretExcludes
	default:
		return words[1:]
	}
	split := len(words) // позиция первого слова "--"
	for i, w := range words[1:] {
		if w == "--" {
			split = i + 1
			break
		}
	}
	args := make([]string, 0, len(words)+len(excludes))
	if words[0] == "rg" {
		args = append(args, "--no-config")
	}
	args = append(args, words[1:split]...)
	// Копия первого исключения: висячий флаг модели, ждущий отдельного значения
	// (--label, --exclude-dir, -e), забирает её себе, и все шаблоны остаются в силе.
	args = append(args, excludes[0])
	args = append(args, excludes...)
	args = append(args, words[split:]...)
	return args
}

// excludingFlag — флаг называет файл, чтобы его пропустить, а не прочитать.
// Имя флага сравнивается целиком: --exclude-from читает файл, а не исключает.
func excludingFlag(flag, val string) bool {
	switch flag {
	case "--exclude", "--exclude-dir":
		return true
	case "--glob", "--iglob":
		return strings.HasPrefix(val, "!")
	}
	return false
}

func commandAllowed(words, allow []string) bool {
	for _, entry := range allow {
		parts := strings.Fields(entry)
		if len(parts) > len(words) {
			continue
		}
		if slices.Equal(parts, words[:len(parts)]) {
			return true
		}
	}
	return false
}

// shortFlagHas — короткий флаг (одно «-») содержит хоть одну из букв.
func shortFlagHas(w, letters string) bool {
	return strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--") && strings.ContainsAny(w, letters)
}

// isDereferenceFlag — --dereference-recursive или его сокращение: GNU grep
// принимает любое однозначное начало длинного флага (от --de).
func isDereferenceFlag(w string) bool {
	return len(w) >= len("--de") && strings.HasPrefix("--dereference-recursive", w)
}

// Флаги go, меняющие машину пользователя: настройки, кэши, сервер документации.
// Имя сравнивается целиком: -installsuffix и -modcacherw не попадают.
var goBadFlags = map[string][]string{
	"env":   {"w", "u"},
	"clean": {"i", "cache", "modcache", "testcache", "fuzzcache"},
	"doc":   {"http"},
	// -o у vendor задаёт каталог назначения: «-o .» стирает копию целиком.
	"mod":  {"o"},
	"work": {"o"},
}

// goFlagName — имя флага go: один или два дефиса, значение после «=» отброшено.
func goFlagName(w string) string {
	if !strings.HasPrefix(w, "-") {
		return ""
	}
	name, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(w, "-"), "-"), "=")
	return name
}

// hasDangerousFlags отклоняет флаги разрешённых команд, которые исполняют
// программы, пишут файлы или переходят по ссылкам: find -exec/-delete,
// rg --pre*/--follow, git --output*/--ext-diff/--textconv, grep -R/-S,
// у go — env/clean/doc. У git отказ всегда: и на машине, и в песочнице.
func hasDangerousFlags(words []string) bool {
	switch words[0] {
	case "go":
		// Меньше двух слов отклонит белый список; флаг перед подкомандой
		// скрыл бы её от проверки.
		if len(words) < 2 {
			return false
		}
		if strings.HasPrefix(words[1], "-") {
			return true
		}
		bad := goBadFlags[words[1]]
		return slices.ContainsFunc(words[2:], func(w string) bool {
			return slices.Contains(bad, goFlagName(w))
		})
	case "find":
		return slices.ContainsFunc(words[1:], func(w string) bool {
			return slices.Contains(findBadFlags, w)
		})
	case "grep":
		return slices.ContainsFunc(words[1:], func(w string) bool {
			return isDereferenceFlag(w) || shortFlagHas(w, "RS")
		})
	case "rg":
		return slices.ContainsFunc(words[1:], func(w string) bool {
			return strings.HasPrefix(w, "--pre") || strings.HasPrefix(w, "--hostname-bin") ||
				w == "--follow" || shortFlagHas(w, "L")
		})
	case "git":
		// --no-index сравнивает файлы мимо индекса: незакоммиченные секреты
		// из каталога попали бы в вывод. --ext-diff и --textconv вернули бы
		// программы из настроек пользователя: последний флаг у git побеждает
		// (design own-git-config §2); --no-ext-diff, --no-textconv и --text
		// разрешены — сверяется начало слова.
		return slices.ContainsFunc(words[1:], func(w string) bool {
			return strings.HasPrefix(w, "--output") || w == "--no-index" ||
				strings.HasPrefix(w, "--ext-diff") || strings.HasPrefix(w, "--textconv")
		})
	}
	return false
}

// --- обрезка вывода (дизайн §6) ------------------------------------------------------------

func truncate(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	cut := max
	// Откат к началу руны, чтобы не разрезать символ UTF-8.
	for cut > 0 && cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut--
	}
	head := s[:cut]
	return head + fmt.Sprintf("\n[output truncated: %d bytes of %d]", len(head), len(s))
}
