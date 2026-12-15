// Package secrets хранит ключи API моделей (chat-any-model, design §2): связка
// ключей macOS или файл с правами 0600. Ключ привязан к адресу сервиса
// (config.Origin) и не попадает ни в аргументы процессов, ни в тексты ошибок.
package secrets

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/proc"
)

// Store — хранилище ключей по адресу сервиса.
type Store interface {
	// Get — ключ адреса; ok = false — ключа нет.
	Get(ctx context.Context, origin string) (key string, ok bool, err error)
	Set(ctx context.Context, origin, key string) error
	// Delete удаляет ключ; отсутствие ключа — не ошибка.
	Delete(ctx context.Context, origin string) error
}

// KeyGetter — узкий интерфейс хранилища ключей: ключ по адресу сервиса.
// Им пользуются диалог и нативный исполнитель.
type KeyGetter interface {
	Get(ctx context.Context, origin string) (key string, ok bool, err error)
}

// MaxKeyLen — наибольшая длина ключа.
const MaxKeyLen = 4096

// CheckKey: ключ — печатные ASCII без пробелов, кавычек и обратной косой черты.
// Так он безопасен в строке команды security -i и в YAML. Текст ошибки ключ не повторяет.
func CheckKey(key string) error {
	if key == "" {
		return errors.New("the API key is empty")
	}
	if len(key) > MaxKeyLen {
		return fmt.Errorf("the API key is longer than %d characters", MaxKeyLen)
	}
	for _, r := range key {
		if r <= ' ' || r > '~' || r == '"' || r == '\'' || r == '\\' {
			return errors.New("the API key has a space, a quote, a backslash or a character outside printable ASCII")
		}
	}
	return nil
}

// checkOrigin: адрес — уже приведённый config.Origin.
func checkOrigin(origin string) error {
	o, err := config.Origin(origin)
	if err != nil || o != origin {
		return fmt.Errorf("%q is not a service address of the form scheme://host[:port]", origin)
	}
	return nil
}

// Keychain — связка ключей macOS через программу security.
type Keychain struct {
	Program string // "" — /usr/bin/security
}

const (
	keychainService = "OpenFibe API key"
	keychainTimeout = 10 * time.Second
	// itemNotFound — код security, когда элемента нет.
	itemNotFound = 44
)

func (k Keychain) run(ctx context.Context, stdin []byte, args ...string) (proc.Result, error) {
	prog := k.Program
	if prog == "" {
		prog = "/usr/bin/security"
	}
	ctx, cancel := context.WithTimeout(ctx, keychainTimeout)
	defer cancel()
	res, err := proc.Run(ctx, "", nil, stdin, proc.DefaultGracePeriod, prog, args...)
	if res.TimedOut || ctx.Err() != nil {
		return res, errors.New("security did not answer in time")
	}
	// Ненулевой код — ответ security, его разбирает вызывающий.
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return res, fmt.Errorf("run security: %w", err)
	}
	return res, nil
}

// Get читает ключ; вывод security в ошибку не берётся: в нём мог бы быть ключ.
func (k Keychain) Get(ctx context.Context, origin string) (string, bool, error) {
	if err := checkOrigin(origin); err != nil {
		return "", false, err
	}
	res, err := k.run(ctx, nil, "find-generic-password", "-s", keychainService, "-a", origin, "-w")
	if err != nil {
		return "", false, fmt.Errorf("read API key for %s: %w", origin, err)
	}
	switch res.ExitCode {
	case 0:
		key := strings.TrimRight(string(res.Stdout), "\r\n")
		return key, key != "", nil
	case itemNotFound:
		return "", false, nil
	}
	return "", false, fmt.Errorf("read API key for %s: security exited with code %d", origin, res.ExitCode)
}

// Set записывает ключ: строка команды идёт в stdin security -i, а не аргументом.
func (k Keychain) Set(ctx context.Context, origin, key string) error {
	if err := checkOrigin(origin); err != nil {
		return err
	}
	if err := CheckKey(key); err != nil {
		return err
	}
	line := fmt.Sprintf("add-generic-password -U -s %q -a %q -w %q\n", keychainService, origin, key)
	res, err := k.run(ctx, []byte(line), "-i")
	if err != nil {
		return fmt.Errorf("save API key for %s: %w", origin, err)
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("save API key for %s: security exited with code %d", origin, res.ExitCode)
	}
	return nil
}

