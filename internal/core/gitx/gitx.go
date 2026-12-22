// Package gitx управляет изолированными рабочими копиями (worktree и
// однокоммитными снимками дерева), подготовкой frozenBase и сборкой
// результирующей ветки fibe/<task-id>.
package gitx

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/openfibe/openfibe/internal/core/proc"
)

// ownConfig — настройки git самого fibe (design own-git-config §1): вид вывода
// diff и подписи не зависят от настроек пользователя, хуки и программы репозитория
// не исполняются. Порядок записей важен. Строки имеют вид «имя=значение».
var ownConfig = []string{
	"core.hooksPath=/dev/null",
	"core.fsmonitor=false",
	"safe.bareRepository=explicit",
	"commit.gpgSign=false",
	"color.diff=false",
	"diff.noprefix=false",
	"diff.mnemonicPrefix=false",
	"diff.relative=false",
	"diff.srcPrefix=a/",
	"diff.dstPrefix=b/",
	"diff.context=3",
	"diff.orderFile=/dev/null",
	// Пустое значение — «не задано»: attr.tree пользователя не берёт атрибуты.
	"attr.tree=",
}

// Run запускает git самого fibe в каталоге dir: перед args ставятся -c из ownConfig,
// настройки вызывающего в args идут после и остаются. env == nil — окружение процесса.
// Хуки, заданные прямо в настройках (git 2.54), отключаются через GIT_CONFIG_KEY_n:
// ошибка их чтения — ошибка Run с результатом вызова git, команда не запускается.
func Run(ctx context.Context, dir string, env []string, stdin []byte, args ...string) (proc.Result, error) {
	if env == nil {
		env = os.Environ()
	}
	env = safeEnv(env, dir)
	hooks, res, err := listHooks(ctx, dir, env)
	if err != nil {
		return res, fmt.Errorf("list hooks in git config: %w", err)
	}
	env = withConfigPairs(env, disabledHookPairs(hooks))
	withConfig := make([]string, 0, 2*len(ownConfig)+len(args))
	for _, kv := range ownConfig {
		withConfig = append(withConfig, "-c", kv)
	}
	withConfig = append(withConfig, args...)
	return rawGit(ctx, dir, env, stdin, withConfig...)
}

// rawGit — единственное место кода с вызовом proc.Run для git.
func rawGit(ctx context.Context, dir string, env []string, stdin []byte, args ...string) (proc.Result, error) {
	if err := Installed(); err != nil {
		return proc.Result{ExitCode: -1}, err
	}
	return proc.Run(ctx, dir, env, stdin, proc.DefaultGracePeriod, "git", args...)
}

// safeEnv отбрасывает переменные вида GIT_*_PATHSPECS (с ними git читает pathspec
// буквально, и проверка отслеживаемого конфига молча его не находит), GIT_DIFF_OPTS
// (она сильнее diff.context), GIT_ATTR_SOURCE (она сильнее attr.tree) и прежний PWD;
// в конец добавляет PWD=<абсолютный dir>. Срез вызывающего не меняется.
func safeEnv(env []string, dir string) []string {
	out := make([]string, 0, len(env)+1)
	for _, e := range env {
		name, _, _ := strings.Cut(e, "=")
		if name == "GIT_DIFF_OPTS" || name == "GIT_ATTR_SOURCE" || name == "PWD" {
			continue
		}
		if strings.HasPrefix(name, "GIT_") && strings.HasSuffix(name, "_PATHSPECS") {
			continue
		}
		out = append(out, e)
	}
	abs, aErr := filepath.Abs(dir)
	if aErr != nil {
		abs = dir
	}
	return append(out, "PWD="+abs)
}

// listHooks читает в dir имена настроек хуков из config: вывод git config —
// имена настроек, каждое заканчивается нулевым байтом; hook.<имя>.event превращается
// в hook.<имя>.enabled (отрезается только последнее .event: в имени хука бывают
// точки, пробелы и =). Код выхода 1 при живом контексте — хуков нет. Второй результат —
// proc.Result вызова: у вызывающего есть Stderr git.
func listHooks(ctx context.Context, dir string, env []string) ([]string, proc.Result, error) {
	res, err := rawGit(ctx, dir, env, nil, "config", "--null", "--name-only", "--get-regexp", `^hook\..*\.event$`)
	if err != nil {
		if res.ExitCode == 1 && ctx.Err() == nil {
			return nil, res, nil
		}
		return nil, res, err
	}
	var out []string
	for _, name := range strings.Split(string(res.Stdout), "\x00") {
		if name == "" {
			continue
		}
		hook, _ := strings.CutSuffix(name, ".event")
		out = append(out, hook+".enabled")
	}
	return out, res, nil
}

// disabledHookPairs — пары настройка=false для отключения хуков из настроек.
func disabledHookPairs(hooks []string) [][2]string {
	pairs := make([][2]string, 0, len(hooks))
	for _, h := range hooks {
		pairs = append(pairs, [2]string{h, "false"})
	}
	return pairs
}

// withConfigPairs дописывает в окружение пары GIT_CONFIG_KEY_n / GIT_CONFIG_VALUE_n,
// в конце — новая GIT_CONFIG_COUNT. Номер n начинается со значения последней
// GIT_CONFIG_COUNT в окружении: пробелы по краям не в счёт (git их принимает);
// переменной нет, она пуста, не число или отрицательное — 0. Настройки
// пользователя, переданные им же, не затираются. Пустой список — окружение не меняется.
func withConfigPairs(env []string, pairs [][2]string) []string {
	if len(pairs) == 0 {
		return env
	}
	n := 0
	for _, e := range env {
		name, val, ok := strings.Cut(e, "=")
		if name != "GIT_CONFIG_COUNT" || !ok {
			continue
		}
		if cur, cErr := strconv.Atoi(strings.TrimSpace(val)); cErr == nil && cur >= 0 {
			n = cur
		} else {
			n = 0
		}
	}
	out := make([]string, 0, len(env)+2*len(pairs)+1)
	out = append(out, env...)
	for i, p := range pairs {
		out = append(out, "GIT_CONFIG_KEY_"+strconv.Itoa(n+i)+"="+p[0])
		out = append(out, "GIT_CONFIG_VALUE_"+strconv.Itoa(n+i)+"="+p[1])
	}
	return append(out, "GIT_CONFIG_COUNT="+strconv.Itoa(n+len(pairs)))
}

