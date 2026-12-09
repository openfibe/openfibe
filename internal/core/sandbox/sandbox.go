// Package sandbox описывает среду исполнения кода кандидата: машина
// пользователя (Host) или одноразовый контейнер без сети (Container, design add-sandbox §1–§4).
package sandbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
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

// Host — машина пользователя: proc.Run без изменений, Check всегда nil.
type Host struct{}

// Run исполняет команду на машине пользователя через proc.Run.
func (Host) Run(ctx context.Context, dir, name string, args ...string) (proc.Result, error) {
	return proc.Run(ctx, dir, nil, nil, proc.DefaultGracePeriod, name, args...)
}

// Check на машине пользователя проверять нечего.
func (Host) Check(context.Context) error { return nil }

// Info у машины пользователя — нулевое значение.
func (Host) Info() Info { return Info{} }

// ErrRuntime — контейнер не запустился (код 125 рантайма): это ошибка
// вызывающего, а не результат команды кандидата.
var ErrRuntime = errors.New("песочница: контейнер не запустился")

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
}

// Container — одноразовый контейнер docker/podman без сети: каждый Run —
// отдельный контейнер с --rm (design §2).
type Container struct {
	runtime    string
	image      string
	modCache   string
	buildCache string
	uid        int
	gid        int
	exec       func(ctx context.Context, name string, args ...string) (proc.Result, error)
}

// NewContainer валидирует настройки и создаёт контейнерную среду.
// Пустой Runtime — docker; неизвестный рантайм, пустой Image или BuildCache — ошибка.
func NewContainer(opts Options) (*Container, error) {
	runtime := opts.Runtime
	if runtime == "" {
		runtime = "docker"
	}
	if runtime != "docker" && runtime != "podman" {
		return nil, fmt.Errorf("песочница: неизвестный рантайм %q (допустимы docker, podman)", runtime)
	}
	if strings.TrimSpace(opts.Image) == "" {
		return nil, errors.New("песочница: не задан образ контейнера (sandbox.image)")
	}
	if strings.TrimSpace(opts.BuildCache) == "" {
		return nil, errors.New("песочница: не задан каталог кэша сборки песочницы")
	}
	exec := opts.Exec
	if exec == nil {
		exec = func(ctx context.Context, name string, args ...string) (proc.Result, error) {
			return proc.Run(ctx, "", nil, nil, proc.DefaultGracePeriod, name, args...)
		}
	}
	return &Container{
		runtime:    runtime,
		image:      opts.Image,
		modCache:   opts.ModCache,
		buildCache: opts.BuildCache,
		uid:        opts.UID,
		gid:        opts.GID,
		exec:       exec,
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
		return "", fmt.Errorf("песочница: генерация имени контейнера: %w", err)
	}
	return "fibe-" + hex.EncodeToString(b), nil
}

// nameFlagIndex — позиция значения --name в аргументах команды:
// runArgs всегда начинает с "run --rm --name <имя>".
const nameFlagIndex = 3

// runArgs собирает аргументы команды рантайма по порядку design §2.
func (c *Container) runArgs(dir, name string, args []string) ([]string, error) {
	cname, err := containerName()
	if err != nil {
		return nil, err
	}
	out := []string{
		"run",
		"--rm",
		"--name", cname,
		"--label", "fibe.sandbox=1",
		"--network", "none",
		"--pull", "never",
		"--init",
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--pids-limit", "4096",
		"--user", fmt.Sprintf("%d:%d", c.uid, c.gid),
	}
	if c.runtime == "podman" {
		out = append(out, "--userns", "keep-id")
	}
	out = append(out,
		"--workdir", dir,
		// Рабочая копия монтируется по своему же пути: пути в выводе компилятора
		// и абсолютные пути агента совпадают с путями на машине.
		"-v", dir+":"+dir,
	)
	if c.modCache != "" {
		out = append(out, "-v", c.modCache+":/go/pkg/mod:ro")
	}
	out = append(out,
		"-v", c.buildCache+":/gocache",
		// Окружение хоста не передаётся: только перечисленные переменные.
		"-e", "HOME=/tmp",
		"-e", "GOCACHE=/gocache",
		"-e", "GOMODCACHE=/go/pkg/mod",
		"-e", "GOPROXY=off",
		"-e", "GOFLAGS=-buildvcs=false",
		"-e", "GOTOOLCHAIN=local",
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
	rargs, err := c.runArgs(dir, name, args)
	if err != nil {
		return proc.Result{}, err
	}
	cname := rargs[nameFlagIndex]
	res, runErr := c.exec(ctx, c.runtime, rargs...)
	// Снятие контейнера при отмене или истёкшем сроке: штатный --rm уже удалил контейнер.
	if ctx.Err() != nil || res.TimedOut {
		c.removeContainer(cname)
		if ctxErr := ctx.Err(); ctxErr != nil {
			// Ошибка Exec на отменённом или истёкшем контексте — ошибка контекста,
			// а не сбой рантайма: отмена не выдаётся за ErrRuntime.
			if runErr == nil {
				runErr = ctxErr
			}
		}
	}
	// Код 125 — рантайм не запустил контейнер (docker run и podman run сообщают так):
	// это ошибка ErrRuntime, а не результат команды кандидата. Коды 126 и 127 —
	// результат команды, как у sh.
	if res.ExitCode == 125 && ctx.Err() == nil && !res.TimedOut {
		stderr := strings.TrimSpace(string(res.Stderr))
		if stderr == "" {
			return res, fmt.Errorf("%w: рантайм %s вернул код 125", ErrRuntime, c.runtime)
		}
		return res, fmt.Errorf("%w: %s", ErrRuntime, stderr)
	}
	return res, runErr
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
		detail = fmt.Sprintf("код выхода %d", res.ExitCode)
	}
	return fmt.Errorf("песочница: образ %s недоступен (%s); выполните %s pull %s", c.image, detail, c.runtime, c.image)
}