// Delete удаляет ключ.
func (k Keychain) Delete(ctx context.Context, origin string) error {
	if err := checkOrigin(origin); err != nil {
		return err
	}
	res, err := k.run(ctx, nil, "delete-generic-password", "-s", keychainService, "-a", origin)
	if err != nil {
		return fmt.Errorf("delete API key for %s: %w", origin, err)
	}
	if res.ExitCode != 0 && res.ExitCode != itemNotFound {
		return fmt.Errorf("delete API key for %s: security exited with code %d", origin, res.ExitCode)
	}
	return nil
}

// File — ключи в YAML-файле «адрес: ключ» с правами 0600.
type File struct {
	Path string
}

func (f File) read() (map[string]string, error) {
	fi, err := os.Stat(f.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read API keys: %w", err)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("read API keys: %s is readable by other users, its mode must be 0600", f.Path)
	}
	data, err := os.ReadFile(f.Path)
	if err != nil {
		return nil, fmt.Errorf("read API keys: %w", err)
	}
	keys := map[string]string{}
	if err := yaml.Unmarshal(data, &keys); err != nil {
		// Текст разбора может процитировать ключ.
		return nil, fmt.Errorf("read API keys: %s is not a YAML map of addresses to keys", f.Path)
	}
	if keys == nil {
		keys = map[string]string{}
	}
	return keys, nil
}

func (f File) write(keys map[string]string) error {
	data, err := yaml.Marshal(keys)
	if err != nil {
		return fmt.Errorf("write API keys: %w", err)
	}
	dir := filepath.Dir(f.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("write API keys: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".api-keys-*")
	if err != nil {
		return fmt.Errorf("write API keys: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write API keys: %w", err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write API keys: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write API keys: %w", err)
	}
	if err := os.Rename(tmp.Name(), f.Path); err != nil {
		return fmt.Errorf("write API keys: %w", err)
	}
	return nil
}

// Get читает ключ адреса.
func (f File) Get(_ context.Context, origin string) (string, bool, error) {
	if err := checkOrigin(origin); err != nil {
		return "", false, err
	}
	keys, err := f.read()
	if err != nil {
		return "", false, err
	}
	key, ok := keys[origin]
	return key, ok && key != "", nil
}

// Set записывает ключ адреса.
func (f File) Set(_ context.Context, origin, key string) error {
	if err := checkOrigin(origin); err != nil {
		return err
	}
	if err := CheckKey(key); err != nil {
		return err
	}
	keys, err := f.read()
	if err != nil {
		return err
	}
	keys[origin] = key
	return f.write(keys)
}

// Delete удаляет ключ адреса.
func (f File) Delete(_ context.Context, origin string) error {
	if err := checkOrigin(origin); err != nil {
		return err
	}
	keys, err := f.read()
	if err != nil {
		return err
	}
	if _, ok := keys[origin]; !ok {
		return nil
	}
	delete(keys, origin)
	return f.write(keys)
}

// Default — хранилище ключей системы goos (advisory-reviewers §4): связка ключей
// на macOS, файл api-keys.yaml с правами 0600 в каталоге конфига — на прочих.
func Default(goos, globalDir string) Store {
	if goos == "darwin" {
		return Keychain{Program: "/usr/bin/security"}
	}
	return File{Path: filepath.Join(globalDir, "api-keys.yaml")}
}

// ProfileKey — ключ профиля kind api из хранилища keys (nil допустимо); второй
// результат — почему профиль не может идти: платному без ключа причина называется
// адрес сервиса, бесплатному (свой сервер) ключ не обязателен.
func ProfileKey(ctx context.Context, keys KeyGetter, p config.Profile) (key, reason string) {
	if strings.TrimSpace(p.BaseURL) == "" || strings.TrimSpace(p.Model) == "" {
		return "", "the profile has no base_url or model"
	}
	origin, err := config.Origin(p.BaseURL)
	if err != nil {
		return "", "the profile base_url: " + err.Error()
	}
	if keys != nil {
		k, ok, err := keys.Get(ctx, origin)
		if err != nil {
			return "", err.Error()
		}
		if ok {
			return k, ""
		}
	}
	if p.Lane == config.LanePaid {
		return "", fmt.Sprintf("no API key is saved for %s; add it in Settings → Models", origin)
	}
	return "", ""
}
