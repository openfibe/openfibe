// Package snapshot — снимки рабочей копии в теневом git-репозитории вне проекта
// (add-gui, design §7, §7.1). О диалогах пакет не знает: ссылки и шаги задаёт chat.
package snapshot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/native/tools"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/tooldiag"
)

// MaxNewFile — новый файл больше этого попадает в снимок, только если его записал инструмент правки.
const MaxNewFile = 10 << 20

// attributes — побайтное хранение: info/attributes сильнее .gitattributes проекта.
const attributes = "* -text -eol -ident -filter -working-tree-encoding\n"

// shadowConfig — настройки теневого репозитория; ignoreCase и precomposeUnicode git ставит сам.
var shadowConfig = [][2]string{
	{"core.autocrlf", "false"},
	{"core.safecrlf", "false"},
	{"core.fileMode", "true"},
	{"core.symlinks", "true"},
	{"core.hooksPath", "/dev/null"},
	{"gc.auto", "0"},
}

// DefaultRoot — каталог теневых репозиториев: FIBE_SNAPSHOTS или <home>/.local/share/fibe/snapshots.
func DefaultRoot() (string, error) {
	if p := os.Getenv("FIBE_SNAPSHOTS"); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".local", "share", "fibe", "snapshots"), nil
}

// Repo — теневой репозиторий одного проекта. Один на проект в процессе:
// снимки идут через общий индекс и поэтому выполняются по одному.
type Repo struct {
	mu      sync.Mutex
	project string
	gitDir  string
	// diag — приём типизированных событий диагностики отмен (nil — выключена):
	// фактические точки ожидания блокировок на пути вызова.
	diag tooldiag.Sink
	// data — каталоги самого приложения внутри проекта (открыта домашняя папка): хранилище
	// снимков росло бы от каждого снимка самого себя.
	data []string
}

// Open открывает теневой репозиторий проекта, при первом вызове создаёт его.
func Open(ctx context.Context, root, project string) (*Repo, error) {
	abs, err := filepath.Abs(project)
	if err != nil {
		return nil, fmt.Errorf("absolute path %q: %w", project, err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, fmt.Errorf("project path %q: %w", abs, err)
	}
	sum := sha256.Sum256([]byte(resolved))
	r := &Repo{project: resolved, gitDir: filepath.Join(root, hex.EncodeToString(sum[:])+".git")}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("create snapshot directory: %w", err)
	}
	if err := r.findData(root); err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(r.gitDir, "HEAD")); err == nil {
		return r, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("check snapshot repository: %w", err)
	}
	if err := r.create(ctx, root); err != nil {
		return nil, err
	}
	return r, nil
}

// OpenDiag открывает теневой репозиторий проекта с приёмом типизированных событий
// диагностики отмен: ожидание и получение замка, чтение правил исключений и итог
// снимка помечаются этапами с ID хода и вызова из контекста. Сроки, разрешения
// и порядок синхронизации диагностика не меняет.
func OpenDiag(ctx context.Context, root, project string, diag tooldiag.Sink) (*Repo, error) {
	r, err := Open(ctx, root, project)
	if err != nil {
		return nil, err
	}
	r.diag = diag
	return r, nil
}

// findData находит внутри проекта хранилище снимков root и каталог данных приложения.
func (r *Repo) findData(root string) error {
	dirs := []string{root}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".local", "share", "fibe"))
	}
	for _, d := range dirs {
		abs, err := filepath.Abs(d)
		if err != nil {
			return fmt.Errorf("absolute path %q: %w", d, err)
		}
		resolved, err := filepath.EvalSymlinks(abs)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("application data path %q: %w", abs, err)
		}
		if rel, err := filepath.Rel(r.project, resolved); err == nil && rel != "." && filepath.IsLocal(rel) {
			r.data = append(r.data, filepath.ToSlash(rel)+"/")
		}
	}
	return nil
}

