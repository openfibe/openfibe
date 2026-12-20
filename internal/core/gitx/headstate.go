package gitx

import (
	"context"
	"fmt"
	"strings"

	"github.com/openfibe/openfibe/internal/core/proc"
)

// GitError — типизированный сбой git: Op — короткое имя действия (например
// «read HEAD»), Stderr — необработанный stderr отказавшей команды, Err —
// причина (ошибка запуска или завершения команды). Ошибку всегда можно
// найти через errors.As, причина видна через Unwrap.
type GitError struct {
	Op     string
	Stderr string
	Err    error
}

// Error возвращает «<Op>: <Err>», а если stderr не пуст — добавляет его
// (обрезанный по краям пробелы) через «: ».
func (e *GitError) Error() string {
	s := e.Op
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	if se := strings.TrimSpace(e.Stderr); se != "" {
		s += ": " + se
	}
	return s
}

// Unwrap отдаёт причину для errors.Is/errors.As.
func (e *GitError) Unwrap() error { return e.Err }

// HeadState — состояние HEAD и рабочего дерева репозитория.
type HeadState struct {
	// Unborn — HEAD символьно ссылается на локальную ветку, которой ещё нет
	// (нет первого коммита).
	Unborn bool
	// Branch — короткое имя ветки, когда HEAD привязан (в том числе при Unborn);
	// пустая строка при отключённом HEAD.
	Branch string
	// Detached — HEAD не символьная ссылка и указывает на коммит.
	Detached bool
	// ShortSHA — git rev-parse --short HEAD, когда HEAD указывает на коммит;
	// пустая строка при Unborn.
	ShortSHA string
	// Changes — число записей в статусе porcelain (отслеживаемые и
	// неотслеживаемые вместе).
	Changes int
	// Tracked — записи статуса, которые не являются неотслеживаемыми («??»).
	Tracked int
}

// hsGit запускает git в корне репозитория через Run с защищённым окружением
// ownEnv: вывод git в C-локали, переменные перенаправления GIT_* исключены.
func (r *Repo) hsGit(ctx context.Context, args ...string) (proc.Result, error) {
	return Run(ctx, r.Root, ownEnv(), nil, args...)
}

// hsErr оформляет отказ команды git как *GitError с именем действия op.
func hsErr(op string, res proc.Result, err error) error {
	return &GitError{Op: op, Stderr: string(res.Stderr), Err: err}
}

// HeadState читает состояние HEAD и числа записей рабочего дерева; любой
// отказ git (ненулевой код выхода, сбой запуска, отмена контекста) — *GitError.
func (r *Repo) HeadState(ctx context.Context) (HeadState, error) {
	st := HeadState{}
	ref, err := r.symbolicHead(ctx)
	if err != nil {
		return HeadState{}, err
	}
	branch, attached := strings.CutPrefix(ref, "refs/heads/")
	switch {
	case !attached && ref != "":
		// Символьная ссылка не на локальную ветку — состояние не определить.
		return HeadState{}, &GitError{Op: "read HEAD", Err: fmt.Errorf("HEAD is %s, expected refs/heads/<name>", ref)}
	case attached:
		st.Branch = branch
		exists, eErr := r.refExists(ctx, "refs/heads/"+branch)
		if eErr != nil {
			return HeadState{}, eErr
		}
		if !exists {
			// Ветки нет: репозиторий без коммитов, статус всё равно считается.
			st.Unborn = true
			break
		}
		sha, eErr := r.resolveHead(ctx)
		if eErr != nil {
			return HeadState{}, eErr
		}
		st.ShortSHA = sha
	default:
		// HEAD не символьная ссылка: detached или мусор; коммит обязателен.
		sha, eErr := r.resolveHead(ctx)
		if eErr != nil {
			return HeadState{}, eErr
		}
		st.Detached = true
		st.ShortSHA = sha
	}
	changes, tracked, err := r.statusCounts(ctx)
	if err != nil {
		return HeadState{}, err
	}
	st.Changes, st.Tracked = changes, tracked
	return st, nil
}

