package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// WorktreeOps — зависимость создания рабочих копий: проверка имени ветки и
// создание связанной копии под новой веткой.
type WorktreeOps interface {
	CheckBranchName(ctx context.Context, dir, name string) error
	AddWorktreeBranch(ctx context.Context, dir, wtDir, branch, from string) error
}

// worktreeOpsImpl — реализация поверх gitx; locks может быть nil.
type worktreeOpsImpl struct {
	locks *gitx.WorktreeLocks
}

// NewWorktreeOps создаёт WorktreeOps поверх gitx с общим реестром мьютексов
// worktree; locks может быть nil.
func NewWorktreeOps(locks *gitx.WorktreeLocks) WorktreeOps {
	return &worktreeOpsImpl{locks: locks}
}

func (w *worktreeOpsImpl) CheckBranchName(ctx context.Context, dir, name string) error {
	return gitx.NewRepoShared(dir, w.locks).CheckBranchName(ctx, name)
}

func (w *worktreeOpsImpl) AddWorktreeBranch(ctx context.Context, dir, wtDir, branch, from string) error {
	return gitx.NewRepoShared(dir, w.locks).AddWorktreeBranch(ctx, wtDir, branch, from)
}

// WithWorktreeOps задаёт необязательную зависимость WorktreeOps; возвращает s.
func (s *Service) WithWorktreeOps(o WorktreeOps) *Service {
	s.worktrees = o
	return s
}

// Created — результат создания рабочей копии: Path — каталог новой копии;
// Warning — пропуск копирования конфига (Kind config_copy_skipped) или nil.
type Created struct {
	Path    string
	Warning *Warning
}

// Причины пропуска копирования конфига.
const (
	reasonUnsafePath = "unsafe_path"
	reasonDestExists = "dest_exists"
	reasonIOError    = "io_error"
)

// configRelPath — путь необязаемого конфига внутри копии проекта.
const configRelPath = ".fibe/profiles.yaml"

// WorktreeDir — путь копии для ветки: под <каталог>/<имя основной копии>
// .worktrees/, где "/" в имени ветки заменена на "-".
func WorktreeDir(mainPath, branch string) string {
	return filepath.Join(filepath.Dir(mainPath), filepath.Base(mainPath)+".worktrees",
		strings.ReplaceAll(branch, "/", "-"))
}

// CreateWorktree создаёт связанную копию с новой веткой от коммита from и
// безопасно копирует необязаемый конфиг; отказ — *Refusal, сбой копирования
// конфига в ошибку не оборачивается.
func (s *Service) CreateWorktree(ctx context.Context, dir, branch, from string) (Created, error) {
	if s.worktrees == nil {
		return Created{}, fmt.Errorf("worktree operations are not configured")
	}
	ov, err := s.Overview(ctx, dir)
	if err != nil {
		return Created{}, err
	}
	if ov.Availability != Available {
		return Created{}, &Refusal{Kind: RefusalGitFailed, Err: fmt.Errorf("project is not available: %s", ov.Availability)}
	}
	// Основная копия — запись с Main=true; цель считается от её пути.
	main := ""
	mainFound := false
	for _, w := range ov.Worktrees {
		if w.Main {
			main, mainFound = w.Path, true
			break
		}
	}
	if !mainFound {
		return Created{}, gitFailed(fmt.Errorf("main worktree not found"))
	}
	// Недопустимое имя и сбой git различаются, как в branchAction.
	if err := s.worktrees.CheckBranchName(ctx, dir, branch); err != nil {
		return Created{}, branchGitRefusal(err)
	}
	for _, b := range ov.Branches {
		if b.Name == branch {
			return Created{}, &Refusal{Kind: RefusalBranchExists, Err: fmt.Errorf("branch %q already exists", branch)}
		}
	}
	fromFound := false
	for _, b := range ov.Branches {
		if b.Name == from {
			fromFound = true
			break
		}
	}
	if !fromFound {
		return Created{}, &Refusal{Kind: RefusalBranchMissing, Err: fmt.Errorf("branch %q does not exist", from)}
	}
	target := WorktreeDir(main, branch)
	if _, lErr := os.Lstat(target); lErr == nil {
		return Created{}, &Refusal{Kind: RefusalDirExists, Path: target}
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return Created{}, fmt.Errorf("create worktrees directory: %w", err)
	}
	if err := s.worktrees.AddWorktreeBranch(ctx, dir, target, branch, from); err != nil {
		return Created{}, branchGitRefusal(err)
	}
	created := Created{Path: target}
	// Сбой копирования конфига копию не отменяет: только предупреждение.
	if reason := s.copyFibeConfig(ctx, main, target, from); reason != "" {
		created.Warning = &Warning{
			Kind:   WarningConfigCopySkipped,
			Path:   filepath.Join(target, ".fibe", "profiles.yaml"),
			Reason: reason,
		}
	}
	return created, nil
}