// GuardEnv дополняет окружение env настройками git, которые не дают чужому процессу
// исполнять программы рабочей копии (design own-git-config §2): safe.bareRepository,
// core.hooksPath, core.fsmonitor и хуки из настроек. Переменные не убирает и PWD
// не добавляет — это делает только Run. Срез вызывающего не меняется. Ошибка чтения
// настроек содержит текст git.
func GuardEnv(ctx context.Context, dir string, env []string) ([]string, error) {
	if env == nil {
		env = os.Environ()
	}
	hooks, res, err := listHooks(ctx, dir, env)
	if err != nil {
		return nil, fmt.Errorf("%w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	pairs := [][2]string{
		{"safe.bareRepository", "explicit"},
		{"core.hooksPath", "/dev/null"},
		{"core.fsmonitor", "false"},
	}
	pairs = append(pairs, disabledHookPairs(hooks)...)
	return withConfigPairs(env, pairs), nil
}

// TextPatch заменяет содержимое двоичных файлов патча строкой «(binary content
// omitted)»: после строки, целиком равной «GIT binary patch» (она остаётся), строки
// до следующей «diff --git » заменяются ею; патч без такой строки — как есть.
func TextPatch(patch string) string {
	const marker = "GIT binary patch"
	if !strings.Contains(patch, marker) {
		return patch
	}
	lines := strings.Split(patch, "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		out = append(out, lines[i])
		if lines[i] != marker {
			continue
		}
		j := i + 1
		for j < len(lines) && !strings.HasPrefix(lines[j], "diff --git ") {
			j++
		}
		out = append(out, "(binary content omitted)")
		i = j - 1
	}
	return strings.Join(out, "\n")
}

// Repo представляет целевой git-репозиторий. Экземпляр передаётся только по указателю
// (мьютекс wtMu копируется вместе со структурой — go vet это проверяет).
type Repo struct {
	Root string
	// IsTest — правило тестового файла набора инструментов (swarm-any-language);
	// nil — правило Go: *_test.go и testdata/.
	IsTest func(slashed string) bool
	// PrepareDeps кладёт зависимости в новую рабочую копию dir, созданную с
	// WithDeps; nil — зависимостей нет.
	PrepareDeps func(ctx context.Context, dir string) error
	wtMu        sync.Mutex     // сериализует команды git worktree этого репозитория без общего реестра
	locks       *WorktreeLocks // общий реестр мьютексов git worktree по общему каталогу; nil — как раньше
}

// NewRepo создаёт обёртку над git-репозиторием в root.
func NewRepo(root string) *Repo {
	return &Repo{Root: root}
}

// ResolveRef возвращает полный SHA коммита для git-ссылки (по умолчанию HEAD).
func (r *Repo) ResolveRef(ctx context.Context, ref string) (string, error) {
	if ref == "" {
		ref = "HEAD"
	}
	res, err := r.git(ctx, r.Root, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("git rev-parse %s: %w (%s)", ref, err, strings.TrimSpace(string(res.Stderr)))
	}
	return strings.TrimSpace(string(res.Stdout)), nil
}

// TracksFibeConfig сообщает, отслеживает ли git .fibe/profiles.yaml каталога запуска.
// Root бывает подкаталогом рабочего дерева: список — весь индекс (ls-files --full-name -- :/),
// а имена сверяются с приставкой Root относительно корня. В счёт идут и имя в другом
// регистре, и отслеживаемая ссылка или подмодуль .fibe, и любое имя, которое файловая
// система считает тем же файлом на диске.
func (r *Repo) TracksFibeConfig(ctx context.Context) (bool, error) {
	// Root может быть подкаталогом: корень и имя каталога берутся отдельными командами,
	// отрезается один завершающий перевод строки (имя каталога может кончаться пробелом).
	topRes, err := r.git(ctx, r.Root, "rev-parse", "--show-toplevel")
	if err != nil {
		return false, fmt.Errorf("check whether .fibe/profiles.yaml is tracked: %w (%s)", err, strings.TrimSpace(string(topRes.Stderr)))
	}
	top := strings.TrimSuffix(string(topRes.Stdout), "\n")
	preRes, err := r.git(ctx, r.Root, "rev-parse", "--show-prefix")
	if err != nil {
		return false, fmt.Errorf("check whether .fibe/profiles.yaml is tracked: %w (%s)", err, strings.TrimSpace(string(preRes.Stderr)))
	}
	prefix := strings.TrimSuffix(string(preRes.Stdout), "\n")
	// --full-name и :/ — весь индекс, пути от корня: без них из подкаталога «Sub»
	// не показываются пути, записанные в git как «sub/…» (ревью cf50ce0).
	res, err := r.git(ctx, r.Root, "ls-files", "-z", "--full-name", "--", ":/")
	if err != nil {
		return false, fmt.Errorf("check whether .fibe/profiles.yaml is tracked: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	// Файлы сверки на диске: Lstat (не Stat) — ссылка сверяется сама, а не цель.
	// От корня рабочего дерева. Файла нет — сверять не с чем, остаётся имя;
	// другая ошибка — ошибка.
	prefixSlashes := strings.Count(prefix, "/")
	fibeName := prefix + ".fibe"
	var fibeInfo, profilesInfo os.FileInfo
	fibeInfo, err = os.Lstat(filepath.Join(top, fibeName))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("check whether .fibe/profiles.yaml is tracked: %w", err)
	}
	profilesInfo, err = os.Lstat(filepath.Join(top, fibeName, "profiles.yaml"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("check whether .fibe/profiles.yaml is tracked: %w", err)
	}
	for _, p := range strings.Split(string(res.Stdout), "\x00") {
		if p == "" {
			continue
		}
		// Путь сверяется только той же глубины: столько же слэшей, сколько в
		// приставке, — ссылка или подмодуль; на один больше — конфиг.
		name, info := fibeName, fibeInfo
		if slashes := strings.Count(p, "/"); slashes == prefixSlashes+1 {
			name, info = fibeName+"/profiles.yaml", profilesInfo
		} else if slashes != prefixSlashes {
			continue
		}
		if strings.EqualFold(p, name) {
			return true, nil
		}
		// Другое имя того же файла на диске (например, лигатура вместо «fi»).
		if info != nil {
			if fi, lErr := os.Lstat(filepath.Join(top, p)); lErr == nil && os.SameFile(info, fi) {
				return true, nil
			}
		}
	}
	return false, nil
}

// CheckFibeDir проверяет индекс на ссылку (120000) или подмодуль (160000) под
// каталогом .fibe каталога запуска: fibe заводит рабочую копию под .fibe/wt, и
// такая запись ведёт к записи и удалению в чужом каталоге (design
// untrusted-repo-edges §1). Решает индекс, а не Lstat: своя неотслеживаемая
// ссылка пользователя работает, как раньше. Отказ — до первой записи и первого
// удаления под .fibe; вызывается первым действием под мьютексом в excludeFibeDir.
func (r *Repo) CheckFibeDir(ctx context.Context) error {
	// 1. .fibe нет на диске каталога запуска — писать не через что.
	if _, err := os.Lstat(filepath.Join(r.Root, ".fibe")); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("check .fibe directory: %w", err)
	}
	// Рабочего дерева нет (каталог рядом с голым репозиторием) — коммит ничего
	// в каталог не принёс.
	inRes, err := r.git(ctx, r.Root, "rev-parse", "--is-inside-work-tree")
	if err != nil {
		return fmt.Errorf("check .fibe against repository index: %w (%s)", err, strings.TrimSpace(string(inRes.Stderr)))
	}
	if strings.TrimSpace(string(inRes.Stdout)) == "false" {
		return nil
	}
	// 2. Корень рабочего дерева и приставка каталога запуска — два отдельных
	// вызова; у вывода отрезается ровно один завершающий перевод строки (имя
	// каталога может кончаться пробелом).
	topRes, err := r.git(ctx, r.Root, "rev-parse", "--show-toplevel")
	if err != nil {
		return fmt.Errorf("check .fibe against repository index: %w (%s)", err, strings.TrimSpace(string(topRes.Stderr)))
	}
	top := strings.TrimSuffix(string(topRes.Stdout), "\n")
	preRes, err := r.git(ctx, r.Root, "rev-parse", "--show-prefix")
	if err != nil {
		return fmt.Errorf("check .fibe against repository index: %w (%s)", err, strings.TrimSpace(string(preRes.Stderr)))
	}
	prefix := strings.TrimSuffix(string(preRes.Stdout), "\n")
	// Весь индекс, а не pathspec «.fibe»: имя может быть записано в другом
	// регистре. --full-name и :/ — пути от корня: без них из подкаталога
	// показываются не все записи.
	lsRes, err := r.git(ctx, r.Root, "ls-files", "-z", "--stage", "--full-name", "--", ":/")
	if err != nil {
		return fmt.Errorf("check .fibe against repository index: %w (%s)", err, strings.TrimSpace(string(lsRes.Stderr)))
	}
	// .fibe каталога запуска на диске: записи сверяются с ним через os.SameFile,
	// в каком бы регистре имя ни было записано.
	var fibeInfo os.FileInfo
	if fi, lErr := os.Lstat(filepath.Join(top, prefix, ".fibe")); lErr == nil {
		fibeInfo = fi
	} else if !errors.Is(lErr, os.ErrNotExist) {
		return fmt.Errorf("check .fibe directory: %w", lErr)
	}
	prefixDepth := strings.Count(prefix, "/")
	for _, entry := range strings.Split(string(lsRes.Stdout), "\x00") {
		// Запись "<режим> <sha> <этап>\t<путь>", разделитель записей — NUL.
		meta, path, ok := strings.Cut(entry, "\t")
		if !ok {
			continue
		}
		mode, _, _ := strings.Cut(meta, " ")
		if mode != "120000" && mode != "160000" {
			continue
		}
		// Первые prefixDepth+1 частей пути — каталог .fibe каталога запуска:
		// на диске это тот же файл, что и .fibe, в каком бы регистре ни записано.
		parts := strings.Split(path, "/")
		if len(parts) < prefixDepth+1 {
			continue
		}
		head := filepath.Join(top, filepath.FromSlash(strings.Join(parts[:prefixDepth+1], "/")))
		fi, lErr := os.Lstat(head)
		if lErr != nil || fibeInfo == nil || !os.SameFile(fibeInfo, fi) {
			continue
		}
		// 4. На диске записи уже нет — пропуск.
		full := filepath.Join(top, filepath.FromSlash(path))
		fi, lErr = os.Lstat(full)
		if lErr != nil {
			continue
		}
		if mode == "120000" {
			if fi.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("repository tracks symbolic link %s: fibe would write through it, remove the link first", path)
			}
			continue
		}
		// Подмодуль: наполнен, если в каталоге на диске есть .git; ненаполненный
		// каталог наполняет и сам fibe — это не признак.
		if fi.IsDir() {
			if _, gErr := os.Lstat(filepath.Join(full, ".git")); gErr == nil {
				return fmt.Errorf("repository tracks submodule %s: fibe would write into it, remove the submodule first", path)
			}
		}
	}
	return nil
}

// writeInside записывает data в файл rel внутри каталога dir: os.Root сам
// раскрывает ссылки и отказывает пути, ведущему за пределы dir. rel — путь
// от dir; filepath.Dir(rel) может быть «.», MkdirAll его допускает.
func writeInside(dir, rel string, data []byte) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.MkdirAll(filepath.Dir(rel), 0o755); err != nil {
		return err
	}
	return root.WriteFile(rel, data, 0o644)
}