// create собирает теневой репозиторий во временном каталоге и переносит его на место:
// наполовину созданный репозиторий не остаётся.
func (r *Repo) create(ctx context.Context, root string) error {
	tmp, err := os.MkdirTemp(root, ".new-")
	if err != nil {
		return fmt.Errorf("create snapshot repository: %w", err)
	}
	defer os.RemoveAll(tmp)
	env := cleanEnv("GIT_DIR=" + tmp)
	if _, err := r.git(ctx, env, nil, "init", "-q", "--bare", "--template="); err != nil {
		return fmt.Errorf("create snapshot repository: %w", err)
	}
	for _, kv := range shadowConfig {
		if _, err := r.git(ctx, env, nil, "config", kv[0], kv[1]); err != nil {
			return fmt.Errorf("configure snapshot repository: %w", err)
		}
	}
	if err := os.MkdirAll(filepath.Join(tmp, "info"), 0o700); err != nil {
		return fmt.Errorf("configure snapshot repository: %w", err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "info", "attributes"), []byte(attributes), 0o600); err != nil {
		return fmt.Errorf("configure snapshot repository: %w", err)
	}
	if err := os.Chmod(tmp, 0o700); err != nil {
		return fmt.Errorf("configure snapshot repository: %w", err)
	}
	if err := os.Rename(tmp, r.gitDir); err != nil {
		// Репозиторий успел создать другой вызов — берём его.
		if _, sErr := os.Stat(filepath.Join(r.gitDir, "HEAD")); sErr == nil {
			return nil
		}
		return fmt.Errorf("create snapshot repository: %w", err)
	}
	return nil
}

// cleanEnv — окружение процесса без переменных git пользователя и его настроек.
func cleanEnv(extra ...string) []string {
	var out []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "GIT_") {
			out = append(out, e)
		}
	}
	out = append(out, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	return append(out, extra...)
}

func (r *Repo) env() []string {
	return cleanEnv("GIT_DIR="+r.gitDir, "GIT_WORK_TREE="+r.project, "GIT_INDEX_FILE="+filepath.Join(r.gitDir, "index"))
}

// git исполняет git из корня проекта; ошибка содержит текст git.
func (r *Repo) git(ctx context.Context, env []string, stdin []byte, args ...string) (proc.Result, error) {
	res, err := gitx.Run(ctx, r.project, env, stdin, args...)
	if err != nil {
		return res, fmt.Errorf("git %s: %w (%s)", args[0], err, strings.TrimSpace(string(res.Stderr)))
	}
	return res, nil
}

// shadow — git над теневым репозиторием с литеральными путями.
func (r *Repo) shadow(ctx context.Context, stdin []byte, args ...string) (proc.Result, error) {
	return r.git(ctx, r.env(), stdin, append([]string{"--literal-pathspecs"}, args...)...)
}

// Snapshot — снятое дерево. Skipped — новые файлы больше MaxNewFile, не вошедшие в него;
// Nested — вложенные репозитории (с «/» на конце), их содержимое в снимок не входит.
// Оба списка — в порядке путей, как их отдаёт git. Missed — записанные инструментом
// правки пути, которые git не взял: они внутри вложенного репозитория.
type Snapshot struct {
	Tree    string
	Skipped []string
	Nested  []string
	Missed  []string
	// omitted — всё, что было на диске и не вошло; каталог целиком — с «/» на конце.
	omitted map[string]bool
}

// Take снимает рабочую копию; force — пути, записанные инструментом правки: они входят
// в снимок, даже игнорируемые или большие. Непустой keep (refs/fibe/…) — ссылка
// keep/<дерево>: снимок переживает уборку теневого репозитория.
func (r *Repo) Take(ctx context.Context, keep string, force []string) (Snapshot, error) {
	return r.take(ctx, keep, force, nil)
}

// TakeAfter — снимок после действия, перед которым снят before. Что не вошло в before, не
// входит и сюда, хотя действие могло изменить границы (git init, правка .gitignore):
// иначе откат счёл бы такой файл созданным и удалил его.
func (r *Repo) TakeAfter(ctx context.Context, keep string, force []string, before Snapshot) (Snapshot, error) {
	return r.take(ctx, keep, force, &before)
}