// copyFibeConfig копирует необязаемый конфиг из основной копии в новую без
// следования симлинкам: возвращает причину пропуска («» — скопировано или
// пропуск молчаливый).
func (s *Service) copyFibeConfig(ctx context.Context, mainPath, target, from string) string {
	fibeDir := filepath.Join(mainPath, ".fibe")
	srcFile := filepath.Join(fibeDir, "profiles.yaml")
	// Источника нет — молчаливый пропуск.
	fi, err := os.Lstat(fibeDir)
	switch {
	case err != nil && os.IsNotExist(err):
		return ""
	case err != nil:
		return reasonIOError
	case fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir():
		return reasonUnsafePath
	}
	fi, err = os.Lstat(srcFile)
	switch {
	case err != nil && os.IsNotExist(err):
		return ""
	case err != nil:
		return reasonIOError
	case fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular():
		return reasonUnsafePath
	}
	// Отслеживаемый конфиг принесёт git — пропуск молчаливый; проверки
	// best-effort: ненулевой код выхода трактуем как «не отслеживается».
	if _, err := gitx.Run(ctx, mainPath, nil, nil, "ls-files", "--error-unmatch", "--", configRelPath); err == nil {
		return ""
	}
	if _, err := gitx.Run(ctx, target, nil, nil, "ls-files", "--error-unmatch", "--", configRelPath); err == nil {
		return ""
	}
	if _, err := gitx.Run(ctx, mainPath, nil, nil, "cat-file", "-e", "refs/heads/"+from+":"+configRelPath); err == nil {
		return ""
	}
	// Источник и назначение открываются цепочкой openat от дескриптора корня
	// с O_NOFOLLOW на каждом компоненте (.fibe и сам файл). Каждый дескриптор
	// сразу оборачивается в *os.File и закрывается только через него: двойное
	// закрытие (syscall.Close и финализатор os.File) закрыло бы чужой
	// дескриптор с тем же номером.
	srcRoot, err := openDirFd(mainPath, false)
	if err != nil {
		return reasonIOError
	}
	defer srcRoot.Close()
	srcFibe, err := openAtDir(srcRoot, ".fibe")
	switch {
	case errors.Is(err, syscall.ENOENT):
		return ""
	case err != nil:
		return classifyNoFollow(err)
	}
	defer srcFibe.Close()
	src, err := openAtFile(srcFibe, "profiles.yaml", syscall.O_RDONLY, 0)
	switch {
	case errors.Is(err, syscall.ENOENT):
		return ""
	case err != nil:
		return classifyNoFollow(err)
	}
	defer src.Close()
	if sfi, sErr := src.Stat(); sErr != nil {
		return reasonIOError
	} else if !sfi.Mode().IsRegular() {
		return reasonUnsafePath
	}

	// Назначение: .fibe создаётся, если его нет; ссылка или не каталог —
	// unsafe_path; существующий файл никогда не меняется (O_EXCL).
	dstRoot, err := openDirFd(target, true)
	if err != nil {
		return classifyNoFollow(err)
	}
	defer dstRoot.Close()
	if mErr := unix.Mkdirat(int(dstRoot.Fd()), ".fibe", 0o755); mErr != nil && !errors.Is(mErr, syscall.EEXIST) {
		return reasonIOError
	}
	dstFibe, err := openAtDir(dstRoot, ".fibe")
	if err != nil {
		return classifyNoFollow(err)
	}
	defer dstFibe.Close()
	dst, err := openAtFile(dstFibe, "profiles.yaml",
		syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL, 0o600)
	switch {
	case errors.Is(err, syscall.EEXIST):
		return reasonDestExists
	case err != nil:
		return classifyNoFollow(err)
	}
	destFile := filepath.Join(target, ".fibe", "profiles.yaml")
	// Режим выставляется явно: umask вызывающего не должен его портить.
	if cErr := dst.Chmod(0o600); cErr != nil {
		dst.Close()
		os.Remove(destFile)
		return reasonIOError
	}
	if _, cErr := io.Copy(dst, src); cErr != nil {
		dst.Close()
		// Файл создан этим вызовом: убираем, чтобы не оставить хвост.
		os.Remove(destFile)
		return reasonIOError
	}
	if cErr := dst.Close(); cErr != nil {
		os.Remove(destFile)
		return reasonIOError
	}
	return ""
}

// openDirFd открывает каталог dir; noFollow — отказ, если dir сам ссылка.
func openDirFd(dir string, noFollow bool) (*os.File, error) {
	flags := syscall.O_RDONLY | syscall.O_DIRECTORY | syscall.O_CLOEXEC
	if noFollow {
		flags |= syscall.O_NOFOLLOW
	}
	fd, err := syscall.Open(dir, flags, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), dir), nil
}

// openAtDir открывает подкаталог name каталога parent без перехода по ссылке.
func openAtDir(parent *os.File, name string) (*os.File, error) {
	fd, err := unix.Openat(int(parent.Fd()), name,
		syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

// openAtFile открывает файл name каталога parent без перехода по ссылке.
func openAtFile(parent *os.File, name string, flags int, perm uint32) (*os.File, error) {
	fd, err := unix.Openat(int(parent.Fd()), name, flags|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, perm)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

// classifyNoFollow — причина пропуска для сбоя открытия с O_NOFOLLOW:
// симлинковый компонент пути — unsafe_path, прочее — io_error.
func classifyNoFollow(err error) string {
	if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENOTDIR) {
		return reasonUnsafePath
	}
	return reasonIOError
}
