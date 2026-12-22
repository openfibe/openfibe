package scheduler

import (
	"context"
	"io"
	"net/http"
	"sync"
)

// Transport удерживает место до завершения чтения ответа.
type Transport struct {
	Base    http.RoundTripper
	Acquire func(context.Context) (func(), error)
}

func (t Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	release, err := t.Acquire(req.Context())
	if err != nil {
		return nil, err
	}
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(req)
	if err != nil {
		release()
		return nil, err
	}
	resp.Body = &body{ReadCloser: resp.Body, release: sync.OnceFunc(release)}
	return resp, nil
}

type body struct {
	io.ReadCloser
	release func()
}

func (b *body) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		b.release()
	}
	return n, err
}
func (b *body) Close() error {
	defer b.release()
	return b.ReadCloser.Close()
}