// symbolicHead — значение HEAD как символьной ссылки: «refs/heads/<имя>» для
// привязанного HEAD. Пустая строка без ошибки: HEAD не символьная ссылка
// (отключённый HEAD или мусор) — код выхода 1 при пустом выводе и живом
// контексте. Любой другой отказ — *GitError.
func (r *Repo) symbolicHead(ctx context.Context) (string, error) {
	res, err := r.hsGit(ctx, "symbolic-ref", "-q", "HEAD")
	if err == nil {
		return strings.TrimSpace(string(res.Stdout)), nil
	}
	if res.ExitCode == 1 && ctx.Err() == nil && len(res.Stdout) == 0 {
		return "", nil
	}
	return "", hsErr("read HEAD", res, err)
}

// refExists — есть ли ссылка в репозитории: show-ref --verify -q, код выхода 1
// при живом контексте означает «ссылки нет», любой другой отказ — *GitError.
func (r *Repo) refExists(ctx context.Context, ref string) (bool, error) {
	res, err := r.hsGit(ctx, "show-ref", "--verify", "-q", ref)
	switch {
	case err == nil:
		return true, nil
	case res.ExitCode == 1 && ctx.Err() == nil:
		return false, nil
	}
	return false, hsErr("read HEAD", res, err)
}

// resolveHead проверяет, что HEAD указывает на существующий коммит, и
// возвращает короткий SHA этого коммита (rev-parse --short HEAD). Отказ
// rev-parse --verify (мусор в HEAD, ссылка на отсутствующий объект) —
// *GitError; Unborn из этой функции не выводится.
func (r *Repo) resolveHead(ctx context.Context) (string, error) {
	res, err := r.hsGit(ctx, "rev-parse", "--verify", "-q", "HEAD^{commit}")
	if err != nil {
		return "", hsErr("resolve HEAD", res, err)
	}
	short, err := r.hsGit(ctx, "rev-parse", "--short", "HEAD")
	if err != nil {
		return "", hsErr("resolve HEAD", short, err)
	}
	return strings.TrimSpace(string(short.Stdout)), nil
}

// statusCounts — числа записей рабочего дерева из porcelain-статуса: всего
// записей и из них отслеживаемых. Флаг --untracked-files=normal задан явно:
// настройка status.showUntrackedFiles в конфиге репозитория не влияет, новый
// каталог с файлами считается за одну запись. --no-optional-locks: git не
// берёт блокировку индекса на запись.
func (r *Repo) statusCounts(ctx context.Context) (changes, tracked int, err error) {
	res, err := r.hsGit(ctx, "--no-optional-locks", "status", "--porcelain=v1", "-z", "--untracked-files=normal")
	if err != nil {
		return 0, 0, hsErr("status", res, err)
	}
	changes, tracked = parsePorcelainZ(res.Stdout)
	return changes, tracked, nil
}

// parsePorcelainZ — чистый разбор вывода «status --porcelain=v1 -z»: записи
// разделены NUL, каждая начинается с трёх символов «XY путь». Запись «??» —
// неотслеживаемая (в Changes, не в Tracked), «!!» — игнорируемая (пропуск),
// прочие — отслеживаемые. В записях переименования/копирования (X или Y —
// «R»/«C») за путём следует ещё одна запись с исходным путём: она пропускается,
// пара считается за одну запись.
func parsePorcelainZ(out []byte) (changes, tracked int) {
	fields := strings.Split(string(out), "\x00")
	for i := 0; i < len(fields); i++ {
		rec := fields[i]
		if len(rec) < 3 {
			continue // пустой хвост после последнего NUL или неполная запись
		}
		x, y := rec[0], rec[1]
		switch {
		case x == '?' && y == '?': // неотслеживаемый файл или каталог
			changes++
		case x == '!' && y == '!': // игнорируемый — не ожидаем в выводе, пропускаем
			continue
		default:
			changes++
			tracked++
		}
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			i++ // следующий NUL-раздел — исходный путь переименования/копирования
		}
	}
	return changes, tracked
}