func (r *Repo) take(ctx context.Context, keep string, force []string, before *Snapshot) (fin Snapshot, err error) {
	forced, err := cleanPaths(force)
	if err != nil {
		return Snapshot{}, err
	}
	if keep != "" && !strings.HasPrefix(keep, "refs/fibe/") {
		return Snapshot{}, fmt.Errorf("take snapshot: ref %q is outside refs/fibe/", keep)
	}
	end := tooldiag.Begin(ctx, r.diag, tooldiag.PhaseSnapshot)
	defer func() { end(tooldiag.Status(ctx, err != nil)) }()
	locked := tooldiag.Begin(ctx, r.diag, tooldiag.PhaseRepoLock)
	r.mu.Lock()
	defer r.mu.Unlock()
	locked(tooldiag.OutcomeOK)
	excluded := tooldiag.Begin(ctx, r.diag, tooldiag.PhaseExcludes)
	outside, err := r.writeExcludes(ctx)
	excluded(tooldiag.Status(ctx, err != nil))
	if err != nil {
		return Snapshot{}, err
	}
	res, err := r.shadow(ctx, nil, "ls-files", "-o", "--exclude-standard", "-z")
	if err != nil {
		return Snapshot{}, fmt.Errorf("take snapshot: %w", err)
	}
	var snap Snapshot
	var big []string
	left := map[string]bool{} // что не войдёт, кроме Nested и Skipped
	skip := map[string]bool{}
	for _, d := range r.data {
		skip[d] = true
	}
	if before != nil {
		maps.Copy(skip, before.omitted)
	}
	for _, p := range splitZ(res.Stdout) {
		if slices.Contains(forced, p) {
			continue
		}
		// Исключается только то, что git взял бы: на игнорируемый путь в списке он отвечает ошибкой.
		if o := covers(skip, p); o != "" {
			left[o] = true
			continue
		}
		if strings.HasSuffix(p, "/") {
			snap.Nested = append(snap.Nested, p)
			continue
		}
		// Вне репозитория правил игнорирования нет: секрет копировался бы в хранилище.
		if outside && tools.IsSecret(p) {
			left[p] = true
			continue
		}
		if info, err := os.Lstat(filepath.Join(r.project, filepath.FromSlash(p))); err == nil && info.Mode().IsRegular() && info.Size() > MaxNewFile {
			big = append(big, p)
		}
	}
	if snap.Skipped, err = r.untrackedByUser(ctx, big); err != nil {
		return Snapshot{}, err
	}
	var spec bytes.Buffer
	for _, p := range slices.Concat(snap.Nested, snap.Skipped, slices.Sorted(maps.Keys(left))) {
		spec.WriteString(":(exclude,literal)" + p + "\x00")
	}
	args := []string{"add", "-A"}
	if spec.Len() > 0 {
		args = append(args, "--pathspec-from-file=-", "--pathspec-file-nul")
	}
	if _, err := r.git(ctx, r.env(), spec.Bytes(), args...); err != nil {
		return Snapshot{}, fmt.Errorf("take snapshot: %w", err)
	}
	// Путь внутри вложенного репозитория git пропускает сам, без ошибки.
	var add []string
	for _, p := range forced {
		if _, err := os.Lstat(filepath.Join(r.project, filepath.FromSlash(p))); err == nil {
			add = append(add, p)
		}
	}
	if len(add) > 0 {
		if _, err := r.shadow(ctx, nil, append([]string{"add", "-f", "--"}, add...)...); err != nil {
			return Snapshot{}, fmt.Errorf("take snapshot: %w", err)
		}
		res, err := r.shadow(ctx, nil, append([]string{"ls-files", "-z", "--"}, add...)...)
		if err != nil {
			return Snapshot{}, fmt.Errorf("take snapshot: %w", err)
		}
		taken := splitZ(res.Stdout)
		// Имя в другом регистре или юникоде git записывает по-своему: одного ответа мало.
		snap.Missed = slices.DeleteFunc(add, func(p string) bool { return slices.Contains(taken, p) || !r.inNested(p) })
	}
	if before == nil {
		if snap.omitted, err = r.ignored(ctx); err != nil {
			return Snapshot{}, err
		}
		for _, p := range slices.Concat(snap.Nested, snap.Skipped) {
			snap.omitted[p] = true
		}
		maps.Copy(snap.omitted, left)
	}
	res, err = r.shadow(ctx, nil, "write-tree")
	if err != nil {
		return Snapshot{}, fmt.Errorf("take snapshot: %w", err)
	}
	snap.Tree = strings.TrimSpace(string(res.Stdout))
	if keep != "" {
		if _, err := r.shadow(ctx, nil, "update-ref", keep+"/"+snap.Tree, snap.Tree); err != nil {
			return Snapshot{}, fmt.Errorf("take snapshot: %w", err)
		}
	}

	return snap, nil
}