// PrepareFrozenBase формирует базовый коммит frozenBase поверх baseRef с учётом
// незакоммиченных или новых файлов frozenPaths из рабочего дерева репозитория.
// Текущая ветка и HEAD пользователя не изменяются.
func (r *Repo) PrepareFrozenBase(ctx context.Context, taskID, baseRef string, frozenPaths []string) (baseSHA, frozenSHA string, err error) {
	baseSHA, err = r.ResolveRef(ctx, baseRef)
	if err != nil {
		return "", "", err
	}
	if len(frozenPaths) == 0 {
		return baseSHA, baseSHA, nil
	}

	wtDir := filepath.Join(r.Root, ".fibe", "wt", taskID+"-frozenbase")
	if err := r.excludeFibeDir(ctx); err != nil {
		return "", "", err
	}
	_ = os.RemoveAll(wtDir)
	if err := os.MkdirAll(filepath.Dir(wtDir), 0o755); err != nil {
		return "", "", fmt.Errorf("create worktree directory: %w", err)
	}
	if res, err := r.addWorktree(ctx, wtDir, baseSHA); err != nil {
		return "", "", fmt.Errorf("create frozenbase worktree: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	defer func() {
		r.removeWorktree(context.Background(), wtDir)
		_ = os.RemoveAll(wtDir)
	}()

	cleans := make([]string, 0, len(frozenPaths))
	for _, rel := range frozenPaths {
		clean := filepath.Clean(rel)
		if filepath.IsAbs(clean) {
			rRel, rErr := filepath.Rel(r.Root, clean)
			if rErr != nil {
				return "", "", fmt.Errorf("frozen test path %s is outside the repository: %w", rel, rErr)
			}
			clean = rRel
		}
		src := filepath.Join(r.Root, clean)
		data, rErr := os.ReadFile(src)
		if rErr != nil {
			return "", "", fmt.Errorf("read frozen test %s: %w", clean, rErr)
		}
		if err := writeInside(wtDir, clean, data); err != nil {
			return "", "", fmt.Errorf("write frozen test %s: %w", clean, err)
		}
		cleans = append(cleans, filepath.ToSlash(clean))
	}

	if res, err := r.addPaths(ctx, wtDir, cleans); err != nil {
		return "", "", fmt.Errorf("git add frozenbase: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	// Индекс против HEAD, а не status: файл, который git считает изменённым из-за
	// атрибутов, в индекс не попал, и коммит был бы пустым (design §3).
	diffRes, err := r.git(ctx, wtDir, "diff", "--no-ext-diff", "--no-textconv", "--cached", "--name-only", "HEAD", "--")
	if err != nil {
		return "", "", fmt.Errorf("git diff frozenbase: %w", err)
	}
	if len(strings.TrimSpace(string(diffRes.Stdout))) == 0 {
		return baseSHA, baseSHA, nil
	}

	if res, err := r.git(ctx, wtDir, "-c", "user.name=openfibe", "-c", "user.email=openfibe@local", "commit", "-qm", "fibe: frozen tests "+taskID); err != nil {
		return "", "", fmt.Errorf("git commit frozenbase: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	shaRes, err := r.git(ctx, wtDir, "rev-parse", "HEAD")
	if err != nil {
		return "", "", fmt.Errorf("git rev-parse frozenbase: %w", err)
	}
	return baseSHA, strings.TrimSpace(string(shaRes.Stdout)), nil
}

// CommitFilesOptions — коммит набора файлов поверх Parent.
type CommitFilesOptions struct {
	TaskID  string
	Name    string            // суффикс временной рабочей копии .fibe/wt/<TaskID>-<Name>
	Parent  string            // коммит, поверх которого создаётся коммит
	Files   map[string][]byte // относительный путь (через «/») -> содержимое
	Message string            // сообщение коммита
}

// CommitFiles создаёт коммит с Files поверх Parent во временной рабочей копии,
// не меняя ветки, HEAD и рабочее дерево пользователя; возвращает SHA коммита
// и дифф Parent..SHA (git diff --binary). Путь, который после filepath.Clean
// абсолютен или выходит за корень («..»), — ошибка до любой записи.
func (r *Repo) CommitFiles(ctx context.Context, opts CommitFilesOptions) (sha, patch string, err error) {
	if opts.TaskID == "" || opts.Name == "" {
		return "", "", errors.New("TaskID and Name are required to commit files")
	}
	if len(opts.Files) == 0 {
		return "", "", errors.New("no files to commit")
	}
	// Валидация путей до любой записи: абсолютный путь и выход за корень отбрасываются.
	cleaned := make(map[string][]byte, len(opts.Files))
	rels := make([]string, 0, len(opts.Files))
	cleans := make([]string, 0, len(opts.Files))
	for rel, data := range opts.Files {
		clean := filepath.Clean(filepath.FromSlash(rel))
		if filepath.IsAbs(clean) || clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return "", "", fmt.Errorf("invalid file path %q: must be relative and inside the root", rel)
		}
		cleaned[rel] = data
		rels = append(rels, rel)
		cleans = append(cleans, filepath.ToSlash(clean))
	}
	sort.Strings(rels)
	sort.Strings(cleans)

	parentSHA, err := r.ResolveRef(ctx, opts.Parent)
	if err != nil {
		return "", "", err
	}

	wtDir := filepath.Join(r.Root, ".fibe", "wt", opts.TaskID+"-"+opts.Name)
	if err := r.excludeFibeDir(ctx); err != nil {
		return "", "", err
	}
	_ = os.RemoveAll(wtDir) // остаток прошлого прогона с тем же --id не мешает
	if err := os.MkdirAll(filepath.Dir(wtDir), 0o755); err != nil {
		return "", "", fmt.Errorf("create worktree directory: %w", err)
	}
	if res, err := r.addWorktree(ctx, wtDir, parentSHA); err != nil {
		return "", "", fmt.Errorf("create working copy %s: %w (%s)", opts.Name, err, strings.TrimSpace(string(res.Stderr)))
	}
	defer func() {
		r.removeWorktree(context.Background(), wtDir)
		_ = os.RemoveAll(wtDir)
	}()

	for _, rel := range rels {
		if err := writeInside(wtDir, filepath.Clean(filepath.FromSlash(rel)), cleaned[rel]); err != nil {
			return "", "", fmt.Errorf("write file %s: %w", rel, err)
		}
	}

	if res, err := r.addPaths(ctx, wtDir, cleans); err != nil {
		return "", "", fmt.Errorf("git add of files %s: %w (%s)", opts.Name, err, strings.TrimSpace(string(res.Stderr)))
	}
	if res, err := r.git(ctx, wtDir, "-c", "user.name=openfibe", "-c", "user.email=openfibe@local", "commit", "-qm", opts.Message); err != nil {
		return "", "", fmt.Errorf("git commit %s: %w (%s)", opts.Name, err, strings.TrimSpace(string(res.Stderr)))
	}
	shaRes, err := r.git(ctx, wtDir, "rev-parse", "HEAD")
	if err != nil {
		return "", "", fmt.Errorf("git rev-parse %s: %w", opts.Name, err)
	}
	sha = strings.TrimSpace(string(shaRes.Stdout))
	diffRes, err := r.git(ctx, r.Root, "diff", "--no-ext-diff", "--no-textconv", "--binary", parentSHA, sha)
	if err != nil {
		return "", "", fmt.Errorf("diff %s..%s: %w (%s)", parentSHA, sha, err, strings.TrimSpace(string(diffRes.Stderr)))
	}
	return sha, string(diffRes.Stdout), nil
}

// WorkspaceOptions задаёт параметры изолированной рабочей копии.
type WorkspaceOptions struct {
	TaskID           string
	Name             string
	BaseCommit       string
	IsolatedSnapshot bool // true: однокоммитный снимок дерева без будущей истории
	// WithDeps — копия будет исполнять код проекта (гейт, агент): в неё кладутся
	// зависимости Repo.PrepareDeps.
	WithDeps bool
}

// Workspace представляет изолированную директорию кандидата или шага.
type Workspace struct {
	repo             *Repo
	Path             string
	BaseCommit       string
	IsolatedSnapshot bool
	gitDir           string // служебный каталог git копии, запомненный при создании
	baseSHA          string // коммит, на котором копия создана; база диффа
}

// ErrWorkspaceLost — рабочая копия потеряна: каталог исчез или лишён git-метаданных
// (design workspace-boundaries §1). Команды git в такой копии не запускаются.
var ErrWorkspaceLost = errors.New("working copy is lost")

// ErrDiffFailed — отказ git при снятии диффа: копия цела, контекст не отменён,
// но команда снятия диффа отказала и после восстановления индекса
// (design candidate-diff-failure §1).
var ErrDiffFailed = errors.New("cannot take diff of working copy")

// healable — отказ git при снятии диффа лечится восстановлением индекса:
// контекст не отменён и копия не потеряна.
func healable(ctx context.Context, err error) bool {
	return ctx.Err() == nil && !errors.Is(err, ErrWorkspaceLost)
}

// diffCmdError оформляет ошибку команды снятия диффа (design diff-failure-edges §2):
// отказ «нелечимый» — текст как раньше; сбой базы объектов пользователя — тот же
// текст с причиной через %w, без ErrDiffFailed; если контекст отменён уже во
// время проверки базы, прежний текст без причины; иначе отказ кандидата —
// с ErrDiffFailed. Все цепочки видны errors.Is.
func (w *Workspace) diffCmdError(ctx context.Context, action string, res proc.Result, err error) error {
	stderr := strings.TrimSpace(string(res.Stderr))
	if !healable(ctx, err) {
		return fmt.Errorf("%s: %w (%s)", action, err, stderr)
	}
	if objErr := w.userObjectsError(ctx, stderr); objErr != nil {
		if ctx.Err() != nil {
			// Контекст отменён в проверке базы: причина про объекты ложна.
			return fmt.Errorf("%s: %w (%s)", action, err, stderr)
		}
		return fmt.Errorf("%s: %w (%s); repository cannot store git objects: %w", action, err, stderr, objErr)
	}
	return fmt.Errorf("%w: %s: %w (%s)", ErrDiffFailed, action, err, stderr)
}

// userObjectsError возвращает ошибку, если репозиторий пользователя не может
// писать объекты (design diff-failure-edges §2): отказала пробная запись или
// строка stderr называет путь базы вне objects/pack/. Иначе nil. Путь базы —
// из --git-common-dir: git в ошибках называет путь через ссылку, а не по ней.
// Жалоба на файл в objects/pack/ сбоем не считается: в pack/tmp_… git пишет
// большие файлы, и отказ там настоящий. Проба идёт через Run в корне
// пользователя: база объектов снимка может быть закрыта кандидатом.
// Вход каждый раз новый: готовый объект git не переписывает.
func (w *Workspace) userObjectsError(ctx context.Context, stderr string) error {
	res, err := Run(ctx, w.repo.Root, nil, nil, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return fmt.Errorf("resolve objects directory: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	objects := strings.TrimSuffix(string(res.Stdout), "\n") + "/objects"
	input := fmt.Sprintf("%s %d", w.gitDir, time.Now().UnixNano())
	trRes, trErr := Run(ctx, w.repo.Root, nil, []byte(input), "hash-object", "-w", "--stdin")
	if trErr != nil {
		return fmt.Errorf("write trial object: %w (%s)", trErr, strings.TrimSpace(string(trRes.Stderr)))
	}
	// Построчно: в одном ответе git бывают и жалоба на pack/, и настоящий отказ.
	pack := objects + "/pack/"
	for _, line := range strings.Split(stderr, "\n") {
		if !strings.Contains(line, objects) {
			continue
		}
		if strings.Contains(line, pack+"tmp_") || !strings.Contains(line, pack) {
			return fmt.Errorf("git refused to write to %s", objects)
		}
	}
	return nil
}

// DiffInfo содержит дифф и статистику изменений кандидата относительно базы.
type DiffInfo struct {
	Patch       string
	DiffLines   int
	SourceFiles []string
}

// CreateWorkspace создаёт изолированный каталог (worktree либо однокоммитный снимок).
func (r *Repo) CreateWorkspace(ctx context.Context, opts WorkspaceOptions) (*Workspace, error) {
	if opts.TaskID == "" || opts.Name == "" {
		return nil, errors.New("TaskID and Name are required to create a working copy")
	}
	baseSHA, err := r.ResolveRef(ctx, opts.BaseCommit)
	if err != nil {
		return nil, err
	}

	wsPath := filepath.Join(r.Root, ".fibe", "wt", opts.TaskID+"-"+opts.Name)
	if err := r.excludeFibeDir(ctx); err != nil {
		return nil, err
	}
	_ = os.RemoveAll(wsPath)
	if err := os.MkdirAll(filepath.Dir(wsPath), 0o755); err != nil {
		return nil, fmt.Errorf("create directory .fibe/wt: %w", err)
	}

	ws := &Workspace{
		repo:             r,
		Path:             wsPath,
		BaseCommit:       baseSHA,
		IsolatedSnapshot: opts.IsolatedSnapshot,
	}

	if opts.IsolatedSnapshot {
		if err := r.createIsolatedSnapshot(ctx, wsPath, baseSHA); err != nil {
			_ = os.RemoveAll(wsPath)
			return nil, err
		}
	} else if res, err := r.addWorktree(ctx, wsPath, baseSHA); err != nil {
		return nil, fmt.Errorf("git worktree add: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}

	// Служебный каталог git запоминается при создании (design workspace-boundaries §1):
	// команды копии идут через GIT_DIR и не зависят от .git внутри копии.
	res, err := r.git(ctx, wsPath, "rev-parse", "--absolute-git-dir")
	if err != nil {
		_ = ws.Cleanup(context.WithoutCancel(ctx))
		return nil, fmt.Errorf("resolve git directory of working copy: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	ws.gitDir = strings.TrimSpace(string(res.Stdout))

	// Коммит, на котором копия создана, запоминается вместе с gitDir: дифф
	// снимается от него, и закоммиченное кандидатом не теряется.
	res, err = r.git(ctx, wsPath, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		_ = ws.Cleanup(context.WithoutCancel(ctx))
		return nil, fmt.Errorf("resolve base commit of working copy: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	ws.baseSHA = strings.TrimSpace(string(res.Stdout))
	if opts.WithDeps && r.PrepareDeps != nil {
		if err := r.PrepareDeps(ctx, wsPath); err != nil {
			_ = ws.Cleanup(context.WithoutCancel(ctx))
			return nil, fmt.Errorf("put dependencies into working copy: %w", err)
		}
	}
	return ws, nil
}

// check проверяет, что каталог копии и её служебный каталог git на месте:
// Lstat, потому что символическая ссылка каталогом не считается (design
// workspace-boundaries §1). Нарушено — ошибка ErrWorkspaceLost.
func (w *Workspace) check() error {
	if fi, err := os.Lstat(w.Path); err != nil || !fi.IsDir() {
		return fmt.Errorf("%w: %s", ErrWorkspaceLost, w.Path)
	}
	if fi, err := os.Lstat(w.gitDir); err != nil || !fi.IsDir() {
		return fmt.Errorf("%w: %s", ErrWorkspaceLost, w.gitDir)
	}
	if _, err := os.Lstat(filepath.Join(w.gitDir, "HEAD")); err != nil {
		return fmt.Errorf("%w: %s", ErrWorkspaceLost, w.gitDir)
	}
	return nil
}

// git запускает git в каталоге копии через gitEnv без дополнений.
func (w *Workspace) git(ctx context.Context, args ...string) (proc.Result, error) {
	return w.gitEnv(ctx, nil, args...)
}

// gitEnv запускает git в каталоге копии через запомненный служебный каталог:
// каталог копии или его git-метаданные потеряны — ошибка ErrWorkspaceLost
// до запуска git (design workspace-boundaries §1). Окружение процесса
// дополняется GIT_DIR и GIT_WORK_TREE, затем переменными extra: git не
// поднимается в репозиторий пользователя даже при подменённой записи .git
// внутри копии. После отказа команды копия проверяется ещё раз: регистрацию
// мог убрать prune соседа.
func (w *Workspace) gitEnv(ctx context.Context, extra []string, args ...string) (proc.Result, error) {
	return w.gitEnvStdin(ctx, nil, extra, args...)
}

// gitEnvStdin — gitEnv с stdin для команды.
func (w *Workspace) gitEnvStdin(ctx context.Context, stdin []byte, extra []string, args ...string) (proc.Result, error) {
	if err := w.check(); err != nil {
		return proc.Result{}, err
	}
	workTree := w.Path
	if abs, aErr := filepath.Abs(w.Path); aErr == nil {
		workTree = abs
	}
	env := append(os.Environ(), "GIT_DIR="+w.gitDir, "GIT_WORK_TREE="+workTree)
	env = append(env, extra...)
	res, err := Run(ctx, w.Path, env, stdin, args...)
	if err != nil && ctx.Err() == nil {
		if checkErr := w.check(); checkErr != nil {
			return res, checkErr
		}
	}
	return res, err
}

// ApplyPatch накладывает патч на файлы и индекс копии (design exact-candidate-tree §4):
// две команды apply, а не apply --index — тот отказывает, если файл на диске
// отличается от индекса из-за атрибутов.
func (w *Workspace) ApplyPatch(ctx context.Context, patch string) error {
	if res, err := w.gitEnvStdin(ctx, []byte(patch), nil, "apply", "--whitespace=nowarn"); err != nil {
		return fmt.Errorf("git apply of patch: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	if res, err := w.gitEnvStdin(ctx, []byte(patch), nil, "apply", "--cached", "--whitespace=nowarn"); err != nil {
		return fmt.Errorf("git apply --cached of patch: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	return nil
}

// TaskSnapshot создаёт в dstDir однокоммитный снимок задачи бенча без истории:
// дерево baseRef исходного репозитория, поверх которого записаны файлы
// overlayPaths из коммита overlayRef (git cat-file blob). Каталог dstDir не
// существует или пуст, иначе ошибка; абсолютные пути и пути с компонентом «..»
// в overlayPaths отвергаются до любой записи. Исходный репозиторий только читается.
// Возвращает SHA единственного коммита снимка.
func (r *Repo) TaskSnapshot(ctx context.Context, dstDir, baseRef, overlayRef string, overlayPaths []string) (string, error) {
	if dstDir == "" {
		return "", errors.New("snapshot directory is not set")
	}
	for _, p := range overlayPaths {
		if filepath.IsAbs(p) || strings.HasPrefix(p, "/") {
			return "", fmt.Errorf("invalid overlay path %q: must be relative", p)
		}
		for _, comp := range strings.Split(filepath.ToSlash(p), "/") {
			if comp == ".." {
				return "", fmt.Errorf("invalid overlay path %q: must not leave the root", p)
			}
		}
	}
	if fi, err := os.Stat(dstDir); err == nil {
		if !fi.IsDir() {
			return "", fmt.Errorf("snapshot directory %s is not a directory", dstDir)
		}
		entries, err := os.ReadDir(dstDir)
		if err != nil {
			return "", fmt.Errorf("read snapshot directory %s: %w", dstDir, err)
		}
		if len(entries) > 0 {
			return "", fmt.Errorf("snapshot directory %s is not empty", dstDir)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("check snapshot directory %s: %w", dstDir, err)
	}
	if err := r.snapshotTree(ctx, dstDir, baseRef); err != nil {
		return "", err
	}
	cleans := make([]string, 0, len(overlayPaths))
	for _, p := range overlayPaths {
		blobRes, err := r.git(ctx, r.Root, "cat-file", "blob", overlayRef+":"+p)
		if err != nil {
			return "", fmt.Errorf("file %s is missing in %s: %w (%s)", p, overlayRef, err, strings.TrimSpace(string(blobRes.Stderr)))
		}
		clean := filepath.ToSlash(filepath.Clean(p))
		if err := writeInside(dstDir, filepath.FromSlash(clean), blobRes.Stdout); err != nil {
			return "", fmt.Errorf("write overlay %s: %w", p, err)
		}
		cleans = append(cleans, clean)
	}
	if len(cleans) > 0 {
		if res, err := r.addPaths(ctx, dstDir, cleans); err != nil {
			return "", fmt.Errorf("git add of task snapshot: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
		}
	}
	if res, err := r.git(ctx, dstDir, "-c", "user.name=openfibe", "-c", "user.email=openfibe@local", "commit", "-qm", "base"); err != nil {
		return "", fmt.Errorf("git commit of task snapshot: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	shaRes, err := r.git(ctx, dstDir, "rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("git rev-parse of task snapshot: %w", err)
	}
	return strings.TrimSpace(string(shaRes.Stdout)), nil
}

func (r *Repo) createIsolatedSnapshot(ctx context.Context, dstDir, commitSHA string) error {
	if err := r.snapshotTree(ctx, dstDir, commitSHA); err != nil {
		return err
	}
	if res, err := r.git(ctx, dstDir, "-c", "user.name=openfibe", "-c", "user.email=openfibe@local", "commit", "-qm", "base"); err != nil {
		return fmt.Errorf("git commit of snapshot: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	return nil
}

// snapshotTree готовит в dstDir репозиторий без коммитов: дерево ref из репозитория
// пользователя его объекты, индекс и файлы (design exact-candidate-tree §1).
// Истории в снимке нет; исходный репозиторий только читается. dst приводится
// к абсолютному пути: его индекса и рабочего дерева требует checkout-index.
func (r *Repo) snapshotTree(ctx context.Context, dstDir, ref string) error {
	dst, err := filepath.Abs(dstDir)
	if err != nil {
		return fmt.Errorf("resolve snapshot directory %s: %w", dstDir, err)
	}
	// 1. Дерево ref и формат объектов — в репозитории пользователя.
	treeRes, err := r.git(ctx, r.Root, "rev-parse", "--verify", ref+"^{tree}")
	if err != nil {
		return fmt.Errorf("git rev-parse tree of %s: %w (%s)", ref, err, strings.TrimSpace(string(treeRes.Stderr)))
	}
	tree := strings.TrimSpace(string(treeRes.Stdout))
	fmtRes, err := r.git(ctx, r.Root, "rev-parse", "--show-object-format")
	if err != nil {
		return fmt.Errorf("git rev-parse object format: %w (%s)", err, strings.TrimSpace(string(fmtRes.Stderr)))
	}
	// 2. Пустой репозиторий того же формата в каталоге снимка.
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return fmt.Errorf("create snapshot directory: %w", err)
	}
	format := strings.TrimSpace(string(fmtRes.Stdout))
	if res, err := r.git(ctx, dst, "init", "-q", "--object-format="+format); err != nil {
		return fmt.Errorf("git init of snapshot: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	// 3. core.autocrlf пользователя — в настройки снимка. Код выхода 1 — настройка
	// не задана, это не ошибка; отменённый контекст и любой другой отказ — ошибка.
	crlfRes, crlfErr := r.git(ctx, r.Root, "config", "--get", "core.autocrlf")
	if crlfErr != nil {
		if crlfRes.ExitCode == 1 && ctx.Err() == nil {
			crlfErr = nil
		}
		if crlfErr != nil {
			return fmt.Errorf("read core.autocrlf: %w (%s)", crlfErr, strings.TrimSpace(string(crlfRes.Stderr)))
		}
	} else if value := strings.TrimSuffix(string(crlfRes.Stdout), "\n"); value != "" {
		if res, err := r.git(ctx, dst, "config", "core.autocrlf", value); err != nil {
			return fmt.Errorf("set core.autocrlf of snapshot: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
		}
	}
	// 4. База объектов снимка: только объекты дерева, без истории. На входе дерево,
	// а не коммит: с коммитом в снимок попала бы история.
	packRes, err := Run(ctx, r.Root, nil, []byte(tree+"\n"), "pack-objects", "--revs", "--stdout", "-q")
	if err != nil {
		return fmt.Errorf("git pack-objects of %s: %w (%s)", tree, err, strings.TrimSpace(string(packRes.Stderr)))
	}
	if res, err := Run(ctx, dst, nil, packRes.Stdout, "index-pack", "--stdin"); err != nil {
		return fmt.Errorf("git index-pack of snapshot: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	// 5. Индекс снимка — дерево базового коммита как есть.
	if res, err := r.git(ctx, dst, "read-tree", tree); err != nil {
		return fmt.Errorf("git read-tree of snapshot: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	// 6. Файлы раскладывает репозиторий пользователя: фильтры и их служебный
	// каталог — пользователя, рабочий каталог — снимок. -f — для имён,
	// различающихся только регистром.
	env := append(os.Environ(),
		"GIT_INDEX_FILE="+filepath.Join(dst, ".git", "index"),
		"GIT_WORK_TREE="+dst)
	if res, err := Run(ctx, r.Root, env, nil, "checkout-index", "-a", "-f"); err != nil {
		return fmt.Errorf("git checkout-index of snapshot: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	// 7. В индекс снимка добавляются только файлы, которые изменёнными считает
	// снимок, но не репозиторий пользователя: их фильтр или атрибут снимок не
	// знает, иначе они стали бы правкой каждого кандидата. core.splitIndex=false —
	// иначе git положил бы общую часть индекса снимка в .git пользователя.
	// Первая команда получает копию индекса снимка <dst>/.git/index.user: она
	// записала бы в индекс снимка время файла, а вторая команда и add -u этому
	// времени верили бы и содержимое не читали.
	userIndexPath := filepath.Join(dst, ".git", "index.user")
	idx, err := os.ReadFile(filepath.Join(dst, ".git", "index"))
	if err != nil {
		return fmt.Errorf("read snapshot index: %w", err)
	}
	if err := os.WriteFile(userIndexPath, idx, 0o600); err != nil {
		return fmt.Errorf("write copy of snapshot index: %w", err)
	}
	defer os.Remove(userIndexPath)
	envUser := make([]string, 0, len(env)+1)
	for _, e := range env {
		if !strings.HasPrefix(e, "GIT_INDEX_FILE=") {
			envUser = append(envUser, e)
		}
	}
	envUser = append(envUser, "GIT_INDEX_FILE="+userIndexPath)
	diffArgs := []string{"-c", "diff.autoRefreshIndex=true", "diff", "--no-ext-diff", "--no-textconv", "--ignore-submodules=all", "--name-only", "-z", "--"}
	userRes, err := Run(ctx, r.Root, envUser, nil, append([]string{"-c", "core.splitIndex=false"}, diffArgs...)...)
	if err != nil {
		return fmt.Errorf("git diff of snapshot in user repository: %w (%s)", err, strings.TrimSpace(string(userRes.Stderr)))
	}
	snapRes, err := r.git(ctx, dst, diffArgs...)
	if err != nil {
		return fmt.Errorf("git diff of snapshot: %w (%s)", err, strings.TrimSpace(string(snapRes.Stderr)))
	}
	// Разность: пути, что изменёнными считает только снимок.
	userSet := make(map[string]struct{})
	for _, p := range strings.Split(string(userRes.Stdout), "\x00") {
		if p != "" {
			userSet[p] = struct{}{}
		}
	}
	var only []string
	for _, p := range strings.Split(string(snapRes.Stdout), "\x00") {
		if p == "" {
			continue
		}
		if _, ok := userSet[p]; !ok {
			only = append(only, p)
		}
	}
	if len(only) == 0 {
		return nil
	}
	res, err := r.gitWithStdin(ctx, dst, []byte(strings.Join(only, "\x00")), "--literal-pathspecs", "add", "-u", "--pathspec-from-file=-", "--pathspec-file-nul")
	if err != nil {
		return fmt.Errorf("git add of snapshot: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	return nil
}

// stageAll выполняет git add -A в копии и при отказе лечит индекс
// (design diff-failure-edges §1): убирает index.lock и повторяет; снова отказ —
// перестраивает индекс (rebuildIndex). Индекс исчез или на его месте не обычный
// файл — перестройка сразу, до первой команды. Возвращает последнюю ошибку:
// index.lock мог заслонить настоящую причину.
func (w *Workspace) stageAll(ctx context.Context) error {
	const action = "git add in working copy"
	// git пишет индекс сквозь ссылку и каталог: не обычный файл — сразу
	// перестройка. Индекс исчез — тоже: add -A построил бы его с нуля и убрал
	// в патч отслеживаемый файл под .gitignore. Прочие ошибки Lstat — обычный
	// путь: потерю копии распознает w.check в rebuildIndex.
	if fi, lErr := os.Lstat(filepath.Join(w.gitDir, "index")); (lErr == nil && !fi.Mode().IsRegular()) || errors.Is(lErr, os.ErrNotExist) {
		return w.rebuildIndex(ctx)
	}
	res, err := w.git(ctx, "add", "-A")
	if err == nil {
		return nil
	}
	if !healable(ctx, err) {
		return w.diffCmdError(ctx, action, res, err)
	}
	// RemoveAll ссылку не раскрывает; gitDir уже проверен на каталог в w.check.
	_ = os.RemoveAll(filepath.Join(w.gitDir, "index.lock"))
	res, err = w.git(ctx, "add", "-A")
	if err == nil {
		return nil
	}
	if !healable(ctx, err) {
		return w.diffCmdError(ctx, action, res, err)
	}
	return w.rebuildIndex(ctx)
}

// rebuildIndex строит индекс из базового коммита копии (design diff-git-edges §2):
// w.check(), затем RemoveAll для index.lock и index, read-tree baseSHA, add -A.
// Отказ любого шага — последняя ошибка, следующий шаг не запускается.
func (w *Workspace) rebuildIndex(ctx context.Context) error {
	// До первой команды git копия ещё не проверялась: служебный каталог,
	// подменённый ссылкой, увёл бы удаление за пределы копии.
	if err := w.check(); err != nil {
		return err
	}
	for _, name := range []string{"index.lock", "index"} {
		if rmErr := os.RemoveAll(filepath.Join(w.gitDir, name)); rmErr != nil {
			return w.diffCmdError(ctx, "remove index of working copy", proc.Result{}, rmErr)
		}
	}
	// Индекс строится из базового коммита, а не пустой: иначе add -A
	// пропустил бы отслеживаемый файл под .gitignore.
	rtRes, rtErr := w.git(ctx, "read-tree", w.baseSHA)
	if rtErr != nil {
		// add -A после отказа read-tree не запускается: индекса уже нет,
		// и патч убрал бы отслеживаемые файлы под .gitignore.
		return w.diffCmdError(ctx, "git read-tree in working copy", rtRes, rtErr)
	}
	res, err := w.git(ctx, "add", "-A")
	if err != nil {
		return w.diffCmdError(ctx, "git add in working copy", res, err)
	}
	return nil
}

// restoreUntouched убирает из дерева снимка файлы, которых кандидат не трогал
// (design exact-candidate-tree §1, «Нетронутый файл»): add -A перечитал файл,
// закоммиченный до появления фильтра или text, и записал его иначе, чем в базе.
// Файл, байты которого на диске без фильтров дают блоб базы, возвращается в
// индекс блобом базы с режимом кандидата — смена прав не пропадает. Возвращает
// дерево снимка: прежнее, если таких путей нет.
func (w *Workspace) restoreUntouched(ctx context.Context, tree string) (string, error) {
	res, err := w.git(ctx, "diff", "--raw", "-z", "--no-abbrev", "--no-renames", "--diff-filter=M", "--ignore-submodules=all", w.baseSHA, tree, "--")
	if err != nil {
		return "", w.diffCmdError(ctx, "git diff --raw of isolated snapshot", res, err)
	}
	// С --raw -z после поля «:режим режим блоб блоб M» идёт отдельным полем путь:
	// табуляция в имени файла путь не рвёт.
	fields := strings.Split(string(res.Stdout), "\x00")
	var untouched [][3]string // режим кандидата, блоб базы, путь
	for i := 0; i+1 < len(fields); i += 2 {
		if !strings.HasPrefix(fields[i], ":") {
			continue
		}
		f := strings.Fields(fields[i][1:])
		if len(f) < 5 || f[2] == f[3] || !regularMode(f[0]) || !regularMode(f[1]) {
			continue
		}
		full := filepath.Join(w.Path, filepath.FromSlash(fields[i+1]))
		fi, lErr := os.Lstat(full)
		if lErr != nil || !fi.Mode().IsRegular() {
			continue
		}
		data, rErr := os.ReadFile(full)
		if rErr != nil {
			continue
		}
		if blobID(data, len(f[2])) == f[2] {
			untouched = append(untouched, [3]string{f[1], f[2], fields[i+1]})
		}
	}
	if len(untouched) == 0 {
		return tree, nil
	}
	var sb strings.Builder
	for _, e := range untouched {
		sb.WriteString(e[0] + " " + e[1] + "\t" + e[2] + "\x00")
	}
	if res, err := w.gitEnvStdin(ctx, []byte(sb.String()), nil, "update-index", "-z", "--index-info"); err != nil {
		return "", w.diffCmdError(ctx, "git update-index in working copy", res, err)
	}
	treeRes, err := w.git(ctx, "write-tree")
	if err != nil {
		return "", w.diffCmdError(ctx, "git write-tree of isolated snapshot", treeRes, err)
	}
	return strings.TrimSpace(string(treeRes.Stdout)), nil
}

// regularMode — обычный файл: файл или исполняемый файл.
func regularMode(m string) bool { return m == "100644" || m == "100755" }

// blobID имя блоба из байтов без фильтров: «blob <длина>\0» и содержимое;
// SHA-1 или SHA-256 — по длине имени блоба базы.
func blobID(data []byte, idLen int) string {
	var h hash.Hash = sha1.New()
	if idLen == 2*sha256.Size {
		h = sha256.New()
	}
	h.Write([]byte("blob " + strconv.Itoa(len(data)) + "\x00"))
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

// filteredPath — путь диффа и имя фильтра, назначенного ему.
type filteredPath struct {
	path   string
	filter string
}

// FilteredFileError — отказ кандидата: путь диффа носит имя действующего
// фильтра git, и изолированный снимок такой файл верно записать не может
// (design untrusted-repo-edges §4).
type FilteredFileError struct {
	Path   string
	Filter string
}

func (e *FilteredFileError) Error() string {
	return fmt.Sprintf("%s uses git filter %q, which is not supported in an isolated snapshot", e.Path, e.Filter)
}

// filteredPaths пары «путь, имя фильтра» для путей (список с нулевыми байтами)
// под действующим фильтром (design exact-candidate-tree §1): два вызова git на
// весь список — config о действующих фильтрах и check-attr о путях. run
// запускает git там, где скажет вызывающий. Код выхода 1 config при живом
// контексте — фильтров нет, ответ пуст. При отказе команды возвращается и её
// результат: текст ошибки оформляет вызывающий.
func filteredPaths(ctx context.Context, run func(stdin []byte, args ...string) (proc.Result, error), paths []byte) ([]filteredPath, proc.Result, error) {
	// Действующие фильтры — ключи filter.<имя>.clean и filter.<имя>.process.
	// Имя — до последней точки (в именах бывают точки), регистр сохраняется.
	cfgRes, err := run(nil, "config", "-z", "--name-only", "--get-regexp", `^filter\..*\.(clean|process)$`)
	if err != nil {
		if cfgRes.ExitCode == 1 && ctx.Err() == nil {
			return nil, cfgRes, nil
		}
		return nil, cfgRes, err
	}
	active := make(map[string]struct{})
	for _, key := range strings.Split(string(cfgRes.Stdout), "\x00") {
		name, ok := strings.CutPrefix(key, "filter.")
		if !ok {
			continue
		}
		if i := strings.LastIndex(name, "."); i > 0 {
			active[name[:i]] = struct{}{}
		}
	}
	if len(active) == 0 {
		return nil, cfgRes, nil
	}
	// Имена фильтров путей: вывод -z — тройки «путь, filter, имя»; остаются
	// те, чьё имя есть среди действующих.
	attrRes, err := run(paths, "check-attr", "--cached", "-z", "--stdin", "filter")
	if err != nil {
		return nil, attrRes, err
	}
	var out []filteredPath
	fields := strings.Split(string(attrRes.Stdout), "\x00")
	for i := 0; i+2 < len(fields); i += 3 {
		if _, ok := active[fields[i+2]]; ok {
			out = append(out, filteredPath{path: fields[i], filter: fields[i+2]})
		}
	}
	return out, attrRes, nil
}

// checkFilters отказывает ErrDiffFailed, если путь диффа изолированного снимка
// носит имя действующего фильтра (design exact-candidate-tree §1, «Файл под
// фильтром»): снимок такой файл верно записать не может — в патч попал бы
// открытый текст или указатель на удалённое содержимое. Действующий фильтр —
// фильтр с командой clean или process; имя без таких команд — не фильтр,
// отказа нет. Пути диффа смотрятся тремя взглядами: репозиторий пользователя
// с деревом кандидата; репозиторий пользователя с деревом базы — кандидат
// мог снять правило; сам снимок с деревом кандидата — у пользователя фильтр
// может быть выключен в .git/info/attributes. Отказ самих команд — diffCmdError.
func (w *Workspace) checkFilters(ctx context.Context, tree, tmpDir string) error {
	// Все три пути окружения пользователя абсолютные: с относительными git при
	// запуске из подкаталога не прочитает .gitattributes кандидата и считал бы
	// пути от каталога запуска.
	attrsIdx, err := filepath.Abs(filepath.Join(tmpDir, "attrs"))
	if err != nil {
		return fmt.Errorf("resolve attrs index path: %w", err)
	}
	objectsDir, err := filepath.Abs(filepath.Join(w.gitDir, "objects"))
	if err != nil {
		return fmt.Errorf("resolve objects directory: %w", err)
	}
	workTree, err := filepath.Abs(w.Path)
	if err != nil {
		return fmt.Errorf("resolve working tree path: %w", err)
	}
	userEnv := make([]string, 0, len(os.Environ())+3)
	userEnv = append(userEnv, os.Environ()...)
	userEnv = append(userEnv,
		"GIT_INDEX_FILE="+attrsIdx,
		"GIT_OBJECT_DIRECTORY="+objectsDir,
		"GIT_WORK_TREE="+workTree)
	// 1. Пути диффа: удалённые файлы (--diff-filter=d) отказа не дают. Вывод -z
	// подаётся на вход check-attr без изменений.
	diffRes, err := w.git(ctx, "diff", "--name-only", "-z", "--no-renames", "--diff-filter=d", "--ignore-submodules=all", w.baseSHA, tree, "--")
	if err != nil {
		return w.diffCmdError(ctx, "git diff --name-only of isolated snapshot", diffRes, err)
	}
	paths := 0
	for _, p := range strings.Split(string(diffRes.Stdout), "\x00") {
		if p != "" {
			paths++
		}
	}
	if paths == 0 {
		return nil
	}
	// 2. Три взгляда на эти пути. Команды пользователя идут в его репозиторий:
	// иначе git не прочитает .gitattributes кандидата; команды снимка — со
	// своим служебным каталогом и настройками.
	userRun := func(stdin []byte, args ...string) (proc.Result, error) {
		return Run(ctx, w.repo.Root, userEnv, stdin, args...)
	}
	snapRun := func(stdin []byte, args ...string) (proc.Result, error) {
		return w.gitEnvStdin(ctx, stdin, []string{"GIT_INDEX_FILE=" + attrsIdx}, args...)
	}
	views := []struct {
		tree  string
		run   func([]byte, ...string) (proc.Result, error)
		where string
	}{
		{tree, userRun, "git filter check in user repository"},
		{w.baseSHA, userRun, "git filter check in user repository"},
		{tree, snapRun, "git filter check in isolated snapshot"},
		// Четвёртый взгляд: снимок с деревом базы — правила атрибутом из коммита
		// базы (design untrusted-repo-edges §3).
		{w.baseSHA, snapRun, "git filter check in isolated snapshot"},
	}
	for _, v := range views {
		// Перед каждым взглядом индекс атрибутов строится в снимке из нужного
		// дерева. core.splitIndex=false — иначе git положил бы общую часть
		// индекса в служебный каталог снимка, и репозиторий пользователя её
		// не нашёл бы.
		if res, err := w.gitEnv(ctx, []string{"GIT_INDEX_FILE=" + attrsIdx}, "-c", "core.splitIndex=false", "read-tree", v.tree); err != nil {
			return w.diffCmdError(ctx, "git read-tree attrs index of isolated snapshot", res, err)
		}
		found, res, err := filteredPaths(ctx, v.run, diffRes.Stdout)
		if err != nil {
			return w.diffCmdError(ctx, v.where, res, err)
		}
		// 3. Путь под действующим фильтром — отказ с путём и именем.
		for _, fp := range found {
			return fmt.Errorf("%w: %w", ErrDiffFailed, &FilteredFileError{Path: fp.path, Filter: fp.filter})
		}
	}
	return nil
}

// Diff индексирует все изменения в рабочей копии и возвращает патч, число изменённых
// строк в исходниках (без *_test.go и testdata/) и список затронутых исходных файлов.
// Патч снимается относительно коммита, на котором копия создана (baseSHA): правка,
// закоммиченная кандидатом в копии, не теряется.
func (w *Workspace) Diff(ctx context.Context) (DiffInfo, error) {
	// У снимка служебный каталог git внутри копии: код кандидата мог создать
	// там чужой репозиторий без базового коммита (design workspace-boundaries §1).
	if w.IsolatedSnapshot {
		if res, err := w.git(ctx, "cat-file", "-e", w.baseSHA+"^{commit}"); err != nil {
			if ctx.Err() != nil {
				return DiffInfo{}, fmt.Errorf("check working copy commit: %w", ctx.Err())
			}
			// Git не запускался — копия потеряна, текст без ответа git.
			if errors.Is(err, ErrWorkspaceLost) {
				return DiffInfo{}, err
			}
			return DiffInfo{}, fmt.Errorf("%w: %s: %w (%s)", ErrWorkspaceLost, w.gitDir, err, strings.TrimSpace(string(res.Stderr)))
		}
	}
	if err := w.stageAll(ctx); err != nil {
		return DiffInfo{}, err
	}
	// Индекс записываем деревом: --cached ради скорости читает файл с диска, а не
	// из индекса, и eol/filter кандидата видит по старым атрибутам (design
	// diff-base-attributes «Почему не --cached»).
	treeRes, err := w.git(ctx, "write-tree")
	if err != nil {
		return DiffInfo{}, w.diffCmdError(ctx, "git write-tree in working copy", treeRes, err)
	}
	tree := strings.TrimSpace(string(treeRes.Stdout))
	// add -A снял дифф и с файлов, которых кандидат не трогал: закоммиченный
	// до появления фильтра или text файл записался бы иначе, чем в базе, и
	// попал бы в дифф каждого кандидата (design exact-candidate-tree §1,
	// «Нетронутый файл»). Дальше Diff работает с деревом из ответа.
	if w.IsolatedSnapshot {
		tree, err = w.restoreUntouched(ctx, tree)
		if err != nil {
			return DiffInfo{}, err
		}
	}
	// Временный каталог с пустым индексом (design diff-git-edges §1): git diff
	// не читает содержимое вложенного репозитория с диска. Не служебный каталог
	// копии: у снимка он доступен кандидату. Файл индекса не создаётся.
	tmpDir, err := os.MkdirTemp("", "fibe-diff-")
	if err != nil {
		return DiffInfo{}, fmt.Errorf("create temp directory for diff index: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	// Файл под действующим фильтром пользователя снимок верно записать не может:
	// в патч попал бы открытый текст или указатель на удалённое содержимое
	// (design exact-candidate-tree §1, «Файл под фильтром»).
	if w.IsolatedSnapshot {
		if err := w.checkFilters(ctx, tree, tmpDir); err != nil {
			return DiffInfo{}, err
		}
	}
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(tmpDir, "index")}
	// --binary: без него патч двоичного файла неприменим, а атрибут -diff лишает
	// текстовый дифф файл из go.sum. attr.tree: атрибуты патча берутся из базового
	// коммита копии — .gitattributes кандидата не прячет код (design diff-base-attributes).
	// Флаги подмодулей (design exact-candidate-tree §5): вид ссылки короткий,
	// настройки пользователя и ignore в .gitmodules подмодуль не скрывают.
	// Хвостовой «--» не даёт имени файла быть принятым за ревизию.
	diffRes, err := w.gitEnv(ctx, env, "-c", "attr.tree="+w.baseSHA, "diff", "--no-ext-diff", "--no-textconv", "--binary", "--submodule=short", "--ignore-submodules=none", w.baseSHA, tree, "--")
	if err != nil {
		return DiffInfo{}, w.diffCmdError(ctx, "git diff in working copy", diffRes, err)
	}
	numRes, err := w.gitEnv(ctx, env, "-c", "attr.tree="+w.baseSHA, "diff", "--no-ext-diff", "--no-textconv", "--numstat", "--ignore-submodules=none", w.baseSHA, tree, "--")
	if err != nil {
		return DiffInfo{}, w.diffCmdError(ctx, "git diff --numstat", numRes, err)
	}

	var lines int
	var srcs []string
	for _, line := range strings.Split(strings.TrimSpace(string(numRes.Stdout)), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 3 {
			continue
		}
		path := fields[2]
		if w.repo.isTest(path) {
			continue
		}
		srcs = append(srcs, path)
		add, _ := strconv.Atoi(fields[0])
		del, _ := strconv.Atoi(fields[1])
		lines += add + del
	}
	sort.Strings(srcs)
	return DiffInfo{
		Patch:       string(diffRes.Stdout),
		DiffLines:   lines,
		SourceFiles: srcs,
	}, nil
}

// WorkspaceChanges — пути (через «/», каждый список отсортирован), изменённые
// в рабочей копии относительно коммита.
type WorkspaceChanges struct {
	Added    []string // нет в коммите, есть в рабочей копии (включая неотслеживаемые)
	Modified []string // есть в коммите, содержимое отличается
	Deleted  []string // есть в коммите, нет в рабочей копии
}

// ChangesSince сравнивает текущее состояние рабочей копии с коммитом base
// (а не с HEAD копии): файлы, закоммиченные агентом в рабочей копии,
// остаются в Added. Переименование файла базы (с --no-renames) — это Deleted
// старого пути и Added нового. Файлы под .gitignore в перечень не попадают.
// Для снимка без git (IsolatedSnapshot) возвращается ошибка.
func (w *Workspace) ChangesSince(ctx context.Context, base string) (WorkspaceChanges, error) {
	if w.IsolatedSnapshot {
		return WorkspaceChanges{}, errors.New("ChangesSince is unavailable for an isolated snapshot: probes do not run in this mode")
	}
	if err := w.stageAll(ctx); err != nil {
		return WorkspaceChanges{}, err
	}
	// Флаг подмодуля (design exact-candidate-tree §5): настройки пользователя не скрывают сдвиг.
	// Хвостовой «--» не даёт имени файла в копии быть принятым за ревизию.
	diffRes, err := w.git(ctx, "diff", "--no-ext-diff", "--no-textconv", "--cached", "--name-status", "--no-renames", "--ignore-submodules=none", "-z", base, "--")
	if err != nil {
		return WorkspaceChanges{}, fmt.Errorf("list changes since %s: %w (%s)", base, err, strings.TrimSpace(string(diffRes.Stderr)))
	}

	return parseNameStatus(diffRes.Stdout)
}

// ErrNotRegularFile — путь в индексе рабочей копии не является обычным файлом:
// символическая ссылка (режим 120000), вложенный репозиторий (160000) либо
// путь вообще отсутствует в индексе.
var ErrNotRegularFile = errors.New("path in the index is not a regular file")

// ReadStaged возвращает содержимое пути из индекса рабочей копии, а не с диска:
// режим — из git ls-files --stage, содержимое — из git cat-file blob. Путь должен
// быть уже проиндексирован (ChangesSince выполняет git add -A). Путь не в индексе
// или не обычный файл — fmt.Errorf с ErrNotRegularFile внутри. Магия pathspec в
// пути отключена (:(literal)): пути агента читаются буквально. Подмена файла на
// диске после индексации не действует: ссылка не раскроется. Окно подмены сужено,
// но не закрыто — оно внутри git add -A (lstat, затем open), D-028.
// Для снимка без git (IsolatedSnapshot) возвращается ошибка,
// как у ChangesSince.
func (w *Workspace) ReadStaged(ctx context.Context, rel string) ([]byte, error) {
	if w.IsolatedSnapshot {
		return nil, errors.New("ReadStaged is unavailable for an isolated snapshot: files are read from the index")
	}
	lsRes, err := w.git(ctx, "ls-files", "--stage", "-z", "--", ":(literal)"+rel)
	if err != nil {
		return nil, fmt.Errorf("read %s from the index: %w (%s)", rel, err, strings.TrimSpace(string(lsRes.Stderr)))
	}
	// Запись формата «<mode> <sha> <stage>\t<path>\0»; путь не используется —
	// он тот, что запрошен. Пустой вывод — пути в индексе нет.
	entry := strings.SplitN(string(lsRes.Stdout), "\x00", 2)[0]
	fields := strings.Fields(entry)
	if len(fields) == 0 || (fields[0] != "100644" && fields[0] != "100755") {
		return nil, fmt.Errorf("%s: %w", rel, ErrNotRegularFile)
	}
	blobRes, err := w.git(ctx, "cat-file", "blob", fields[1])
	if err != nil {
		return nil, fmt.Errorf("read %s from the index: %w (%s)", rel, err, strings.TrimSpace(string(blobRes.Stderr)))
	}
	return blobRes.Stdout, nil
}

// ReadBaseFile читает blob из исходного коммита копии. Коммиты агента
// не меняют базу, цель символической ссылки на диске не читается.
func (w *Workspace) ReadBaseFile(ctx context.Context, rel string) ([]byte, error) {
	if w.IsolatedSnapshot || w.baseSHA == "" {
		return nil, errors.New("read base file: no working copy base")
	}
	res, err := w.git(ctx, "cat-file", "blob", w.baseSHA+":"+rel)
	if err != nil {
		return nil, fmt.Errorf("read base file %s: %w", rel, err)
	}
	return res.Stdout, nil
}

// parseNameStatus разбирает вывод git diff --cached --name-status --no-renames -z:
// записи «status\0path\0status\0path\0...» (с --no-renames — по одному пути на запись).
// Неизвестный статус — ошибка с названием статуса и пути, а не пропуск записи:
// иначе изменение файла пропадёт из перечня и не попадёт ни в зонды, ни в тесты.
func parseNameStatus(out []byte) (WorkspaceChanges, error) {
	var ch WorkspaceChanges
	fields := strings.Split(string(out), "\x00")
	for i := 0; i < len(fields); i++ {
		status := fields[i]
		if status == "" {
			// Пустое поле в конце вывода — норма. Непустое поле дальше —
			// пары «статус — путь» сдвинуты, вывод некорректен.
			for _, f := range fields[i+1:] {
				if f != "" {
					return WorkspaceChanges{}, errors.New("malformed output of git diff --name-status -z")
				}
			}
			continue
		}
		// Пустой путь после статуса — обрезанный вывод.
		if i+1 >= len(fields) || fields[i+1] == "" {
			return WorkspaceChanges{}, errors.New("malformed output of git diff --name-status -z")
		}
		path := fields[i+1]
		i++
		switch status[0] {
		case 'A':
			ch.Added = append(ch.Added, path)
		case 'M', 'T':
			ch.Modified = append(ch.Modified, path)
		case 'D':
			ch.Deleted = append(ch.Deleted, path)
		default:
			return WorkspaceChanges{}, fmt.Errorf("unknown status %q of change %s in git diff --name-status", status, path)
		}
	}
	sort.Strings(ch.Added)
	sort.Strings(ch.Modified)
	sort.Strings(ch.Deleted)
	return ch, nil
}

// isTest — путь тестового файла по правилу набора (IsTest), иначе правило Go.
func (r *Repo) isTest(p string) bool {
	if r != nil && r.IsTest != nil {
		return r.IsTest(filepath.ToSlash(p))
	}
	return isTestPath(p)
}

func isTestPath(p string) bool {
	slashed := filepath.ToSlash(p)
	return strings.HasSuffix(slashed, "_test.go") || strings.Contains("/"+slashed+"/", "/testdata/")
}

// Cleanup удаляет изолированную рабочую копию.
func (w *Workspace) Cleanup(ctx context.Context) error {
	if w == nil || w.Path == "" {
		return nil
	}
	if !w.IsolatedSnapshot {
		w.repo.removeWorktree(ctx, w.Path)
	}
	if err := os.RemoveAll(w.Path); err != nil {
		return fmt.Errorf("remove working copy %s: %w", w.Path, err)
	}
	return nil
}

// ResultBranchOptions задаёт параметры сборки результирующей ветки fibe/<task-id>.
type ResultBranchOptions struct {
	Published       func(branch, sha string)
	TaskID          string
	BaseCommit      string
	FrozenBase      string
	WinnerPatch     string
	ProbeFiles      map[string][]byte // относительный путь -> содержимое (только прошедшие зонды)
	CommitMsg       string
	ProbesCommitMsg string
}

// CreateResultBranch создаёт ветку fibe/<task-id> от BaseCommit без переключения HEAD пользователя.
// Коммит 1 содержит замороженные тесты (если FrozenBase != BaseCommit) и дифф победителя;
// коммит 2 (если ProbeFiles не пуст) содержит прошедшие файлы зондов.
func (r *Repo) CreateResultBranch(ctx context.Context, opts ResultBranchOptions) (branchName string, commits int, err error) {
	if opts.TaskID == "" {
		return "", 0, errors.New("TaskID is required to create the result branch")
	}
	branchName = "fibe/" + opts.TaskID

	if _, checkErr := r.git(ctx, r.Root, "show-ref", "--verify", "--quiet", "refs/heads/"+branchName); checkErr == nil {
		return "", 0, fmt.Errorf("branch %s already exists", branchName)
	}

	baseSHA, err := r.ResolveRef(ctx, opts.BaseCommit)
	if err != nil {
		return "", 0, err
	}
	frozenSHA := baseSHA
	if opts.FrozenBase != "" {
		frozenSHA, err = r.ResolveRef(ctx, opts.FrozenBase)
		if err != nil {
			return "", 0, err
		}
	}

	wtDir := filepath.Join(r.Root, ".fibe", "wt", opts.TaskID+"-result")
	if err := r.excludeFibeDir(ctx); err != nil {
		return "", 0, err
	}
	_ = os.RemoveAll(wtDir)
	if err := os.MkdirAll(filepath.Dir(wtDir), 0o755); err != nil {
		return "", 0, fmt.Errorf("create result worktree directory: %w", err)
	}
	if res, err := r.addWorktree(ctx, wtDir, baseSHA); err != nil {
		return "", 0, fmt.Errorf("create result worktree: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	defer func() {
		r.removeWorktree(context.Background(), wtDir)
		_ = os.RemoveAll(wtDir)
	}()

	// Ветка собирается в индексе (design exact-candidate-tree §2): дерево
	// замороженной базы, поверх него патч победителя. Файлы рабочей копии отстают
	// от индекса — это не мешает: commit берёт индекс, а копия удаляется.
	if frozenSHA != baseSHA {
		if res, err := r.git(ctx, wtDir, "read-tree", frozenSHA); err != nil {
			return "", 0, fmt.Errorf("git read-tree frozenBase: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
		}
	}

	// Не apply --index: файлы на диске могут отличаться от индекса из-за атрибутов.
	if strings.TrimSpace(opts.WinnerPatch) != "" {
		if res, err := r.gitWithStdin(ctx, wtDir, []byte(opts.WinnerPatch), "apply", "--cached", "--whitespace=nowarn"); err != nil {
			return "", 0, fmt.Errorf("apply winner patch: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
		}
	}

	msg1 := opts.CommitMsg
	if msg1 == "" {
		msg1 = "fibe: solution for " + opts.TaskID
	}
	if res, err := r.git(ctx, wtDir, "-c", "user.name=openfibe", "-c", "user.email=openfibe@local", "commit", "-qm", msg1); err != nil {
		return "", 0, fmt.Errorf("git commit 1: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	commits = 1

	if len(opts.ProbeFiles) > 0 {
		keys := make([]string, 0, len(opts.ProbeFiles))
		for k := range opts.ProbeFiles {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		// Зонды — только в индекс (design exact-candidate-tree §2): blob через
		// hash-object, запись — update-index. Файл на диск не пишется.
		for _, rel := range keys {
			relSlash := filepath.ToSlash(filepath.Clean(rel))
			// --path: текст зонда проходит фильтр пользователя, как при git add
			// (design exact-candidate-tree §2).
			hashRes, err := r.gitWithStdin(ctx, wtDir, opts.ProbeFiles[rel], "hash-object", "-w", "--stdin", "--path="+relSlash)
			if err != nil {
				return "", 0, fmt.Errorf("write probe %s object: %w (%s)", rel, err, strings.TrimSpace(string(hashRes.Stderr)))
			}
			blobSHA := strings.TrimSpace(string(hashRes.Stdout))
			if res, err := r.git(ctx, wtDir, "update-index", "--add", "--cacheinfo", "100644,"+blobSHA+","+relSlash); err != nil {
				return "", 0, fmt.Errorf("index probe %s: %w (%s)", rel, err, strings.TrimSpace(string(res.Stderr)))
			}
		}
		msg2 := opts.ProbesCommitMsg
		if msg2 == "" {
			msg2 = "test(fibe): edge-case probes for " + opts.TaskID
		}
		if res, err := r.git(ctx, wtDir, "-c", "user.name=openfibe", "-c", "user.email=openfibe@local", "commit", "-qm", msg2); err != nil {
			return "", 0, fmt.Errorf("git commit of probes: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
		}
		commits = 2
	}

	headRes, err := r.git(ctx, wtDir, "rev-parse", "HEAD")
	if err != nil {
		return "", 0, fmt.Errorf("read SHA of the final commit: %w", err)
	}
	finalSHA := strings.TrimSpace(string(headRes.Stdout))
	if res, err := r.git(ctx, r.Root, "branch", branchName, finalSHA); err != nil {
		return "", 0, fmt.Errorf("create branch %s: %w (%s)", branchName, err, strings.TrimSpace(string(res.Stderr)))
	}
	if opts.Published != nil {
		opts.Published(branchName, finalSHA)
	}
	return branchName, commits, nil
}

// excludeFibeDir дописывает «.fibe/» в info/exclude репозитория, если каталог ещё не исключён:
// git не заходит в него при status, add -A и stash -u, а вложенные репозитории под .fibe/
// не попадают в индекс и не исполняют свои настройки. Путь файла отдаёт сам git (связанная
// рабочая копия — общий каталог). Если каталог уже исключён строкой «.fibe/» или «.fibe»
// (сравнение по правилам git; строки с якорем «/.fibe/» и «/.fibe» не считаются — корень
// может быть подкаталогом рабочего дерева), файл не открывается на запись и не меняется.
// Прежнее содержимое сохраняется байт в байт; дозапись одним Write атомарна в рамках O_APPEND.
func (r *Repo) excludeFibeDir(ctx context.Context) error {
	// info/exclude общий для всех связанных рабочих копий.
	unlock, err := r.LockWorktrees(ctx)
	if err != nil {
		return fmt.Errorf("lock shared git excludes: %w", err)
	}
	defer unlock()

	// Закоммиченная ссылка или подмодуль под .fibe — отказ до RemoveAll и любой
	// записи (design untrusted-repo-edges §1).
	if err := r.CheckFibeDir(ctx); err != nil {
		return err
	}

	res, err := r.git(ctx, r.Root, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return fmt.Errorf("resolve info/exclude path: %w", err)
	}
	exPath := strings.TrimSpace(string(res.Stdout))
	if !filepath.IsAbs(exPath) {
		// Относительный путь git отсчитывает от физического каталога: если корень
		// задан через символическую ссылку, «..» от нераскрытого пути увёл бы строку
		// за пределы репозитория. Приводим через раскрытый корень.
		physRoot, symErr := filepath.EvalSymlinks(r.Root)
		if symErr != nil {
			return fmt.Errorf("resolve info/exclude path: %w", symErr)
		}
		exPath = filepath.Join(physRoot, exPath)
	}
	fail := func(e error) error {
		return fmt.Errorf("cannot exclude .fibe/ in %s: %w", exPath, e)
	}

	data, readErr := os.ReadFile(exPath)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return fail(readErr)
	}
	for _, line := range strings.Split(string(data), "\n") {
		// Строку git читает так: снимает один завершающий «\r», затем пробелы в конце;
		// начало строки и табуляцию не трогает.
		if candidate := strings.TrimRight(strings.TrimSuffix(line, "\r"), " "); candidate == ".fibe/" || candidate == ".fibe" {
			return nil // уже исключён: файл не трогаем (может быть без права записи)
		}
	}

	// Прежняя строка без завершающего перевода строки — сначала добавляем перевод.
	var addition []byte
	if len(data) > 0 && data[len(data)-1] != '\n' {
		addition = append(addition, '\n')
	}
	addition = append(addition, "# fibe\n.fibe/\n"...)

	if err := os.MkdirAll(filepath.Dir(exPath), 0o755); err != nil {
		return fail(err)
	}
	f, err := os.OpenFile(exPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fail(err)
	}
	if _, err := f.Write(addition); err != nil {
		_ = f.Close()
		return fail(err)
	}
	if err := f.Close(); err != nil {
		return fail(err)
	}
	return nil
}

// addWorktree очищает устаревшие регистрации и создаёт рабочую копию dir на коммите sha.
// Команды сериализуются через LockWorktrees (мьютекс реестра по общему каталогу git,
// без реестра — собственный мьютекс Repo): параллельные add/remove/prune не
// пересекаются (иначе git читает служебные каталоги недописанных копий).
// Ошибка prune не возвращается: решает исход add.
func (r *Repo) addWorktree(ctx context.Context, dir, sha string) (proc.Result, error) {
	unlockWt, err := r.LockWorktrees(ctx)
	if err != nil {
		return proc.Result{}, err
	}
	defer unlockWt()
	unlock, err := lockRegistry(ctx, r.Root)
	if err != nil {
		return proc.Result{}, err
	}
	defer unlock()
	_, _ = r.git(ctx, r.Root, "worktree", "prune")
	return r.git(ctx, r.Root, "worktree", "add", "-q", "--detach", dir, sha)
}

// removeWorktree снимает регистрацию рабочей копии dir и очищает устаревшие
// регистрации. Блокировка — как в addWorktree через LockWorktrees; если ключ
// реестра не разрешился, берётся собственный мьютекс Repo (у функции нет возврата).
func (r *Repo) removeWorktree(ctx context.Context, dir string) {
	unlockWt, err := r.LockWorktrees(ctx)
	if err != nil {
		r.wtMu.Lock()
		defer r.wtMu.Unlock()
	} else {
		defer unlockWt()
	}
	unlock, err := lockRegistry(ctx, r.Root)
	if err != nil {
		return
	}
	defer unlock()
	_, _ = r.git(ctx, r.Root, "worktree", "remove", "--force", dir)
	_, _ = r.git(ctx, r.Root, "worktree", "prune")
}

func (r *Repo) git(ctx context.Context, dir string, args ...string) (proc.Result, error) {
	return Run(ctx, dir, nil, nil, args...)
}

// addPaths добавляет в индекс перечисленные файлы из каталога dir: имена читаются
// буквально (--literal-pathspecs), .gitignore не учитывается (-f). Пути — относительные,
// через «/». Каждый путь сначала раскрывается через EvalSymlinks: запись прошла сквозь
// ссылку, и изменился файл, на который она ведёт; путь за пределами dir — ошибка. После
// add — ls-files --error-unmatch: о пути, который git знает в другом регистре, add молчит
// (design exact-candidate-tree §3).
func (r *Repo) addPaths(ctx context.Context, dir string, paths []string) (proc.Result, error) {
	base, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return proc.Result{}, fmt.Errorf("resolve directory %s: %w", dir, err)
	}
	resolved := make([]string, 0, len(paths))
	for _, p := range paths {
		full, sErr := filepath.EvalSymlinks(filepath.Join(dir, filepath.FromSlash(p)))
		if sErr != nil {
			return proc.Result{}, fmt.Errorf("resolve path %s: %w", p, sErr)
		}
		rel, rErr := filepath.Rel(base, full)
		if rErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return proc.Result{}, fmt.Errorf("path %s is outside directory %s", p, dir)
		}
		// Часть раскрытого пути — .git: первая команда git после записи не должна
		// получить подменённый адрес (design untrusted-repo-edges §2).
		for _, comp := range strings.Split(rel, string(filepath.Separator)) {
			if strings.EqualFold(comp, ".git") {
				return proc.Result{}, fmt.Errorf("path %s leads into the .git directory", p)
			}
		}
		resolved = append(resolved, filepath.ToSlash(rel))
	}
	args := append([]string{"--literal-pathspecs", "add", "-f", "--"}, resolved...)
	res, err := r.git(ctx, dir, args...)
	if err != nil {
		return res, err
	}
	args = append([]string{"--literal-pathspecs", "ls-files", "--error-unmatch", "--"}, resolved...)
	return r.git(ctx, dir, args...)
}

func (r *Repo) gitWithStdin(ctx context.Context, dir string, stdin []byte, args ...string) (proc.Result, error) {
	return Run(ctx, dir, nil, stdin, args...)
}
