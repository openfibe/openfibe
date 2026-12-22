package scheduler

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"

	"github.com/openfibe/openfibe/internal/core/config"
)

// Proxy ограничивает генерации одного дочернего процесса.
func (s *Session) Proxy(ctx context.Context, prof config.Profile, role string) (string, func(), error) {
	up, err := url.Parse(prof.BaseURL)
	if err != nil || up.Host == "" || (up.Scheme != "http" && up.Scheme != "https") {
		return "", nil, fmt.Errorf("start model proxy: invalid stand address")
	}
	up.RawPath = strings.TrimRight(up.EscapedPath(), "/")
	up.Path, _ = url.PathUnescape(up.RawPath)
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", nil, fmt.Errorf("listen for model requests: %w", err)
	}
	prefix := "/" + rand.Text()
	life, cancel := context.WithCancel(ctx)
	direct := &http.Transport{}
	limited := s.Transport(prof, role, direct)
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Path = strings.TrimPrefix(pr.In.URL.Path, prefix)
			pr.Out.URL.RawPath = ""
			pr.SetURL(up)
		},
		ModifyResponse: func(res *http.Response) error {
			if res.StatusCode >= 300 && res.StatusCode < 400 {
				return fmt.Errorf("reject model redirect")
			}
			return nil
		},
		Transport: limited, FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) { http.Error(w, "model request failed", 502) },
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	closed := false
	srv := &http.Server{BaseContext: func(net.Listener) context.Context { return life }, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if closed {
			mu.Unlock()
			return
		}
		wg.Add(1)
		mu.Unlock()
		defer wg.Done()
		path := strings.TrimPrefix(r.URL.Path, prefix)
		if r.Method != "POST" || path == r.URL.Path || (path != "/v1/messages" && path != "/v1/messages/count_tokens") {
			http.NotFound(w, r)
			return
		}
		if path == "/v1/messages/count_tokens" {
			plain := *proxy
			plain.Transport = direct
			plain.ServeHTTP(w, r)
			return
		}
		// После чтения тела net/http отслеживает разрыв, пока запрос ждёт места.
		data, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read model request", 400)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
		proxy.ServeHTTP(w, r)
	})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := srv.Serve(l); err != nil && err != http.ErrServerClosed {
			cancel()
		}
	}()
	return "http://" + l.Addr().String() + prefix, func() {
		mu.Lock()
		closed = true
		mu.Unlock()
		cancel()
		srv.Close()
		<-done
		wg.Wait()
		direct.CloseIdleConnections()
	}, nil
}