// ignored — игнорируемые пути копии, которых нет в снимке. Каталог назван целиком, только
// если под правило попал он сам: новый файл рядом с игнорируемыми в снимок войдёт.
func (r *Repo) ignored(ctx context.Context) (map[string]bool, error) {
	res, err := r.shadow(ctx, nil, "status", "--porcelain", "-z", "--no-renames", "--untracked-files=all", "--ignored=matching")
	if err != nil {
		return nil, fmt.Errorf("take snapshot: %w", err)
	}
	out := map[string]bool{}
	for _, l := range splitZ(res.Stdout) {
		if p, ok := strings.CutPrefix(l, "!! "); ok {
			out[p] = true
		}
	}
	return out, nil
}

// inNested — над путём p внутри проекта есть каталог со своим .git.
func (r *Repo) inNested(p string) bool { root, _ := r.NestedRoot(p); return root != "" }

// NestedRoot возвращает ближайший вложенный репозиторий и признак связанного дерева.
func (r *Repo) NestedRoot(p string) (string, bool) {
	if !filepath.IsLocal(p) {
		return "", false
	}
	for d := path.Dir(p); d != "."; d = path.Dir(d) {
		if info, err := os.Lstat(filepath.Join(r.project, filepath.FromSlash(d), ".git")); err == nil {
			return d, info.Mode().IsRegular()
		}
	}
	return "", false
}

// covers — запись set, в которую входит путь p: он сам или каталог над ним; "" — нет.
func covers(set map[string]bool, p string) string {
	if set[p] {
		return p
	}
	for i, c := range p {
		if c == '/' && set[p[:i+1]] {
			return p[:i+1]
		}
	}
	return ""
}

// cleanPaths проверяет пути инструмента: относительные, внутри корня, не в .git и .fibe.
func cleanPaths(paths []string) ([]string, error) {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		c, err := checkPath(p)
		if err != nil {
			return nil, fmt.Errorf("take snapshot: %w", err)
		}
		out = append(out, c)
	}
	return out, nil
}

// checkPath — путь от корня в виде с «/»; вне корня, в .git или .fibe — ошибка.
func checkPath(p string) (string, error) {
	slash := filepath.ToSlash(p)
	c := path.Clean(slash)
	bad := path.IsAbs(slash) || c == "." || c == ".." || strings.HasPrefix(c, "../")
	for _, part := range strings.Split(c, "/") {
		if part == ".git" {
			bad = true
		}
	}
	if bad || c == ".fibe" || strings.HasPrefix(c, ".fibe/") {
		return "", fmt.Errorf("path %q is outside the working copy", p)
	}
	return c, nil
}

// writeExcludes собирает info/exclude теневого: .fibe и правила игнорирования пользователя.
// Проект в подкаталоге репозитория: правила выше проекта теневой git не видит, а шаблоны
// info/exclude привязаны к корню репозитория — поэтому берутся сами игнорируемые пути.
// Вне репозитория (outside) добавляются каталоги зависимостей и кэшей.
func (r *Repo) writeExcludes(ctx context.Context) (outside bool, err error) {
	var buf bytes.Buffer
	buf.WriteString("/.fibe\n")
	for _, d := range r.data {
		if pat, ok := literalPattern(d); ok {
			buf.WriteString(pat + "\n")
		}
	}
	ignored, sub, outside, err := r.ignoredInSubdir(ctx)
	if err != nil {
		return false, fmt.Errorf("read ignore rules: %w", err)
	}
	if outside {
		for _, d := range gitx.NoiseDirs() {
			buf.WriteString(d + "/\n")
		}
	}
	if sub {
		for _, p := range ignored {
			if pat, ok := literalPattern(p); ok {
				buf.WriteString(pat + "\n")
			}
		}
		return false, r.saveExcludes(buf.Bytes())
	}
	files, err := r.userExcludeFiles(ctx)
	if err != nil {
		return false, fmt.Errorf("read ignore rules: %w", err)
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("read ignore rules: %w", err)
		}
		buf.Write(data)
		buf.WriteString("\n")
	}
	return outside, r.saveExcludes(buf.Bytes())
}

func (r *Repo) saveExcludes(data []byte) error {
	if err := os.WriteFile(filepath.Join(r.gitDir, "info", "exclude"), data, 0o600); err != nil {
		return fmt.Errorf("write ignore rules: %w", err)
	}
	return nil
}

