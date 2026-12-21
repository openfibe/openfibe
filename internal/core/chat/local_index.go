package chat

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

// В index.lock публикуем уже записанный идентификатор операции одной ссылкой.
type localIndex struct {
	marker, lock string
	pending      bool
}

func indexPaths(ctx context.Context, root, exchange string) (localIndex, error) {
	if filepath.Base(exchange) != exchange || !strings.HasPrefix(exchange, "local-apply-") {
		return localIndex{}, errors.New("invalid local exchange name")
	}
	dir, err := gitOut(ctx, root, nil, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return localIndex{}, err
	}
	path := strings.TrimSuffix(string(dir), "\n")
	if !filepath.IsAbs(path) {
		return localIndex{}, errors.New("invalid Git directory")
	}
	return localIndex{marker: "OpenFibe " + exchange, lock: filepath.Join(path, "index.lock")}, nil
}

func (p localIndex) release() error {
	info, err := os.Lstat(p.lock)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != int64(len(p.marker)) {
		return nil
	}
	data, err := os.ReadFile(p.lock)
	if err != nil {
		return err
	}
	if string(data) != p.marker {
		return nil
	}
	return os.Remove(p.lock)
}

func (s *Service) releasePending(ctx context.Context, id string, a *history.LocalAttempt) error {
	if !a.IndexPending {
		return nil
	}
	x, e := s.execution(ctx, id, 0, a.ApplyMessage)
	if e != nil {
		return e
	}
	p, e := indexPaths(ctx, x.Repo, a.ExchangeDir)
	if e != nil {
		return e
	}
	if e = p.release(); e != nil {
		return fmt.Errorf("release local index: %w", e)
	}
	a.IndexPending = false
	return nil
}

// Незаконченная запись во временном файле не занимает блокировку Git.
func (p localIndex) acquire(write func(io.Writer, string) (int, error)) (err error) {
	file, e := os.CreateTemp(filepath.Dir(p.lock), "fibe-index-")
	if e != nil {
		return e
	}
	defer func() {
		if e := os.Remove(file.Name()); e != nil {
			err = errors.Join(err, e)
		}
	}()
	n, e := write(file, p.marker)
	if e == nil && n != len(p.marker) {
		e = io.ErrShortWrite
	}
	if e == nil {
		e = file.Sync()
	}
	if e = errors.Join(e, file.Close()); e != nil {
		return e
	}
	return os.Link(file.Name(), p.lock)
}

func guardLocalIndex(ctx context.Context, root, exchange, base string) (localIndex, error) {
	p, err := indexPaths(ctx, root, exchange)
	if err != nil {
		return p, err
	}
	if err = p.acquire(io.WriteString); err != nil {
		p.pending = !errors.Is(err, os.ErrExist)
		return p, fmt.Errorf("lock local index: %w", err)
	}
	if err = gitx.CheckRecoveryIndex(ctx, root); err == nil && userHead(ctx, root) != base {
		err = errors.New("local base changed")
	}
	if err != nil {
		e := p.release()
		p.pending = e != nil
		return p, errors.Join(err, e)
	}
	return p, nil
}
