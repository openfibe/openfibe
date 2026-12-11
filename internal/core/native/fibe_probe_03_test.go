package native_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native"
)

// cdpRun запускает цикл на очереди ответов и возвращает все запросы к модели.
// Хелперы cdp* общие для зондов 03–06.
func cdpRun(t *testing.T, window int, skills []executor.SkillRef, replies ...string) ([]map[string]any, executor.ExecResult) {
	t.Helper()
	var mu sync.Mutex
	var reqs []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		mu.Lock()
		i := len(reqs)
		reqs = append(reqs, m)
		mu.Unlock()
		if i >= len(replies) {
			i = len(replies) - 1
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, replies[i])
	}))
	t.Cleanup(srv.Close)
	req := probeReq(t, srv)
	req.Profile.ContextWindow = window
	req.Skills = skills
	_ = os.WriteFile(filepath.Join(req.WorkDir, "big.txt"), []byte(strings.Repeat("x", 5000)), 0o644)
	_ = os.WriteFile(filepath.Join(req.WorkDir, "small.txt"), []byte("s"), 0o644)
	ex := native.New(native.Options{RetryDelays: []time.Duration{time.Millisecond}})
	res, err := ex.Run(t.Context(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	return append([]map[string]any(nil), reqs...), res
}

func cdpReply(stop, usage string, blocks ...string) string {
	return fmt.Sprintf(`{"id":"m","type":"message","role":"assistant","model":"m","content":[%s],"stop_reason":%q,"usage":%s}`,
		strings.Join(blocks, ","), stop, usage)
}

func cdpUse(id, name, input string) string {
	return fmt.Sprintf(`{"type":"tool_use","id":%q,"name":%q,"input":%s}`, id, name, input)
}

func cdpUsage(in int) string { return fmt.Sprintf(`{"input_tokens":%d,"output_tokens":1}`, in) }

func cdpEnd() string {
	return cdpReply("end_turn", `{"input_tokens":1,"output_tokens":1}`, `{"type":"text","text":"ок"}`)
}

func cdpRead(id, usage string) string {
	return cdpReply("tool_use", usage, cdpUse(id, "read_file", `{"path":"small.txt"}`))
}

// cdpBlocks — блоки сообщения i запроса r.
func cdpBlocks(t *testing.T, reqs []map[string]any, r, i int) []map[string]any {
	t.Helper()
	msgs := reqs[r]["messages"].([]any)
	if i >= len(msgs) {
		t.Fatalf("запрос %d: сообщений %d, нужно %d", r, len(msgs), i+1)
	}
	var out []map[string]any
	for _, c := range msgs[i].(map[string]any)["content"].([]any) {
		out = append(out, c.(map[string]any))
	}
	return out
}

func cdpContent(t *testing.T, reqs []map[string]any, r, i, j int) string {
	t.Helper()
	s, ok := cdpBlocks(t, reqs, r, i)[j]["content"].(string)
	if !ok {
		t.Fatalf("content не строка")
	}
	return s
}

func cdpCount(t *testing.T, res executor.ExecResult) float64 {
	t.Helper()
	var tr map[string]any
	if err := json.Unmarshal(res.RawOutput, &tr); err != nil {
		t.Fatalf("транскрипт: %v", err)
	}
	n, ok := tr["condensations"].(float64)
	if !ok {
		t.Fatalf("нет condensations: %v", tr["condensations"])
	}
	return n
}

// Зонд: окно по умолчанию 600000 (ContextWindow=0); вход = input+cache_read+cache_creation
// одного ответа: 420001 сжимает, 420000 нет, а сумма за прогон порог не включает.
func TestProbeCondenseDefaultWindowAndCacheSum(t *testing.T) {
	big := cdpReply("tool_use", cdpUsage(1), cdpUse("t1", "read_file", `{"path":"big.txt"}`))
	over := `{"input_tokens":1,"cache_read_input_tokens":400000,"cache_creation_input_tokens":20000,"output_tokens":1}`
	atEdge := `{"input_tokens":20000,"cache_read_input_tokens":400000,"output_tokens":1}`
	reqs, res := cdpRun(t, 0, nil, big, cdpRead("t2", cdpUsage(1)), cdpRead("t3", cdpUsage(1)), cdpRead("t4", atEdge), cdpEnd())
	if !strings.Contains(cdpContent(t, reqs, 4, 2, 0), strings.Repeat("x", 5000)) || cdpCount(t, res) != 0 {
		t.Fatal("420000 не должно сжимать")
	}
	reqs, res = cdpRun(t, 0, nil, big, cdpRead("t2", cdpUsage(1)), cdpRead("t3", cdpUsage(1)), cdpRead("t4", over), cdpEnd())
	if got := cdpContent(t, reqs, 4, 2, 0); !strings.HasPrefix(got, "[output condensed: ") {
		t.Fatalf("420001 должно сжимать: %.60q", got)
	}
	if cdpCount(t, res) != 1 {
		t.Fatalf("condensations %v", cdpCount(t, res))
	}
	reqs, res = cdpRun(t, 1000, nil, big, cdpRead("t2", cdpUsage(400)), cdpRead("t3", cdpUsage(400)), cdpRead("t4", cdpUsage(400)), cdpEnd())
	if !strings.Contains(cdpContent(t, reqs, 4, 2, 0), strings.Repeat("x", 5000)) || cdpCount(t, res) != 0 {
		t.Fatal("сумма за прогон не должна включать сжатие")
	}
}