// ignoredInSubdir — для проекта в подкаталоге репозитория пользователя его неотслеживаемые
// игнорируемые пути (каталог — одной строкой с «/»); sub = false — проект не такой,
// outside — он вне репозитория.
func (r *Repo) ignoredInSubdir(ctx context.Context) (paths []string, sub, outside bool, err error) {
	res, err := gitx.Run(ctx, r.project, nil, nil, "rev-parse", "--show-prefix")
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, false, ctx.Err()
		}
		return nil, false, true, nil // не репозиторий
	}
	if strings.TrimSpace(string(res.Stdout)) == "" {
		return nil, false, false, nil
	}
	res, err = gitx.Run(ctx, r.project, nil, nil, "ls-files", "-o", "-i", "--exclude-standard", "--directory", "-z")
	if err != nil {
		return nil, true, false, fmt.Errorf("git ls-files: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	return splitZ(res.Stdout), true, false, nil
}

// literalPattern — шаблон gitignore, совпадающий ровно с путём p от корня; путь с
// переводом строки шаблоном не записать.
func literalPattern(p string) (string, bool) {
	if strings.ContainsAny(p, "\n\r") {
		return "", false
	}
	var b strings.Builder
	b.WriteString("/")
	for i, c := range p {
		if strings.ContainsRune(`\*?[`, c) || c == ' ' && strings.TrimRight(p[i:], " /") == "" {
			b.WriteByte('\\')
		}
		b.WriteRune(c)
	}
	return b.String(), true
}

// userExcludeFiles — info/exclude репозитория пользователя и его core.excludesFile.
func (r *Repo) userExcludeFiles(ctx context.Context) ([]string, error) {
	var files []string
	res, err := gitx.Run(ctx, r.project, nil, nil, "rev-parse", "--git-path", "info/exclude")
	switch {
	case err == nil:
		p := strings.TrimSpace(string(res.Stdout))
		if !filepath.IsAbs(p) {
			p = filepath.Join(r.project, p)
		}
		files = append(files, p)
	case ctx.Err() != nil:
		return nil, ctx.Err()
	}
	// Не репозиторий — правил репозитория нет; глобальные действуют и тогда.
	res, err = gitx.Run(ctx, r.project, nil, nil, "config", "--path", "core.excludesFile")
	switch {
	case err == nil:
		files = append(files, strings.TrimSpace(string(res.Stdout)))
	case res.ExitCode == 1 && ctx.Err() == nil:
		if p := defaultExcludes(); p != "" {
			files = append(files, p)
		}
	default:
		return nil, fmt.Errorf("git config core.excludesFile: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	return files, nil
}

func defaultExcludes() string {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "git", "ignore")
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".config", "git", "ignore")
	}
	return ""
}

// untrackedByUser — из путей те, что пользователь не отслеживает.
func (r *Repo) untrackedByUser(ctx context.Context, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	res, err := gitx.Run(ctx, r.project, nil, nil, append([]string{"--literal-pathspecs", "ls-files", "-z", "--"}, paths...)...)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Не репозиторий: отслеживаемых файлов нет.
		return paths, nil
	}
	tracked := splitZ(res.Stdout)
	var out []string
	for _, p := range paths {
		if !slices.Contains(tracked, p) {
			out = append(out, p)
		}
	}
	return out, nil
}

