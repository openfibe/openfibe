// Package sandbox описывает среду исполнения кода кандидата: машина
// пользователя (Host) или одноразовый контейнер без сети (Container, design add-sandbox §1–§4).
package sandbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/proc"
)

// Env — среда, в которой исполняется код кандидата. nil вместо Env везде
// означает машину пользователя.
type Env interface {
	// Run исполняет name args в каталоге dir. Контракт результата и ошибки — как у proc.Run.
	Run(ctx context.Context, dir, name string, args ...string) (proc.Result, error)
	// Check проверяет готовность среды до прогона.
	Check(ctx context.Context) error
	// Info описывает среду для отчёта; у машины пользователя — нулевое значение.
	Info() Info
}

// Info описывает среду исполнения в отчёте прогона.
type Info struct {
	Runtime string `json:"runtime"`
	Image   string `json:"image"`
}

// Host — машина пользователя: proc.Run, Check всегда nil.
type Host struct {
	// InPlace — команда идёт в самом репозитории пользователя, а не в рабочей
	// копии: окружение не меняется (design workspace-boundaries §2). Его ставит
	// только Doctor.
	InPlace bool
}

// Run исполняет команду на машине пользователя через proc.Run: в рабочей копии
// — с окружением HostEnv, при InPlace — без изменений.
func (h Host) Run(ctx context.Context, dir, name string, args ...string) (proc.Result, error) {
	if h.InPlace {
		return proc.Run(ctx, dir, nil, nil, proc.DefaultGracePeriod, name, args...)
	}
	return proc.Run(ctx, dir, append(os.Environ(), HostEnv(dir)...), nil, proc.DefaultGracePeriod, name, args...)
}

// HostEnv — переменные, добавляемые к окружению программы, запущенной в рабочей
// копии dir на машине пользователя (design workspace-boundaries §2):
//
//   - PWD=<dir>: exec подставляет его сам только при окружении по умолчанию;
//   - GIT_CEILING_DIRECTORIES: каталог над dir; непустое значение из окружения
//     процесса сохраняется перед ним через os.PathListSeparator (пустой элемент
//     списка меняет смысл следующих записей — git перестаёт раскрывать в них ссылки);
//   - GOWORK=off: если в dir нет записи go.work, а в одном из каталогов выше она есть.
func HostEnv(dir string) []string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	env := []string{"PWD=" + dir}
	ceiling := filepath.Dir(abs)
	if cur := os.Getenv("GIT_CEILING_DIRECTORIES"); cur != "" {
		ceiling = cur + string(os.PathListSeparator) + ceiling
	}
	env = append(env, "GIT_CEILING_DIRECTORIES="+ceiling)
	if _, lErr := os.Lstat(filepath.Join(dir, "go.work")); lErr != nil && GoWorkAbove(dir) {
		env = append(env, "GOWORK=off")
	}
	return env
}

// GoWorkAbove — есть ли go.work в одном из каталогов ВЫШЕ dir. Перебор идёт
// по абсолютному пути dir и по тому же пути, раскрытому filepath.EvalSymlinks;
// ошибку раскрытия ссылок второй перебор пропускает (design workspace-boundaries §2).
func GoWorkAbove(dir string) bool {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	paths := []string{abs}
	if resolved, rErr := filepath.EvalSymlinks(abs); rErr == nil {
		paths = append(paths, resolved)
	}
	for _, p := range paths {
		for d := filepath.Dir(p); ; {
			if _, lErr := os.Lstat(filepath.Join(d, "go.work")); lErr == nil {
				return true
			}
			parent := filepath.Dir(d)
			if parent == d {
				break
			}
			d = parent
		}
	}
	return false
}

// Check на машине пользователя проверять нечего.
func (Host) Check(context.Context) error { return nil }

// Info у машины пользователя — нулевое значение.
func (Host) Info() Info { return Info{} }

// ErrRuntime — контейнер не запустился (код 125 рантайма): это ошибка
// вызывающего, а не результат команды кандидата.
var ErrRuntime = errors.New("sandbox: container did not start")

// ErrTainted — рабочая копия команды заражена git-метаданными: код в контейнере
// создал новую запись .git либо каталог не удалось обойти целиком. Каталог
// уводится в карантин, а ошибка заражения не должна глотаться вызывающим
// (design add-sandbox §13): иначе git на машине пользователя запустился бы
// в заражённой копии.
var ErrTainted = errors.New("sandbox: working copy is tainted with git metadata")

