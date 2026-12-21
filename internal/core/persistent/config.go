// Package persistent связывает локальный процесс MCP с подтверждённым диалогом.
package persistent

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"

	"github.com/pelletier/go-toml/v2"
	"golang.org/x/sys/unix"
)

const serverName = "openfibe_remote"

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func block(exe string) string {
	q, _ := json.Marshal(exe)
	return "\n[mcp_servers." + serverName + "]\ncommand = " + string(q) + "\nargs = [\"--openfibe-mcp\"]\ntool_timeout_sec = 3600\n"
}

func readConfig(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("check the Codex configuration file")
	}
	return os.ReadFile(path)
}

func entry(b []byte) (any, error) {
	var v struct {
		Servers map[string]any `toml:"mcp_servers"`
	}
	if err := toml.Unmarshal(b, &v); err != nil {
		return nil, errors.New("check Codex TOML syntax")
	}
	return v.Servers[serverName], nil
}

var errConflict = errors.New("check Codex settings: openfibe_remote is occupied or the configuration has changed")

// При удалении сохраняем границу строк и сверяем все остальные ключи.
func withoutBlock(b []byte, snippet string) ([]byte, error) {
	if snippet == "" || bytes.Count(b, []byte(snippet)) != 1 {
		return nil, errConflict
	}
	left, right, _ := bytes.Cut(b, []byte(snippet))
	out := bytes.Clone(left)
	if len(left) > 0 && left[len(left)-1] != '\n' && len(right) > 0 {
		out = append(out, '\n')
	}
	out = append(out, right...)
	before, after := map[string]any{}, map[string]any{}
	if toml.Unmarshal(b, &before) != nil || toml.Unmarshal(out, &after) != nil {
		return nil, errConflict
	}
	servers, ok := before["mcp_servers"].(map[string]any)
	want, e := entry([]byte(snippet))
	if !ok || e != nil || want == nil || !reflect.DeepEqual(servers[serverName], want) {
		return nil, errConflict
	}
	delete(servers, serverName)
	if _, ok = after["mcp_servers"]; !ok && len(servers) == 0 {
		delete(before, "mcp_servers")
	}
	if !reflect.DeepEqual(before, after) {
		return nil, errConflict
	}
	return out, nil
}
func owned(b []byte, snippet string) bool { _, e := withoutBlock(b, snippet); return e == nil }

func replace(path string, data []byte, commit func(string) (bool, error)) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".openfibe-*")
	if err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			os.Remove(f.Name())
		}
	}()
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	if commit == nil {
		err = os.Rename(f.Name(), path)
	} else {
		keep, err = commit(f.Name())
	}
	if err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

func (s *Service) patch(before, after []byte) error {
	if _, err := entry(after); err != nil {
		return err
	}
	f, e := os.Open(s.config)
	if e == nil {
		defer f.Close()
		if e = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); e != nil {
			return fmt.Errorf("lock Codex settings: %w", e)
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return fmt.Errorf("open Codex settings: %w", safeError(e))
	}
	err := replace(s.config, after, func(tmp string) (bool, error) {
		if f == nil {
			if before != nil {
				return false, errConflict
			}
			return false, os.Link(tmp, s.config)
		}
		return exchangeConfig(tmp, s.config, before, after)
	})
	if err != nil {
		return fmt.Errorf("update Codex settings: %w", safeError(err))
	}
	return nil
}

// Сохраняем причину без пути к файлу в сообщении диагностики.
func safeError(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	var link *os.LinkError
	if errors.As(err, &link) {
		return link.Err
	}
	return err
}

// Обмен оставляет вытесненную версию под временным именем даже при чужом rename.
// При повторном конфликте сохраняем обе пользовательские версии.
func exchangeConfig(tmp, path string, before, after []byte) (bool, error) {
	if now, e := readConfig(path); e != nil || !bytes.Equal(now, before) {
		return false, errConflict
	}
	if e := swap(tmp, path); e != nil {
		return false, e
	}
	displaced, e := readConfig(tmp)
	if e == nil && displaced != nil && bytes.Equal(displaced, before) {
		return false, nil
	}
	return undoExchange(tmp, path, after)
}
func undoExchange(tmp, path string, after []byte) (bool, error) {
	conflict := errors.New("check concurrent edits in config.toml and the adjacent .openfibe-* backup")
	if now, e := readConfig(path); e != nil || !bytes.Equal(now, after) {
		return true, conflict
	}
	if e := swap(tmp, path); e != nil {
		return true, errors.Join(conflict, e)
	}
	if displaced, e := readConfig(tmp); e != nil || !bytes.Equal(displaced, after) {
		return true, conflict
	}
	return false, errConflict
}
