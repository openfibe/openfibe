package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native/tools"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// aprHuman — человек теста: запоминает вопросы и отвечает одинаково.
type aprHuman struct {
	asked  []tools.ApprovalRequest
	answer tools.Decision
	err    error
}

func (h *aprHuman) approve(_ context.Context, req tools.ApprovalRequest) (tools.Decision, error) {
	h.asked = append(h.asked, req)
	return h.answer, h.err
}

func aprSet(t *testing.T, root string, h *aprHuman, change func(*tools.Options)) *tools.Set {
	t.Helper()
	opts := tools.Options{Root: root, Mode: executor.ModeImplement}
	if h != nil {
		opts.Approve = h.approve
	}
	if change != nil {
		change(&opts)
	}
	s, err := tools.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func aprRun(t *testing.T, s *tools.Set, cmd string) tools.Result {
	t.Helper()
	in, err := json.Marshal(map[string]string{"command": cmd})
	if err != nil {
		t.Fatal(err)
	}
	return s.Exec(context.Background(), "terminal", in)
}

func aprWrite(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestApproveListedCommandsDoNotAsk(t *testing.T) {
	root := t.TempDir()
	aprWrite(t, filepath.Join(root, "a.txt"), "привет\n")
	h := &aprHuman{}
	s := aprSet(t, root, h, nil)
	if r := aprRun(t, s, "cat a.txt"); r.IsError || !strings.Contains(r.Content, "exit=0\nпривет") {
		t.Errorf("cat: %+v", r)
	}
	// Ненулевой код — не повод спрашивать.
	if r := aprRun(t, s, "cat missing.txt"); r.IsError || !strings.Contains(r.Content, "exit=1") {
		t.Errorf("cat без файла: %+v", r)
	}
	if r := s.Exec(context.Background(), "write_file", json.RawMessage(`{"path":"own.txt","content":"x"}`)); r.IsError {
		t.Fatal(r.Content)
	}
	if r := aprRun(t, s, "rm own.txt"); r.IsError {
		t.Errorf("rm своего: %+v", r)
	}
	if len(h.asked) != 0 {
		t.Errorf("спросили: %+v", h.asked)
	}
}

// Каждый прежний отказ становится вопросом, а согласие исполняет команду шеллом.
func TestApproveAsksAndRuns(t *testing.T) {
	for name, tc := range map[string]struct{ cmd, want string }{
		"не из списка":       {"echo hello", "exit=0\nhello"},
		"композиция":         {"echo one && echo two | tr a-z A-Z", "exit=0\none\nTWO"},
		"кавычки":            {`echo "a  b" $((1+2))`, "exit=0\na  b 3"},
		"перевод строк":      {"echo one\necho two", "exit=0\none\ntwo"},
		"путь наружу":        {"ls ..", "exit=0\n"},
		"опасный флаг":       {"find . -name a.txt -exec cat {} +", "exit=0\nпривет"},
		"секрет в составной": {"cat .env | cat", "exit=0\nTOKEN=1"},
		"код выхода":         {"echo err >&2; exit 7", "exit=7\nerr"},
		"нет программы":      {"no-such-program-xyz", "exit=127\n"},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			aprWrite(t, filepath.Join(root, "a.txt"), "привет\n")
			aprWrite(t, filepath.Join(root, ".env"), "TOKEN=1\n")
			h := &aprHuman{answer: tools.Decision{Allow: true}}
			s := aprSet(t, root, h, nil)
			r := aprRun(t, s, tc.cmd)
			if r.IsError || !strings.HasPrefix(r.Content, tc.want) {
				t.Errorf("результат: %+v, нужно начало %q", r, tc.want)
			}
			if len(h.asked) != 1 || h.asked[0].Command != tc.cmd {
				t.Errorf("вопросы: %+v", h.asked)
			}
			// «Один раз» — набор согласия не помнит.
			aprRun(t, s, tc.cmd)
			if len(h.asked) != 2 {
				t.Errorf("второй раз вопросов %d", len(h.asked))
			}
		})
	}
}

// /dev/null проверка слов пропускает, отказывает уже сам rm — и это тоже вопрос.
func TestApproveRmOutside(t *testing.T) {
	h := &aprHuman{}
	if r := aprRun(t, aprSet(t, t.TempDir(), h, nil), "rm /dev/null"); !r.IsError || len(h.asked) != 1 {
		t.Errorf("rm /dev/null: %+v, вопросов %d", r, len(h.asked))
	}
}