// removalTimeout — срок принудительного снятия контейнера после отмены или срока команды.
const removalTimeout = 10 * time.Second

// Options — настройки контейнерной среды.
type Options struct {
	Runtime    string // "docker" | "podman"; пусто — docker
	Image      string // обязателен
	ModCache   string // кэш модулей хоста; пусто — не монтируется
	BuildCache string // каталог кэша сборки песочницы; обязателен
	UID, GID   int    // пользователь команды в контейнере
	// Exec — запуск команды рантайма; nil — proc.Run без рабочего каталога
	// с proc.DefaultGracePeriod.
	Exec func(ctx context.Context, name string, args ...string) (proc.Result, error)
	// RemoveQuarantine — уборка карантина (design §13 шаг 3): вызывается один
	// раз с путём обёртки holder; её ошибка сама по себе ни на что не влияет.
	// nil — встроенная уборка: каталогам внутри holder возвращаются права 0700
	// до спуска в них, затем holder удаляется os.RemoveAll.
	RemoveQuarantine func(holder string) error
}

// Container — одноразовый контейнер docker/podman без сети: каждый Run —
// отдельный контейнер с --rm (design §2).
type Container struct {
	runtime          string
	image            string
	modCache         string
	buildCache       string
	uid              int
	gid              int
	exec             func(ctx context.Context, name string, args ...string) (proc.Result, error)
	removeQuarantine func(holder string) error
	// network — контейнер подготовки набора инструментов: без --network none
	// (swarm-any-language, спека sandbox «Контейнер подготовки»).
	network bool
	// readOnly — песочница команд диалога (chat-permissions): рабочая копия
	// только на чтение, пути hide закрыты пустыми, обхода .git и карантина нет.
	readOnly   bool
	commandDir string
	hideRoot   string // корень, от которого собран hide; должен совпасть с монтируемым каталогом
	hide       []string
}

// ReadOnly — та же среда для команд диалога: рабочая копия смонтирована только
// на чтение, каждый путь из hide (файл или каталог секрета, найденный обходом
// root) закрыт пустым того же вида; root должен совпасть с монтируемым каталогом. Заразить такую копию нельзя, поэтому её .git не обходится и в
// карантин она не уводится (спека sandbox «Без карантина у песочницы диалога»).
func (c *Container) ReadOnly(root string, hide []string) Env {
	cp := *c
	cp.readOnly, cp.hideRoot, cp.hide, cp.network = true, root, slices.Clone(hide), false
	return &cp
}

// Networker — среда, у которой есть вариант с сетью для подготовки рабочей копии.
type Networker interface {
	WithNetwork() Env
}

// WithNetwork — та же среда, но контейнер получает сеть рантайма по умолчанию;
// остальные ограничения те же.
func (c *Container) WithNetwork() Env {
	cp := *c
	cp.network = true
	return &cp
}

// NewContainer валидирует настройки и создаёт контейнерную среду.
// Пустой Runtime — docker; неизвестный рантайм, пустой Image или BuildCache — ошибка.
func NewContainer(opts Options) (*Container, error) {
	runtime := opts.Runtime
	if runtime == "" {
		runtime = "docker"
	}
	if runtime != "docker" && runtime != "podman" {
		return nil, fmt.Errorf("sandbox: unknown runtime %q (allowed: docker, podman)", runtime)
	}
	if strings.TrimSpace(opts.Image) == "" {
		return nil, errors.New("sandbox: container image is not set (sandbox.image)")
	}
	if strings.TrimSpace(opts.BuildCache) == "" {
		return nil, errors.New("sandbox: build cache directory is not set")
	}
	exec := opts.Exec
	if exec == nil {
		exec = func(ctx context.Context, name string, args ...string) (proc.Result, error) {
			return proc.Run(ctx, "", nil, nil, proc.DefaultGracePeriod, name, args...)
		}
	}
	removeQuarantine := opts.RemoveQuarantine
	if removeQuarantine == nil {
		removeQuarantine = removeQuarantineBuiltIn
	}
	return &Container{
		runtime:          runtime,
		image:            opts.Image,
		modCache:         opts.ModCache,
		buildCache:       opts.BuildCache,
		uid:              opts.UID,
		gid:              opts.GID,
		exec:             exec,
		removeQuarantine: removeQuarantine,
	}, nil
}

