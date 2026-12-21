package timing

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIntervals(t *testing.T) {
	now := time.Now()
	ctx, r := New(context.Background(), func() time.Time { return now }, nil)
	a := Agent(ctx, "candidate", 1)
	b := Agent(ctx, "candidate", 2)
	_, end := Begin(a, "tool")
	_, other := Begin(b, "tool")
	now = now.Add(time.Minute)
	_, late := Begin(a, "tool")
	end("ok")
	end("error")
	now = now.Add(3 * time.Minute)
	late("ok")
	other("ok")
	_, request := Begin(a, "request")
	request("ok")
	s := r.Snapshot()
	if s.ElapsedMS != 240000 || s.Actors[1].TotalMS["tool"] != 240000 || s.Actors[2].TotalMS["tool"] != 240000 || *s.Actors[1].LastResponse != 240000 {
		t.Fatal(s)
	}
	c, cancel := context.WithCancel(b)
	_, wait := Begin(c, "waiting_slot")
	cancel()
	wait("ok")
	if s = r.Snapshot(); s.Waiting != 0 || s.Actors[2].Outcome != "cancelled" {
		t.Fatal(s)
	}
	Begin(a, "unfinished")
	r.Close()
	if !r.Snapshot().Partial {
		t.Fatal("missing gap")
	}
}

func TestLog(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "timing.jsonl")
	t.Setenv("OPENFIBE_SWARM_DIAGNOSTICS", "")
	ctx, r := New(context.Background(), nil, nil)
	r.EnableLog(d)
	if r.log != nil {
		t.Fatal("unexpected journal")
	}
	t.Setenv("OPENFIBE_SWARM_DIAGNOSTICS", "1")
	r.EnableLog(d)
	_, end := Begin(ctx, "request")
	end(Result(ctx, os.ErrInvalid))
	r.Close()
	data, err := os.ReadFile(p)
	if err != nil || strings.Contains(string(data), os.ErrInvalid.Error()) || strings.Count(string(data), "\n") != 2 {
		t.Fatal(err, string(data))
	}
	if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0600 {
		t.Fatal(fi, err)
	}
	_, r = New(context.Background(), nil, nil)
	r.EnableLog(d)
	r.Close()
	if r.Snapshot().Log != "partial" {
		t.Fatal("overwrite")
	}
	j := journal{queue: make(chan event, 1)}
	j.add(event{})
	j.add(event{})
	if j.status() != "partial" {
		t.Fatal("overflow")
	}
}

func TestSlowSinkAndTimeout(t *testing.T) {
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	ctx, r := New(t.Context(), nil, func(s *Summary) {
		select {
		case <-entered:
		default:
			close(entered)
		}
		<-release
	})
	go func() {
		defer close(done)
		ctx, end := Begin(ctx, "slot")
		<-entered
		_, gate := Begin(ctx, "red_gate")
		gate(Completed(ctx, nil, true, false))
		end("ok")
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("delivery blocked execution")
	}
	close(release)
	r.Close()
	a := r.Snapshot().Actors[0]
	if a.Outcomes["red_gate"] != "timeout" || a.Outcome != "timeout" || a.Outcomes["slot"] != "ok" {
		t.Fatal(a)
	}
}