func splitZ(b []byte) []string {
	var out []string
	for _, s := range strings.Split(string(b), "\x00") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Entry — запись пути в снимке; Mode "" — пути нет.
type Entry struct {
	Mode string
	Blob string
}

// Change — путь, разный в двух снимках.
type Change struct {
	Path     string
	Old, New Entry
}

func entry(mode, blob string) Entry {
	if strings.Trim(mode, "0") == "" {
		return Entry{}
	}
	return Entry{Mode: mode, Blob: blob}
}

// Changes — пути, различающиеся в деревьях from и to, по порядку путей.
func (r *Repo) Changes(ctx context.Context, from, to string) ([]Change, error) {
	res, err := r.shadow(ctx, nil, "diff-tree", "-r", "-z", "--no-renames", "--raw", from, to)
	if err != nil {
		return nil, fmt.Errorf("compare snapshots: %w", err)
	}
	parts := strings.Split(string(res.Stdout), "\x00")
	var out []Change
	for i := 0; i+1 < len(parts); i += 2 {
		f := strings.Fields(strings.TrimPrefix(parts[i], ":"))
		if len(f) < 5 {
			return nil, fmt.Errorf("compare snapshots: unexpected line %q", parts[i])
		}
		out = append(out, Change{Path: parts[i+1], Old: entry(f[0], f[2]), New: entry(f[1], f[3])})
	}
	slices.SortFunc(out, func(a, b Change) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}

// Entries — записи путей в дереве; путь, которого нет, — Entry{}.
func (r *Repo) Entries(ctx context.Context, tree string, paths []string) (map[string]Entry, error) {
	out := make(map[string]Entry, len(paths))
	for _, p := range paths {
		out[p] = Entry{}
	}
	for chunk := range slices.Chunk(paths, 500) {
		res, err := r.shadow(ctx, nil, append([]string{"ls-tree", "-z", "--full-tree", tree, "--"}, chunk...)...)
		if err != nil {
			return nil, fmt.Errorf("read snapshot: %w", err)
		}
		for _, line := range splitZ(res.Stdout) {
			meta, p, ok := strings.Cut(line, "\t")
			f := strings.Fields(meta)
			if !ok || len(f) != 3 {
				return nil, fmt.Errorf("read snapshot: unexpected line %q", line)
			}
			out[p] = Entry{Mode: f[0], Blob: f[2]}
		}
	}
	return out, nil
}

// Patch — текстовый диф путей paths между деревьями; двоичный файл git называет строкой.
func (r *Repo) Patch(ctx context.Context, from, to string, paths []string) (string, error) {
	if len(paths) == 0 {
		return "", nil
	}
	// Имена — как есть, без восьмеричных кодов: диф показывают человеку.
	res, err := r.shadow(ctx, nil, append([]string{"-c", "core.quotePath=false", "diff-tree", "-r", "-p", "--no-renames", from, to, "--"}, paths...)...)
	if err != nil {
		return "", fmt.Errorf("diff snapshots: %w", err)
	}
	return string(res.Stdout), nil
}

// Compose — дерево base с заменёнными записями; Entry{} убирает путь.
func (r *Repo) Compose(ctx context.Context, base string, entries map[string]Entry) (string, error) {
	tmp, err := os.CreateTemp(r.gitDir, "compose-index-")
	if err != nil {
		return "", fmt.Errorf("compose snapshot: %w", err)
	}
	index := tmp.Name()
	_ = tmp.Close()
	_ = os.Remove(index) // git создаёт индекс сам: пустой файл он счёл бы испорченным
	defer os.Remove(index)
	env := cleanEnv("GIT_DIR="+r.gitDir, "GIT_WORK_TREE="+r.project, "GIT_INDEX_FILE="+index)
	if _, err := r.git(ctx, env, nil, "read-tree", base); err != nil {
		return "", fmt.Errorf("compose snapshot: %w", err)
	}
	var info bytes.Buffer
	for p, e := range entries {
		if e.Mode == "" {
			fmt.Fprintf(&info, "0 %s\t%s\x00", strings.Repeat("0", len(base)), p)
			continue
		}
		fmt.Fprintf(&info, "%s %s\t%s\x00", e.Mode, e.Blob, p)
	}
	if _, err := r.git(ctx, env, info.Bytes(), "update-index", "-z", "--index-info"); err != nil {
		return "", fmt.Errorf("compose snapshot: %w", err)
	}
	res, err := r.git(ctx, env, nil, "write-tree")
	if err != nil {
		return "", fmt.Errorf("compose snapshot: %w", err)
	}
	return strings.TrimSpace(string(res.Stdout)), nil
}

// Has — дерево снимка на месте (его не убрал срок хранения).
func (r *Repo) Has(ctx context.Context, tree string) (bool, error) {
	res, err := gitx.Run(ctx, r.gitDir, cleanEnv("GIT_DIR="+r.gitDir), nil, "rev-parse", "--verify", "--quiet", tree+"^{tree}")
	if err == nil {
		return true, nil
	}
	if res.ExitCode == 1 && ctx.Err() == nil {
		return false, nil
	}
	return false, fmt.Errorf("check snapshot: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
}