// Info описывает контейнерную среду для отчёта.
func (c *Container) Info() Info {
	return Info{Runtime: c.runtime, Image: c.image}
}

// containerName — случайное имя контейнера fibe-<16 hex> на каждый вызов.
func containerName() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("sandbox: generate container name: %w", err)
	}
	return "fibe-" + hex.EncodeToString(b), nil
}

// nameFlagIndex — позиция значения --name в аргументах команды:
// runArgs всегда начинает с "run --rm --name <имя>".
const nameFlagIndex = 3

// gitEntry — запись .git каталога команды, найденная при обходе (design §13):
// путь и результат os.Lstat на момент обхода. Сравнение обходов идёт по файлу
// (os.SameFile), а не по пути: команда могла переименовать каталог с записью.
type gitEntry struct {
	path string
	info os.FileInfo
}

// gitMetaName — имя git-метаданных, сопоставляемое без учёта регистра.
const gitMetaName = ".git"

// scanGitEntries рекурсивно обходит каталог dir и собирает записи .git —
// элементы каталога с именем, равным ".git" без учёта регистра (design §13).
// По символическим ссылкам не ходит, в записи .git не заходит. Дополнительно
// в каждом каталоге делается os.Lstat(<каталог>/.git): если ФС отдала запись
// под этим именем, а по имени она не найдена (сравнение os.SameFile),
// записью считается путь <каталог>/.git.
// strict=true (обход до запуска): запись-ссылка — ошибка до вызова рантайма.
// Любая ошибка обхода (нечитаемый каталог, путь длиннее предела ОС) — ошибка.
// Права каталогов не меняются и записи не перечитываются.
// Каталога dir нет вовсе — записей нет, ошибки нет (о нём скажет рантайм).
func scanGitEntries(dir string, strict bool) ([]gitEntry, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("sandbox: walk command directory %s: %w", dir, err)
	}
	var out []gitEntry
	for _, e := range entries {
		if !strings.EqualFold(e.Name(), gitMetaName) {
			continue
		}
		path := filepath.Join(dir, e.Name())
		if strict && e.Type()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("sandbox: %s is a symbolic link: git metadata cannot be protected", path)
		}
		info, ierr := e.Info()
		if ierr != nil {
			return nil, fmt.Errorf("sandbox: walk command directory %s: %w", path, ierr)
		}
		out = append(out, gitEntry{path: path, info: info})
	}
	// ФС может отдать запись под именем .git, не совпадающим по имени ни с одной
	// записью каталога (нечувствительность к регистру и иные совпадения имён на macOS).
	if li, lerr := os.Lstat(filepath.Join(dir, gitMetaName)); lerr == nil {
		found := false
		for _, e := range entries {
			if !strings.EqualFold(e.Name(), gitMetaName) {
				continue
			}
			if ei, eerr := e.Info(); eerr == nil && os.SameFile(ei, li) {
				found = true
				break
			}
		}
		if !found {
			out = append(out, gitEntry{path: filepath.Join(dir, gitMetaName), info: li})
		}
	}
	// В подкаталоги ходим сами, не по ссылкам: у ссылки на каталог e.IsDir() — false.
	for _, e := range entries {
		if strings.EqualFold(e.Name(), gitMetaName) || !e.IsDir() {
			continue
		}
		sub, serr := scanGitEntries(filepath.Join(dir, e.Name()), strict)
		if serr != nil {
			return nil, serr
		}
		out = append(out, sub...)
	}
	return out, nil
}

// findTaintAfterRun сравнивает обход после команды с обходом до запуска
// (design §13 шаг 2). Каталог заражён, если найдена запись .git, не совпадающая
// по os.SameFile ни с одной записью первого обхода (команда могла переименовать
// каталог с прежней записью и создать новую на старом пути), либо обход
// завершился любой ошибкой — нечитаемый каталог, путь длиннее предела ОС и т. п.
// Выборочной очистки нет: прежние записи не удаляются и не исправляются.
// Возвращает текст «что найдено»; пустая строка — копия чиста.
func findTaintAfterRun(dir string, before []gitEntry) string {
	after, err := scanGitEntries(dir, false)
	if err != nil {
		return err.Error()
	}
	var fresh []string
	for _, e := range after {
		matched := false
		for _, b := range before {
			if e.info != nil && b.info != nil && os.SameFile(b.info, e.info) {
				matched = true
				break
			}
		}
		if !matched {
			fresh = append(fresh, e.path)
		}
	}
	if len(fresh) > 0 {
		return strings.Join(fresh, ", ")
	}
	return ""
}

