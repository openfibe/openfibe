package scheduler

import (
	"context"
	"github.com/openfibe/openfibe/internal/core/proc"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
)

func TestProfilesAndHistory(t *testing.T) {
	p := NewPool()
	_, a := p.Start(t.Context(), "a", nil)
	_, b := p.Start(t.Context(), "b", nil)
	defer b.Close()
	prof := config.Profile{Kind: config.KindLocalStand, BaseURL: "http://LOCAL:080/", OptimalJobs: 4, Models: map[string]config.StandModel{"old": {OptimalJobs: 2}}}
	old := b.Probe(prof)
	b.Probe(prof)("new")
	old("old")
	prof.BaseURL = "http://local"
	prof.OptimalJobs = 1
	a.Probe(prof)("new")
	a.Close()
	history := b.History()
	if len(history) != 3 || history[0].Limit != 4 || history[1].Limit != 1 || history[2].Limit != 4 {
		t.Fatalf("%+v", history)
	}
	if b.Transport(config.Profile{Kind: config.KindAPI}, "paid", nil) != nil {
		t.Fatal("paid request scheduled")
	}
}

func TestProxyChild(t *testing.T) {
	addr := os.Getenv("FIBE_TEST_PROXY_CHILD")
	if addr == "" {
		return
	}
	for range 2 {
		res, err := http.Post(addr+"/v1/messages", "application/json", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || string(data) != "ok" {
			t.Fatal(err, string(data))
		}
	}
}

func TestProxyAndDirectShareSlot(t *testing.T) {
	started := make(chan struct{}, 2)
	next := make(chan struct{}, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/messages" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		started <- struct{}{}
		select {
		case <-next:
		case <-r.Context().Done():
			return
		}
		io.WriteString(w, "ok")
	}))
	defer server.Close()
	prof := config.Profile{Kind: config.KindLocalStand, BaseURL: server.URL + "/api//"}
	p := NewPool()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, a := p.Start(ctx, "a", nil)
	defer a.Close()
	waiting := make(chan struct{}, 1)
	_, b := p.Start(ctx, "b", func(v Sample) {
		if v.State == "waiting" {
			waiting <- struct{}{}
		}
	})
	defer b.Close()
	addr, stop, err := a.Proxy(ctx, prof, "cli")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	res, err := http.Post(addr+"/unknown", "text/plain", nil)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 404 {
		t.Fatal(res.StatusCode)
	}
	child := make(chan proc.Result, 1)
	go func() {
		result, err := proc.Run(ctx, "", append(os.Environ(), "FIBE_TEST_PROXY_CHILD="+addr), nil, time.Second, os.Args[0], "-test.run=^TestProxyChild$")
		if err != nil {
			t.Error(err)
		}
		child <- result
	}()
	select {
	case <-started:
	case result := <-child:
		t.Fatal(string(result.Stdout), string(result.Stderr))
	}
	granted := make(chan struct{})
	finish := make(chan struct{})
	done := make(chan error)
	tr := b.Transport(prof, "native", fakeHTTP(func(r *http.Request) (*http.Response, error) {
		close(granted)
		<-finish
		return &http.Response{Body: io.NopCloser(strings.NewReader("ok"))}, nil
	}))
	go func() {
		req, _ := http.NewRequestWithContext(ctx, "POST", prof.BaseURL, nil)
		res, err := tr.RoundTrip(req)
		if err == nil {
			err = res.Body.Close()
		}
		done <- err
	}()
	<-waiting
	next <- struct{}{}
	<-granted
	if len(started) != 0 {
		t.Fatal("overlap")
	}
	close(finish)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	<-started
	next <- struct{}{}
	if result := <-child; result.ExitCode != 0 {
		t.Fatal(string(result.Stdout), string(result.Stderr))
	}
	last := b.History()
	if v := last[len(last)-1]; v.Active != 0 || v.Waiting != 0 {
		t.Fatal(v)
	}
}

func TestProxyStreamDisconnect(t *testing.T) {
	ctx := t.Context()
	p := NewPool()
	_, s := p.Start(ctx, "a", nil)
	defer s.Close()
	if _, _, err := s.Proxy(ctx, config.Profile{BaseURL: "bad"}, "cli"); err == nil {
		t.Fatal("invalid address accepted")
	}
	disconnected := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: hello")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(disconnected)
	}))
	defer server.Close()
	addr, stop, err := s.Proxy(ctx, config.Profile{BaseURL: server.URL, Kind: config.KindLocalStand}, "cli")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	res, err := http.Post(addr+"/v1/messages", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	chunk := make([]byte, len("data: hello"))
	if _, err = io.ReadFull(res.Body, chunk); err != nil || string(chunk) != "data: hello" {
		t.Fatal(err, string(chunk))
	}
	if err = res.Body.Close(); err != nil {
		t.Fatal(err)
	}
	<-disconnected
	stop()
	history := s.History()
	if last := history[len(history)-1]; last.Active != 0 || last.State != "done" {
		t.Fatal(last)
	}
}

func TestLateProbeAndRelease(t *testing.T) {
	p := NewPool()
	_, a := p.Start(t.Context(), "a", func(Sample) {})
	_, b := p.Start(t.Context(), "b", nil)
	prof := config.Profile{Kind: config.KindLocalStand, BaseURL: "http://local", OptimalJobs: 4, Models: map[string]config.StandModel{"new": {OptimalJobs: 1}}}
	old := a.Probe(prof)
	b.Probe(prof)("new")
	b.Close()
	old("old")
	tr := a.Transport(prof, "candidate", nil).(Transport)
	release, err := tr.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if v := a.History(); v[len(v)-1].Limit != 1 {
		t.Fatal(v)
	}
	late := a.Probe(prof)
	a.Close()
	late("old")
	if _, err := tr.Acquire(t.Context()); err == nil {
		t.Fatal("closed session admitted")
	}
	if len(p.stands) != 1 {
		t.Fatal("lost active stand")
	}
	release()
	release()
	if len(p.stands) != 0 {
		t.Fatal("leaked stand")
	}
}

func TestProxyRefusesRedirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "http://127.0.0.1:1/")
		w.WriteHeader(307)
	}))
	defer server.Close()
	_, s := NewPool().Start(t.Context(), "a", nil)
	defer s.Close()
	addr, stop, err := s.Proxy(t.Context(), config.Profile{Kind: config.KindLocalStand, BaseURL: server.URL}, "cli")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	for _, path := range []string{"/v1/messages", "/v1/messages/count_tokens"} {
		res, err := http.Post(addr+path, "application/json", nil)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 502 || res.Header.Get("Location") != "" {
			t.Fatal(res.StatusCode)
		}
	}
}

func TestJoiningUnchangedStand(t *testing.T) {
	p := NewPool()
	prof := config.Profile{Kind: config.KindLocalStand, BaseURL: "http://local", OptimalJobs: 2}
	for _, id := range []string{"a", "b"} {
		_, s := p.Start(t.Context(), id, nil)
		defer s.Close()
		s.Probe(prof)("model")
		s.Probe(prof)("model")
		if h := s.History(); len(h) != 1 || h[0].State != "limit" || h[0].Limit != 2 {
			t.Fatal(h)
		}
	}
}
