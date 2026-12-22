package scheduler

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type fakeHTTP func(*http.Request) (*http.Response, error)

func (f fakeHTTP) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAdmissionBoundary(t *testing.T) {
	for _, mode := range []string{"before", "after", "error", "close", "eof"} {
		t.Run(mode, func(t *testing.T) {
			s := New()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			hold, _ := s.Acquire(ctx, "x", "a", nil)
			queued := make(chan struct{})
			resume := make(chan struct{})
			done := make(chan error)
			go func() {
				rel, err := s.Acquire(ctx, "x", "b", func() { close(queued); <-resume })
				if rel != nil {
					rel()
					rel()
				}
				done <- err
			}()
			<-queued
			if mode == "before" {
				cancel()
			}
			hold()
			cancel()
			close(resume)
			if err := <-done; (mode == "before") != errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			count := 0
			tr := Transport{Acquire: func(context.Context) (func(), error) { return func() { count++ }, nil }, Base: fakeHTTP(func(*http.Request) (*http.Response, error) {
				if mode == "error" {
					return nil, io.ErrUnexpectedEOF
				}
				return &http.Response{Body: io.NopCloser(strings.NewReader("ok"))}, nil
			})}
			r, _ := http.NewRequest("POST", "http://stand", nil)
			res, err := tr.RoundTrip(r)
			if mode == "error" {
				if err == nil {
					t.Fatal("expected error")
				}
			} else {
				if err != nil || count != 0 {
					t.Fatal(err, count)
				}
				if mode == "eof" {
					if _, err = io.ReadAll(res.Body); err != nil || count != 1 {
						t.Fatal(err, count)
					}
				}
				if err = res.Body.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if count != 1 || s.stands["x"].active != 0 || len(s.stands["x"].order) != 0 {
				t.Fatal("leaked or duplicate release")
			}
		})
	}
}