// wtDirName — имя перенесённой копии внутри обёртки карантина.
const wtDirName = "wt"

// makeTaintHolder создаёт обёртку карантина holder = dir+".tainted-<16 hex>"
// и каталог holder/.git с правами 0700 (design §13 шаг 3): остаток ляжет
// внутри .git, куда git пользователя не заходит. При сбое созданные пустые
// каталоги убираются, обёртки нет.
func makeTaintHolder(dir string) (string, error) {
	b := make([]byte, 8)
	if _, rErr := rand.Read(b); rErr != nil {
		return "", fmt.Errorf("generate quarantine name: %w", rErr)
	}
	holder := dir + ".tainted-" + hex.EncodeToString(b)
	if mkErr := os.Mkdir(holder, 0o700); mkErr != nil {
		return "", fmt.Errorf("create %s: %w", holder, mkErr)
	}
	gitDir := filepath.Join(holder, gitMetaName)
	if mkErr := os.Mkdir(gitDir, 0o700); mkErr != nil {
		_ = os.Remove(holder)
		return "", fmt.Errorf("create %s: %w", gitDir, mkErr)
	}
	return holder, nil
}

// removeEmptyHolder убирает пустые holder/.git и holder после неудавшегося
// карантина: обёртка не должна остаться следом неудачной попытки.
func removeEmptyHolder(holder string) {
	_ = os.Remove(filepath.Join(holder, gitMetaName))
	_ = os.Remove(holder)
}

