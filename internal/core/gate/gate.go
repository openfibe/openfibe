// Package gate реализует протокол RED -> GREEN (и regression),
// SHA-256 заморозку тестов (DQ_TEST_TAMPERED) и запуск команд проверки.
package gate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Mode задаёт режим проверки гейта.
type Mode string

const (
	ModeRedGreen   Mode = "red_green"
	ModeRegression Mode = "regression"
	ModeNone       Mode = "none"
)

// DQReason фиксирует причину дисквалификации кандидата.
type DQReason string

const (
	DQTestTampered DQReason = "DQ_TEST_TAMPERED"
	DQEmptyDiff    DQReason = "DQ_EMPTY_DIFF"
	// DQSandboxTainted — рабочая копия кандидата заражена git-метаданными
	// (design add-sandbox §13): кандидат дисквалифицирован, прогон продолжается.
	DQSandboxTainted DQReason = "DQ_SANDBOX_TAINTED"
	// DQWorkspaceLost — рабочая копия кандидата потеряна: каталог исчез или
	// лишён git-метаданных (design workspace-boundaries §3): кандидат
	// дисквалифицирован, прогон продолжается.
	DQWorkspaceLost DQReason = "DQ_WORKSPACE_LOST"
	// DQDiffFailed — рабочая копия кандидата цела, но снятие диффа отказало
	// (design candidate-diff-failure §3): кандидат дисквалифицирован,
	// прогон продолжается.
	DQDiffFailed DQReason = "DQ_DIFF_FAILED"
)

// Manifest хранит SHA-256 контрольные суммы всех замороженных тестовых файлов.
type Manifest struct {
	Hashes map[string]string `json:"hashes"`
}

// BuildManifest обходит dir и фиксирует SHA-256 всех *_test.go, файлов в testdata/**
// и явно переданных extraFrozen путей.
func BuildManifest(dir string, extraFrozen []string) (*Manifest, error) {
	return BuildManifestFor(dir, extraFrozen, nil, nil)
}

// BuildManifestFor — BuildManifest с правилом тестового файла набора
// (swarm-any-language): isTest == nil — правило Go; каталоги skip (пути от dir
// через '/', например node_modules) не обходятся — это зависимости, а не тесты.
func BuildManifestFor(dir string, extraFrozen []string, isTest func(slashed string) bool, skip []string) (*Manifest, error) {
	if isTest == nil {
		isTest = isFrozenTestPath
	}
	hashes := make(map[string]string)

	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		slashed := filepath.ToSlash(rel)
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == ".fibe" || slices.Contains(skip, slashed) {
				return filepath.SkipDir
			}
			return nil
		}
		if isTest(slashed) {
			sum, err := hashFile(path)
			if err != nil {
				return err
			}
			hashes[slashed] = sum
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk tests for the SHA-256 manifest: %w", err)
	}

	for _, extra := range extraFrozen {
		rel := filepath.ToSlash(filepath.Clean(extra))
		if filepath.IsAbs(extra) {
			r, err := filepath.Rel(dir, extra)
			if err != nil {
				return nil, fmt.Errorf("path %s is outside directory %s: %w", extra, dir, err)
			}
			rel = filepath.ToSlash(r)
		}
		full := filepath.Join(dir, filepath.FromSlash(rel))
		sum, err := hashFile(full)
		if err != nil {
			return nil, fmt.Errorf("hash frozen file %s: %w", rel, err)
		}
		hashes[rel] = sum
	}

	return &Manifest{Hashes: hashes}, nil
}