// Простая команда из списка, назвавшая секрет, отклоняется без вопроса.
func TestApproveSecretInListedCommand(t *testing.T) {
	root := t.TempDir()
	aprWrite(t, filepath.Join(root, "a.txt"), "привет\n")
	aprWrite(t, filepath.Join(root, ".env"), "TOKEN=1\n")
	if err := os.Symlink(".env", filepath.Join(root, "notes")); err != nil {
		t.Fatal(err)
	}
	h := &aprHuman{answer: tools.Decision{Allow: true}}
	s := aprSet(t, root, h, nil)
	for _, cmd := range []string{"cat .env", "cat notes", "grep --file=.env a.txt", "git show HEAD:.env", "rm .env"} {
		r := aprRun(t, s, cmd)
		if !r.IsError || !strings.Contains(r.Content, "is a secret") || strings.Contains(r.Content, "TOKEN") {
			t.Errorf("%s: %+v", cmd, r)
		}
	}
	if len(h.asked) != 0 {
		t.Errorf("спросили: %+v", h.asked)
	}
	if _, err := os.Stat(filepath.Join(root, ".env")); err != nil {
		t.Error(err)
	}
}

func TestApproveForeignRm(t *testing.T) {
	root := t.TempDir()
	foreign := filepath.Join(root, "foreign.txt")
	own := filepath.Join(root, "own.txt")
	aprWrite(t, foreign, "x")
	h := &aprHuman{}
	s := aprSet(t, root, h, nil)
	if r := s.Exec(context.Background(), "write_file", json.RawMessage(`{"path":"own.txt","content":"x"}`)); r.IsError {
		t.Fatal(r.Content)
	}
	if r := aprRun(t, s, "rm own.txt foreign.txt"); !r.IsError || len(h.asked) != 1 {
		t.Fatalf("чужой rm без согласия: %+v, вопросов %d", r, len(h.asked))
	}
	for _, p := range []string{own, foreign} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("удалён до согласия: %v", err)
		}
	}
	h.answer.Allow = true
	if r := aprRun(t, s, "rm own.txt foreign.txt"); r.IsError {
		t.Fatalf("после согласия: %+v", r)
	}
	for _, p := range []string{own, foreign} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("не удалён: %v", err)
		}
	}
}

func TestApproveRejected(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		h    aprHuman
		want string
	}{
		{aprHuman{answer: tools.Decision{Comment: "используй pnpm"}}, "the user rejected the command: используй pnpm"},
		{aprHuman{answer: tools.Decision{Comment: " \n"}}, "the user rejected the command"},
		{aprHuman{}, "the user rejected the command"},
	} {
		h := tc.h
		r := aprRun(t, aprSet(t, root, &h, nil), "touch made.txt; echo x")
		if !r.IsError || r.Content != tc.want {
			t.Errorf("отказ: %+v, нужно %q", r, tc.want)
		}
	}
	// Ошибка ожидания сильнее согласия.
	h := aprHuman{answer: tools.Decision{Allow: true}, err: context.Canceled}
	if r := aprRun(t, aprSet(t, root, &h, nil), "touch made.txt; echo x"); !r.IsError || !strings.Contains(r.Content, context.Canceled.Error()) {
		t.Errorf("ошибка ожидания: %+v", r)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Errorf("команда исполнилась: %v", entries)
	}
}

func TestApproveNotAskedForEmptyAndReadOnly(t *testing.T) {
	root := t.TempDir()
	h := &aprHuman{answer: tools.Decision{Allow: true}}
	for _, cmd := range []string{"", "  ", " \n "} {
		if r := aprRun(t, aprSet(t, root, h, nil), cmd); !r.IsError {
			t.Errorf("пустая команда %q: %+v", cmd, r)
		}
	}
	ro := func(o *tools.Options) { o.Mode = executor.ModeReadOnly }
	plain := aprSet(t, root, nil, ro)
	s := aprSet(t, root, h, ro)
	for _, cmd := range []string{"touch made.txt", "ls | wc", "ls .."} {
		if got, want := aprRun(t, s, cmd), aprRun(t, plain, cmd); !got.IsError || got != want {
			t.Errorf("readonly %q: %+v, нужно %+v", cmd, got, want)
		}
	}
	if got, want := aprDescription(t, s), aprDescription(t, plain); got != want {
		t.Errorf("описание в readonly: %s", got)
	}
	if len(h.asked) != 0 {
		t.Errorf("спросили: %+v", h.asked)
	}
}

