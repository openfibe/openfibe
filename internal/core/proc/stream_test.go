package proc

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// lineSink копит вывод и сообщает о первой полной строке.
type lineSink struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	first chan struct{}
	once  sync.Once
}

func (s *lineSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.buf.Write(p)
	if bytes.IndexByte(s.buf.Bytes(), '\n') >= 0 {
		s.once.Do(func() { close(s.first) })
	}
	return len(p), nil
}

// add-gui 6.3: поток claude читается по мере вывода, а не после выхода.
func TestRunStreamDeliversOutputWhileRunning(t *testing.T) {
	dir := t.TempDir()
	// Вторая строка ждёт файла, который тест создаёт, только получив первую.
	script := writeScript(t, dir, "slow.sh", "read x\necho \"first $x\"\nwhile [ ! -f go ]; do sleep 0.05; done\necho second\n")
	sink := &lineSink{first: make(chan struct{})}
	done := make(chan struct{})
	var res Result
	var err error
	go func() {
		res, err = RunStream(context.Background(), dir, nil, []byte("hello\n"), time.Second, sink, script)
		close(done)
	}()
	select {
	case <-sink.first:
	case <-time.After(5 * time.Second):
		t.Fatal("the first line did not arrive while the process ran")
	}
	if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	<-done
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("result %+v, %v", res, err)
	}
	if got := sink.buf.String(); got != "first hello\nsecond\n" {
		t.Fatalf("stream %q", got)
	}
	if len(res.Stdout) != 0 {
		t.Fatalf("streamed output is also buffered: %q", res.Stdout)
	}
}

func TestRunStreamStopsGroupOnCancel(t *testing.T) {
	dir := t.TempDir()
	script := writeScript(t, dir, "hang.sh", "echo started\nsleep 60 &\nwait\n")
	sink := &lineSink{first: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := RunStream(ctx, dir, nil, nil, 200*time.Millisecond, sink, script)
		done <- err
	}()
	<-sink.first
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel did not stop the process group")
	}
}