// VerifyManifest проверяет, что все файлы из базового манифеста остались на месте
// и не были изменены. Новые файлы *_test.go, не входившие в манифест, допускаются.
func VerifyManifest(dir string, m *Manifest) ([]string, error) {
	if m == nil {
		return nil, nil
	}
	var tampered []string
	for rel, expected := range m.Hashes {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		// Замороженный путь обязан быть обычным файлом (design
		// candidate-diff-failure §2): каталог, FIFO, нераскрываемая ссылка или
		// файл на месте каталога пути — изменённый тест, а не ошибка сверки.
		// Stat, а не Lstat: ссылка на файл с тем же содержимым допустима.
		fi, statErr := os.Stat(full)
		if statErr != nil {
			// Отказ по правам — закрытый каталог пути, ENAMETOOLONG — ссылка
			// с именем за предел: до файла не добраться, файл изменён.
			if errors.Is(statErr, os.ErrNotExist) || errors.Is(statErr, os.ErrPermission) || errors.Is(statErr, syscall.ENOTDIR) || errors.Is(statErr, syscall.ELOOP) || errors.Is(statErr, syscall.ENAMETOOLONG) {
				tampered = append(tampered, rel)
				continue
			}
			return nil, fmt.Errorf("check frozen file %s: %w", rel, statErr)
		}
		if !fi.Mode().IsRegular() {
			tampered = append(tampered, rel)
			continue
		}
		actual, err := hashFile(full)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				tampered = append(tampered, rel)
				continue
			}
			return nil, fmt.Errorf("check frozen file %s: %w", rel, err)
		}
		if actual != expected {
			tampered = append(tampered, rel)
		}
	}
	sort.Strings(tampered)
	return tampered, nil
}

func isFrozenTestPath(slashed string) bool {
	return strings.HasSuffix(slashed, "_test.go") || strings.Contains("/"+slashed+"/", "/testdata/")
}

func hashFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// Result содержит итог выполнения команды гейта.
type Result struct {
	Passed   bool          `json:"passed"`
	ExitCode int           `json:"exit_code"`
	TimedOut bool          `json:"timed_out"`
	Output   string        `json:"output"`
	Duration time.Duration `json:"duration"`
}

// Run запускает команду гейта через sh -c внутри dir на машине пользователя
// с таймаутом и изоляцией группы процессов.
func Run(ctx context.Context, dir, gateCmd string, timeout time.Duration) (Result, error) {
	return RunIn(ctx, nil, dir, gateCmd, timeout)
}

// RunIn запускает команду гейта в заданной среде исполнения (env.Run с
// «sh -c <команда>»); env == nil — машина пользователя (sandbox.Host).
// Ошибка, оборачивающая sandbox.ErrRuntime, — ошибка вызывающего (контейнер
// не запустился), а не красный результат, хотя код выхода может быть положительным.
func RunIn(ctx context.Context, env sandbox.Env, dir, gateCmd string, timeout time.Duration) (Result, error) {
	if strings.TrimSpace(gateCmd) == "" {
		return Result{}, errors.New("gate command is empty")
	}
	return RunCommand(ctx, env, dir, timeout, "sh", "-c", gateCmd)
}

// RunCommand выполняет команду без интерпретации её аргументов оболочкой.
func RunCommand(ctx context.Context, env sandbox.Env, dir string, timeout time.Duration, program string, args ...string) (Result, error) {
	if env == nil {
		env = sandbox.Host{}
	}
	runCtx := ctx
	var cancel context.CancelFunc
	if timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	pr, err := env.Run(runCtx, dir, program, args...)
	combined := string(pr.Stdout) + string(pr.Stderr)
	res := Result{
		Passed:   err == nil && pr.ExitCode == 0 && !pr.TimedOut,
		ExitCode: pr.ExitCode,
		TimedOut: pr.TimedOut,
		Output:   combined,
		Duration: pr.Duration,
	}
	// Заражение рабочей копии проверяется первым — до признака срока и до кода
	// выхода (design add-sandbox §13): гейт не превращает его ни в красный
	// результат, ни в истёкший срок, иначе git на машине запустился бы в копии.
	if err != nil && errors.Is(err, sandbox.ErrTainted) {
		return res, err
	}
	if pr.TimedOut {
		return res, nil
	}
	// Сбой песочницы важнее кода выхода: контейнер не запустился — ошибка, а не провал гейта.
	if err != nil && errors.Is(err, sandbox.ErrRuntime) {
		return res, err
	}
	// Отмена контекста важнее кода выхода: прерванный гейт — ошибка отмены, а не красный результат.
	if err != nil && errors.Is(err, context.Canceled) {
		return res, fmt.Errorf("gate interrupted: %w", err)
	}
	// Ненулевой код возврата команды гейта — штатный красный результат, не системная ошибка.
	if err != nil && pr.ExitCode > 0 {
		return res, nil
	}
	return res, err
}