func aprDescription(t *testing.T, s *tools.Set) string {
	t.Helper()
	for _, spec := range s.Specs() {
		if spec.Name == "terminal" {
			if !json.Valid(spec.InputSchema) {
				t.Errorf("схема: %s", spec.InputSchema)
			}
			return spec.Description + string(spec.InputSchema)
		}
	}
	t.Fatal("нет инструмента terminal")
	return ""
}

func TestApproveDescription(t *testing.T) {
	root := t.TempDir()
	plain := aprDescription(t, aprSet(t, root, nil, nil))
	asked := aprDescription(t, aprSet(t, root, &aprHuman{}, nil))
	if strings.Contains(asked, "is forbidden") || strings.Contains(asked, "without a shell in") {
		t.Errorf("описание обещает запрет: %s", asked)
	}
	for _, want := range []string{"user", "sh -c"} {
		if !strings.Contains(asked, want) || strings.Contains(plain, want+" agrees") {
			t.Errorf("в описании нет %q: %s", want, asked)
		}
	}
	if !strings.Contains(plain, "composition (;, &&, |, >) is forbidden") {
		t.Errorf("прежнее описание изменено: %s", plain)
	}
}

func TestApproveSecretsNamed(t *testing.T) {
	root := t.TempDir()
	for cmd, want := range map[string][]string{
		"node --env-file=.env app.js":                   {".env"},
		"cat conf/.ENV.local;cat<server.pem|wc":         {"conf/.ENV.local", "server.pem"},
		`cp "id_rsa" 'x.key' $(cat .env) .env`:          {"id_rsa", "x.key", ".env"},
		"scp host:.env . && tar cf a,.env.prod (b.key)": {".env", ".env.prod", "b.key"},
		"npm install env environment.ts key.go":         nil,
	} {
		h := &aprHuman{}
		aprRun(t, aprSet(t, root, h, nil), cmd)
		if len(h.asked) != 1 || !slices.Equal(h.asked[0].Secrets, want) {
			t.Errorf("%s: %+v, нужно %q", cmd, h.asked, want)
		}
	}
}

func TestApproveEnvironment(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GOPROXY", "https://proxy.example")
	t.Setenv("APR_OWN", "mine")
	t.Setenv("PAGER", "less")
	h := &aprHuman{answer: tools.Decision{Allow: true}}
	r := aprRun(t, aprSet(t, root, h, nil), `echo "$GOPROXY|$APR_OWN|$PAGER|$GIT_PAGER|$GIT_CEILING_DIRECTORIES"; pwd -P; wc -c`)
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	want := "exit=0\nhttps://proxy.example|mine|cat|cat|" + os.Getenv("GIT_CEILING_DIRECTORIES") + "\n" + real + "\n"
	if r.IsError || !strings.HasPrefix(r.Content, want) || strings.TrimSpace(strings.TrimPrefix(r.Content, want)) != "0" {
		t.Errorf("окружение: %+v, нужно %q и пустой stdin", r, want)
	}
}

func TestApproveDeadlineStartsAfterDecision(t *testing.T) {
	root := t.TempDir()
	short := func(o *tools.Options) { o.TerminalTimeout = 400 * time.Millisecond }
	slow := func(_ context.Context, _ tools.ApprovalRequest) (tools.Decision, error) {
		time.Sleep(600 * time.Millisecond)
		return tools.Decision{Allow: true}, nil
	}
	s := aprSet(t, root, nil, func(o *tools.Options) { short(o); o.Approve = slow })
	if r := aprRun(t, s, "echo ok; true"); r.IsError || !strings.Contains(r.Content, "ok") {
		t.Errorf("срок съело ожидание человека: %+v", r)
	}
	// Срок команды снимает и её дочерние процессы.
	h := &aprHuman{answer: tools.Decision{Allow: true}}
	s = aprSet(t, root, h, short)
	start := time.Now()
	r := aprRun(t, s, "echo begin; (sleep 2; touch late.txt) & wait")
	if !r.IsError || !strings.Contains(r.Content, "timed out after 400ms") || !strings.Contains(r.Content, "begin") {
		t.Errorf("срок: %+v", r)
	}
	time.Sleep(time.Until(start.Add(2500 * time.Millisecond)))
	if _, err := os.Stat(filepath.Join(root, "late.txt")); err == nil {
		t.Error("дочерний процесс пережил срок")
	}
}