// removeQuarantineBuiltIn встроенная уборка карантина (design §13 шаг 3):
// каталогам внутри holder возвращаются права 0700 до спуска в них, затем
// holder удаляется os.RemoveAll. Уборка — гигиена, а не защита: дерево
// строил противник, и гарантировать удаление нельзя — защита в месте остатка.
func removeQuarantineBuiltIn(holder string) error {
	// Обход без перехода по символическим ссылкам: цель ссылки вне карантина
	// прав и удаления менять нельзя. Ошибки обхода игнорируются.
	_ = filepath.WalkDir(holder, func(p string, d os.DirEntry, err error) error {
		if d != nil && d.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
	return os.RemoveAll(holder)
}

// disposeTaintedInPlace обезвреживает заражённую копию на месте во всех исходах
// «увести не удалось» (design §13 шаг 3): код в контейнере может вызвать отказ
// сам (например, заполнив диск), а удаление и chmod работают и на полном диске.
// Пустые каталоги обёртки убираются (если она создавалась), затем та же уборка
// (Options.RemoveQuarantine либо встроенная) вызывается один раз с путём самой
// копии dir — её ошибка сама по себе ни на что не влияет. Если dir после уборки
// ещё существует (os.Lstat), ему ставятся права 0000 (ошибку игнорируем): в
// такой каталог git пользователя не заходит, и вызывающий не запустит в нём git.
// Возвращает ошибку ErrTainted с текстом причины сбоя карантина и исходом
// обезвреживания, присоединённую к ошибке команды.
func (c *Container) disposeTaintedInPlace(dir, holder, reason string, cause, cmdErr error) error {
	if holder != "" {
		removeEmptyHolder(holder)
	}
	c.removeQuarantine(dir)
	if _, lErr := os.Lstat(dir); lErr != nil {
		return errors.Join(cmdErr, fmt.Errorf("%w: %s; quarantine was not created: %w; tainted copy was removed in place", ErrTainted, reason, cause))
	}
	_ = os.Chmod(dir, 0)
	return errors.Join(cmdErr, fmt.Errorf("%w: %s; quarantine was not created: %w; tainted copy remains: %s (mode 0000)", ErrTainted, reason, cause, dir))
}

// quarantineTaintedDir уводит заражённый каталог в карантин (design §13 шаг 3):
// обёртка holder = dir+".tainted-<16 hex>" с каталогом holder/.git (0700),
// копия переносится в holder/.git/wt. Git не обходит каталоги с именем .git
// и не берёт такие пути в индекс, поэтому даже остаток, который не удалось
// удалить, не опасен для git пользователя. Обёртка убирается c.removeQuarantine;
// если она ещё существует после уборки, к тексту ошибки дописывается путь
// остатка. Если обёртку создать или перенести не удалось — копия обезвреживается
// на месте (c.disposeTaintedInPlace): уборкой снимается содержимое, оставшийся
// каталог закрывается правами 0000, и ошибка называет его путь.
// Возвращает ошибку ErrTainted с текстом причины, присоединённую к ошибке команды.
func (c *Container) quarantineTaintedDir(dir, reason string, cmdErr error) error {
	holder, mkErr := makeTaintHolder(dir)
	if mkErr != nil {
		return c.disposeTaintedInPlace(dir, holder, reason, mkErr, cmdErr)
	}
	// Перенос каталога к другому родителю требует права записи в сам каталог
	// (на macOS без него EACCES), а команда могла его снять: ошибка игнорируется.
	_ = os.Chmod(dir, 0o700)
	if mvErr := os.Rename(dir, filepath.Join(holder, gitMetaName, wtDirName)); mvErr != nil {
		return c.disposeTaintedInPlace(dir, holder, reason, mvErr, cmdErr)
	}
	c.removeQuarantine(holder)
	if _, lErr := os.Lstat(holder); lErr == nil {
		reason += "; quarantine leftover: " + holder
	}
	return errors.Join(cmdErr, fmt.Errorf("%w: %s", ErrTainted, reason))
}

// runArgs собирает аргументы команды рантайма по порядку design §2.
func (c *Container) runArgs(dir, name string, args []string, gitEntries []gitEntry, masks []string) ([]string, error) {
	cname, err := containerName()
	if err != nil {
		return nil, err
	}
	out := []string{
		"run",
		"--rm",
		"--name", cname,
		"--label", "fibe.sandbox=1",
	}
	if !c.network {
		out = append(out, "--network", "none")
	}
	out = append(out,
		"--pull", "never",
		"--init",
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--pids-limit", "4096",
		"--user", fmt.Sprintf("%d:%d", c.uid, c.gid),
	)
	if c.runtime == "podman" {
		// podman подставляет прокси из своих настроек; --http-proxy=false выключает это.
		out = append(out, "--userns", "keep-id", "--http-proxy=false")
	}
	workDir := dir
	if c.commandDir != "" {
		workDir = c.commandDir
	}
	out = append(out,
		"--workdir", workDir,
		// Монтируем копию по тому же пути для абсолютных путей в командах агента.
		// С -trimpath пути в стеках Go могут начинаться с имени модуля.
		"-v", dir+":"+dir+map[bool]string{true: ":ro"}[c.readOnly],
	)
	// Заглушки секретов поверх копии только на чтение (песочница диалога).
	for _, m := range masks {
		out = append(out, "-v", m)
	}
	// Записи .git каталога команды — только на чтение (design §13): иначе git
	// на машине пользователя исполнил бы настройки, написанные кодом в контейнере.
	for _, e := range gitEntries {
		out = append(out, "-v", e.path+":"+e.path+":ro")
	}
	if c.modCache != "" {
		out = append(out, "-v", c.modCache+":/go/pkg/mod:ro")
	}
	if c.readOnly {
		// Песочница диалога не пишет в общий кэш сборки: ему верят сборки и гейт
		// роя, а команда здесь идёт без вопроса. Свой кэш — в памяти на время команды.
		out = append(out, "--tmpfs", "/gocache:rw,exec,mode=1777,size=4g")
	} else {
		out = append(out, "-v", c.buildCache+":/gocache")
	}
	// /tmp — в памяти: туда go кладёт свой рабочий каталог (сборка и компоновка
	// тестов, десятки МБ на гейт), а слой контейнера лежит на диске рантайма.
	// Без size: занимается только записанное, потолок — по умолчанию tmpfs.
	out = append(out, "--tmpfs", "/tmp:rw,exec,mode=1777")
	out = append(out,
		// Окружение хоста не передаётся: только перечисленные переменные.
		"-e", "HOME=/tmp",
		"-e", "GOCACHE=/gocache",
		"-e", "GOMODCACHE=/go/pkg/mod",
		"-e", "GOPROXY=off",
		"-e", "GOFLAGS=-buildvcs=false -trimpath",
		"-e", "GOTOOLCHAIN=local",
		// Пустые переменные прокси перекрывают подстановку клиента docker из
		// раздела proxies его config.json (design §2).
		"-e", "HTTP_PROXY=",
		"-e", "HTTPS_PROXY=",
		"-e", "FTP_PROXY=",
		"-e", "NO_PROXY=",
		"-e", "ALL_PROXY=",
		"-e", "http_proxy=",
		"-e", "https_proxy=",
		"-e", "ftp_proxy=",
		"-e", "no_proxy=",
		"-e", "all_proxy=",
		c.image, name,
	)
	return append(out, args...), nil
}

// removeContainer синхронно снимает контейнер принудительно: отложенное снятие
// не позволило бы гарантировать, что контейнер не переживёт процесс fibe.
// Ошибка снятия игнорируется; результат и ошибка команды не меняются.
func (c *Container) removeContainer(name string) {
	ctx, cancel := context.WithTimeout(context.Background(), removalTimeout)
	defer cancel()
	_, _ = c.exec(ctx, c.runtime, "rm", "-f", name)
}

// Run исполняет name args в одноразовом контейнере с рабочим каталогом dir.
func (c *Container) Run(ctx context.Context, dir, name string, args ...string) (proc.Result, error) {
	if c.readOnly {
		return c.runReadOnly(ctx, dir, name, args)
	}
	// Записи .git каталога команды до запуска — только на чтение (design §13 шаг 1):
	// иначе git на машине пользователя исполнил бы настройки, подменённые кодом в контейнере.
	before, err := scanGitEntries(dir, true)
	if err != nil {
		return proc.Result{}, err
	}
	rargs, err := c.runArgs(dir, name, args, before, nil)
	if err != nil {
		return proc.Result{}, err
	}
	cname := rargs[nameFlagIndex]
	res, runErr := c.exec(ctx, c.runtime, rargs...)
	// Снятие контейнера при отмене или истёкшем сроке: штатный --rm уже удалил контейнер.
	if ctx.Err() != nil || res.TimedOut {
		c.removeContainer(cname)
	}
	// Подстановок нет (design §3): nil-ошибку Exec не заменяем ошибкой контекста —
	// команда, завершившаяся сама в момент истечения срока, возвращается как есть.
	finalErr := runErr
	finalErr = c.runtimeErr(ctx, res, finalErr)
	// После возврата Exec (и после снятия контейнера при отмене или сроке) обход
	// повторяется (design §13 шаг 2–3): новая запись .git или ошибка обхода
	// уводят каталог в карантин целиком, ошибка заражения присоединяется к ошибке
	// команды. Чистая команда не меняет ни результат, ни ошибку, ни каталог.
	if reason := findTaintAfterRun(dir, before); reason != "" {
		finalErr = c.quarantineTaintedDir(dir, reason, finalErr)
	}
	return res, finalErr
}

// runtimeErr: код 125 — рантайм не запустил контейнер (docker run и podman run
// сообщают так): это ошибка ErrRuntime, а не результат команды кандидата. Коды
// 126 и 127 — результат команды, как у sh.
func (c *Container) runtimeErr(ctx context.Context, res proc.Result, err error) error {
	if res.ExitCode != 125 || ctx.Err() != nil || res.TimedOut {
		return err
	}
	if stderr := strings.TrimSpace(string(res.Stderr)); stderr != "" {
		return fmt.Errorf("%w: %s: %s", ErrRuntime, c.runtime, stderr)
	}
	return fmt.Errorf("%w: runtime %s returned code 125", ErrRuntime, c.runtime)
}

// RunIn сохраняет корень монтирования и маски секретов при смене каталога.
func (c *Container) RunIn(ctx context.Context, root, dir, name string, args ...string) (proc.Result, error) {
	rel, err := filepath.Rel(root, dir)
	if !c.readOnly || err != nil || !filepath.IsLocal(rel) {
		return proc.Result{}, errors.New("sandbox: invalid command directory")
	}
	cp := *c
	cp.commandDir = dir
	return cp.Run(ctx, root, name, args...)
}

// runReadOnly исполняет команду песочницы диалога: заглушки секретов живут
// во временном каталоге рядом с кэшем сборки (его каталог уже доступен
// рантайму, в том числе ВМ Docker Desktop) и удаляются после запуска.
func (c *Container) runReadOnly(ctx context.Context, dir, name string, args []string) (proc.Result, error) {
	base := filepath.Join(filepath.Dir(c.buildCache), "masks")
	if err := os.MkdirAll(base, 0o700); err != nil {
		return proc.Result{}, fmt.Errorf("sandbox: create mask directory: %w", err)
	}
	tmp, err := os.MkdirTemp(base, "run-")
	if err != nil {
		return proc.Result{}, fmt.Errorf("sandbox: create mask directory: %w", err)
	}
	defer os.RemoveAll(tmp)
	file := filepath.Join(tmp, "empty")
	if err := os.WriteFile(file, nil, 0o400); err != nil {
		return proc.Result{}, fmt.Errorf("sandbox: create empty mask: %w", err)
	}
	emptyDir := filepath.Join(tmp, "emptydir")
	if err := os.Mkdir(emptyDir, 0o500); err != nil {
		return proc.Result{}, fmt.Errorf("sandbox: create empty mask: %w", err)
	}
	// Заглушки собраны обходом корня hideRoot: смонтирован другой каталог —
	// список к нему не относится, и секреты копии остались бы открытыми.
	if c.hideRoot != dir {
		return proc.Result{}, fmt.Errorf("sandbox: secrets were looked up in %s, but the mounted directory is %s", c.hideRoot, dir)
	}
	var masks []string
	for _, h := range c.hide {
		// Заглушка ложится только внутрь смонтированной копии: путь снаружи
		// значит, что секреты искали не там, и закрыть их нечем.
		if rel, err := filepath.Rel(dir, h); err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return proc.Result{}, fmt.Errorf("sandbox: secret path %s is outside the mounted directory %s", h, dir)
		}
		fi, err := os.Lstat(h)
		if errors.Is(err, fs.ErrNotExist) {
			continue // путь исчез — закрывать нечего
		}
		if err != nil {
			return proc.Result{}, fmt.Errorf("sandbox: check secret path: %w", err)
		}
		src := file
		if fi.IsDir() {
			src = emptyDir
		}
		masks = append(masks, src+":"+h+":ro")
	}
	rargs, err := c.runArgs(dir, name, args, nil, masks)
	if err != nil {
		return proc.Result{}, err
	}
	cname := rargs[nameFlagIndex]
	res, runErr := c.exec(ctx, c.runtime, rargs...)
	if ctx.Err() != nil || res.TimedOut {
		c.removeContainer(cname)
	}
	return res, c.runtimeErr(ctx, res, runErr)
}

// Check проверяет наличие образа: <runtime> image inspect <image>.
// При отказе ошибка называет образ и подсказывает <runtime> pull <image>.
func (c *Container) Check(ctx context.Context) error {
	res, err := c.exec(ctx, c.runtime, "image", "inspect", c.image)
	if err == nil && res.ExitCode == 0 {
		return nil
	}
	detail := strings.TrimSpace(string(res.Stderr))
	if err != nil {
		if detail != "" {
			detail += ": " + err.Error()
		} else {
			detail = err.Error()
		}
	}
	if detail == "" {
		detail = fmt.Sprintf("exit code %d", res.ExitCode)
	}
	return fmt.Errorf("sandbox: image %s is unavailable (%s); run %s pull %s", c.image, detail, c.runtime, c.image)
}

// ForUser — контейнер для текущего пользователя по разделу sandbox конфига: кэш
// сборки <cacheDir>/fibe/sandbox/gocache с правами 0700, кэш модулей — go env
// GOMODCACHE (сбой — без кэша модулей). cacheDir "" — os.UserCacheDir. Так
// песочницу собирают и fibe --sandbox, и приложение.
func ForUser(runtime, image, cacheDir string) (*Container, error) {
	return ForUserContext(context.Background(), runtime, image, cacheDir)
}

// ForUserContext прерывает поиск кэша вместе с подготовкой прогона.
func ForUserContext(ctx context.Context, runtime, image, cacheDir string) (*Container, error) {
	if cacheDir == "" {
		dir, err := os.UserCacheDir()
		if err != nil {
			return nil, fmt.Errorf("sandbox: user cache directory: %w", err)
		}
		cacheDir = dir
	}
	buildCache := filepath.Join(cacheDir, "fibe", "sandbox", "gocache")
	if err := os.MkdirAll(buildCache, 0o700); err != nil {
		return nil, fmt.Errorf("sandbox: create build cache directory %s: %w", buildCache, err)
	}
	opts := Options{Runtime: runtime, Image: image, BuildCache: buildCache, UID: os.Getuid(), GID: os.Getgid()}
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if out, err := proc.Run(probe, "", nil, nil, proc.DefaultGracePeriod, "go", "env", "GOMODCACHE"); err == nil && out.ExitCode == 0 {
		opts.ModCache = strings.TrimSpace(string(out.Stdout))
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("prepare sandbox: %w", err)
	}
	return NewContainer(opts)
}