// ErrGateTimeout — гейт не завершился до истечения срока.
var ErrGateTimeout = errors.New("gate timed out")

// timeoutGateError оформляет истёкший срок предполётного гейта: называет срок
// и способ его увеличить. Проверка стоит до разбора Passed, поэтому истёкший
// срок не выдаётся ни за RED, ни за красный базовый коммит.
func timeoutGateError(timeout time.Duration) error {
	return fmt.Errorf("preflight gate: %w after %s: raise --gate-timeout or gate_timeout_min", ErrGateTimeout, timeout)
}

// ErrBaseGreen — в режиме red_green гейт на базовом коммите зелёный: падающего теста нет.
// Вызывающий (run) распознаёт этот исход через errors.Is и запускает шаг test_author.
var ErrBaseGreen = errors.New("gate is already green on the base commit in red_green mode")

// Preflight проверяет инвариант базового коммита до старта кандидатов
// на машине пользователя.
func Preflight(ctx context.Context, dir string, mode Mode, gateCmd string, timeout time.Duration) (Result, error) {
	return PreflightIn(ctx, nil, dir, mode, gateCmd, timeout)
}

// PreflightIn проверяет инвариант базового коммита в заданной среде исполнения
// (env == nil — машина пользователя).
func PreflightIn(ctx context.Context, env sandbox.Env, dir string, mode Mode, gateCmd string, timeout time.Duration) (Result, error) {
	switch mode {
	case ModeRedGreen, "":
		res, err := RunIn(ctx, env, dir, gateCmd, timeout)
		if err != nil {
			return res, fmt.Errorf("run preflight gate: %w", err)
		}
		if ctx.Err() != nil {
			return res, fmt.Errorf("gate interrupted: %w", ctx.Err())
		}
		if res.TimedOut {
			return res, timeoutGateError(timeout)
		}
		if res.Passed {
			return res, fmt.Errorf("%w: a failing test or --gate-mode regression is required", ErrBaseGreen)
		}
		return res, nil
	case ModeRegression:
		res, err := RunIn(ctx, env, dir, gateCmd, timeout)
		if err != nil {
			return res, fmt.Errorf("run preflight gate: %w", err)
		}
		if ctx.Err() != nil {
			return res, fmt.Errorf("gate interrupted: %w", ctx.Err())
		}
		if res.TimedOut {
			return res, timeoutGateError(timeout)
		}
		if !res.Passed {
			return res, fmt.Errorf("base commit does not pass the gate in regression mode (exit=%d); output tail:\n%s", res.ExitCode, OutputTail(res.Output))
		}
		return res, nil
	case ModeNone:
		return Result{}, errors.New("best_of_n is not allowed with gate_mode=none: a runnable gate is required")
	default:
		return Result{}, fmt.Errorf("unknown gate mode: %q", mode)
	}
}

// tailBytes — сколько последних байт вывода гейта попадает в причину отказа.
const tailBytes = 2000

// OutputTail — последние 2000 байт вывода гейта, по границе символа UTF-8.
func OutputTail(s string) string {
	if len(s) <= tailBytes {
		return s
	}
	s = s[len(s)-tailBytes:]
	for len(s) > 0 && !utf8.RuneStart(s[0]) {
		s = s[1:]
	}
	return s
}