func TestApproveCancelDuringCommand(t *testing.T) {
	root := t.TempDir()
	h := &aprHuman{answer: tools.Decision{Allow: true}}
	s := aprSet(t, root, h, nil)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(300*time.Millisecond, cancel)
	r := s.Exec(ctx, "terminal", json.RawMessage(`{"command":"echo begin; sleep 20"}`))
	if !r.IsError || !strings.Contains(r.Content, "interrupted") || !strings.Contains(r.Content, "begin") {
		t.Errorf("отмена: %+v", r)
	}
}

func TestApproveAllowListOfTheCaller(t *testing.T) {
	root := t.TempDir()
	h := &aprHuman{}
	s := aprSet(t, root, h, func(o *tools.Options) { o.Allow = []string{"ls"} })
	if r := aprRun(t, s, "ls"); r.IsError || len(h.asked) != 0 {
		t.Errorf("ls: %+v, вопросов %d", r, len(h.asked))
	}
	if r := aprRun(t, s, "go mod tidy"); !r.IsError || len(h.asked) != 1 {
		t.Errorf("go mod: %+v, вопросов %d", r, len(h.asked))
	}
}

func TestApproveWithSandboxIsRejected(t *testing.T) {
	h := &aprHuman{}
	if _, err := tools.New(tools.Options{Root: t.TempDir(), Mode: executor.ModeImplement, Approve: h.approve, Sandbox: sandbox.Host{}}); err == nil {
		t.Error("Approve вместе с Sandbox принят")
	}
}

// write_file в диалоге секрет не пишет: ни поверх, ни новый, ни сквозь ссылку. Рой — как раньше.
func TestApproveSecretIsNotWritten(t *testing.T) {
	write := func(s *tools.Set, path string) tools.Result {
		return s.Exec(context.Background(), "write_file", json.RawMessage(`{"path":"`+path+`","content":"NEW=1"}`))
	}
	root := t.TempDir()
	aprWrite(t, filepath.Join(root, ".env"), "TOKEN=1\n")
	if err := os.Symlink(".env", filepath.Join(root, "notes")); err != nil {
		t.Fatal(err)
	}
	h := &aprHuman{answer: tools.Decision{Allow: true}}
	s := aprSet(t, root, h, nil)
	if r := write(s, "notes"); !r.IsError {
		t.Errorf("сквозь ссылку: %+v", r)
	}
	for _, path := range []string{".env", "keys/server.PEM"} {
		if r := write(s, path); !r.IsError || !strings.Contains(r.Content, "is a secret") {
			t.Errorf("%s: %+v", path, r)
		}
	}
	if data, err := os.ReadFile(filepath.Join(root, ".env")); err != nil || string(data) != "TOKEN=1\n" {
		t.Errorf(".env: %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(root, "keys")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("каталог создан: %v", err)
	}
	if r := write(s, "env.txt"); r.IsError || len(h.asked) != 0 {
		t.Errorf("обычный файл: %+v", r)
	}
	if r := write(aprSet(t, root, nil, nil), ".env"); r.IsError {
		t.Errorf("набор роя: %+v", r)
	}
}

// Команда оставила фоновый процесс с открытым выводом: итог — с пояснением, а не через весь срок.
func TestApproveBackgroundProcess(t *testing.T) {
	s := aprSet(t, t.TempDir(), &aprHuman{answer: tools.Decision{Allow: true}}, nil)
	begin := time.Now()
	r := aprRun(t, s, "sleep 40 & echo started")
	if took := time.Since(begin); took > 20*time.Second {
		t.Errorf("ждали %s", took)
	}
	if r.IsError || !strings.HasPrefix(r.Content, "exit=0\nstarted\n") || !strings.Contains(r.Content, "background") {
		t.Errorf("результат: %+v", r)
	}
	if r := aprRun(t, s, "echo one | cat"); r.Content != "exit=0\none\n" {
		t.Errorf("обычная команда: %+v", r)
	}
}
