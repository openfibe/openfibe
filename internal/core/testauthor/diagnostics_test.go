package testauthor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

func TestOwnDiagnostics(t *testing.T) {
	src := ParseSources(map[string][]byte{"svc/pkg/a_test.go": []byte("package pkg\ntype req struct{}\nfunc F(s string){}\nfunc test(){F(nil)}")}, "svc", "m")
	prefix := "pkg/a_test.go:4:15: "
	for _, msg := range []string{"undefined: X", "too many arguments in call to F", "ExampleX refers to unknown identifier: X", "missing return (compile)", "missing return (typecheck)", "got 1, want 2", "\"m/store\" imported as storev2 and not used", "format %d has arg got of wrong type string", "format %s has arg x of wrong type m/pkg.State", "format %s has arg x of wrong type other/pkg.req", "format %s has arg x of wrong type m/pkg.req[int]", "format %s has arg x of wrong type m/pkg.Error", "cannot use nil as string value in argument to F"} {
		if got := src.Diagnostics(prefix+msg, false); len(got) != 0 {
			t.Fatal(got)
		}
	}
	for _, msg := range []string{"missing return", "declared and not used: second", "\"fmt\" imported and not used", "format %q has arg x of wrong type map[string][]*m/pkg.req", "cannot use nil as string value in argument to F"} {
		row := prefix + msg
		if independent.MatchString(msg) {
			row = "vet: " + row
		}
		if got := src.Common([]string{row + "\n" + row, strings.Replace(row, ":15:", ":16:", 1)}, false); len(got) != 1 && !strings.HasPrefix(msg, "cannot") {
			t.Fatal(msg, got)
		}
		if len(src.Diagnostics(row, true)) != 1 || len(src.Diagnostics("../old/"+row, true)) != 0 || len(src.Common([]string{row, ""}, true)) != 0 {
			t.Fatal(msg)
		}
	}
	for _, decl := range []string{"func F(i int){}", "func F(s ...string){}", "func F(s string){};type string int", ""} {
		s := ParseSources(map[string][]byte{"x_test.go": []byte("package x\n" + decl + "\nfunc g(){F(nil)}")}, "", "")
		if len(s.Diagnostics("x_test.go:3:12: cannot use nil as string value in argument to F", true)) > 0 {
			t.Fatal(decl)
		}
	}
}

func TestRealDiagnostics(t *testing.T) {
	dir := t.TempDir()
	// При пустом GOFLAGS флаг из go env -w может вернуть из кэша vet путь к прошлой копии.
	t.Setenv("GOFLAGS", "-trimpath=false")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	writeFile(t, filepath.Join(dir, "go.mod"), "module m\ngo 1.23\n")
	code := "package m\nimport \"testing\"\ntype req struct{N bool}\nfunc TestX(t *testing.T){t.Fatalf(\"%q\",[]req{})}\n"
	run := func(n int, args ...string) {
		writeFile(t, filepath.Join(dir, "x_test.go"), code)
		cmd := exec.Command("go", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		src := ParseSources(map[string][]byte{"x_test.go": []byte(code)}, "", "m")
		if got := src.Diagnostics(string(out), true); err == nil || len(got) != n {
			t.Fatalf("%s: %v %v", out, err, got)
		}
	}
	run(1, "vet", ".")
	run(1, "test", ".")
	code = "package m\nfunc f(){\n"
	for i := range 13 {
		code += fmt.Sprintf("x%d:=1\n", i)
	}
	code += "}\n"
	run(13, "test", "-c", "-gcflags=-e", "-o", "/dev/null", ".")
}

func TestCorrectionGuards(t *testing.T) {
	for _, bad := range []string{"t.Skip();", "return;", "t.SkipNow();", "os.Exit(0);", "runtime.Goexit();", "//go:build ignore\n", "remove", "rename"} {
		next := strings.Replace(redTest, "if Add", bad+"if Add", 1)
		switch bad {
		case "remove":
			next = strings.Replace(redTest, "t.Fatal", "println", 1)
		case "rename":
			next = strings.Replace(redTest, "TestAddTA", "TestSomething", 1)
		case "//go:build ignore\n":
			next = bad + redTest
		}
		if checkFile("x_test.go", []byte(redTest), []byte(next), nil) == "" {
			t.Error(bad)
		}
	}
	if checkFile("x_test.go", []byte(redTest), []byte(redTest+"\nfunc f(){helper()}"), declarations(map[string][]byte{"a.go": []byte("package demo\nfunc helper(){}")})) == "" {
		t.Error("helper")
	}
	if !strings.Contains(authorPromptFor("", goToolchain()), "%+v") || strings.Contains(authorPromptFor("", toolchain.Toolchain{}), "%+v") {
		t.Fatal("format rule")
	}
}

func TestFixPreservesOtherFiles(t *testing.T) {
	dir, base := initRepo(t)
	o := opts(dir, base, "fix", "exit 1")
	repo := gitx.NewRepo(dir)
	a, err := Run(context.Background(), repo, writer(map[string]string{"a_test.go": redTest, "testdata/foo": "old"}, executor.ExecResult{}), o)
	if err != nil || !a.Accepted {
		t.Fatal(a, err)
	}
	o.Attempt = 2
	b, err := Fix(context.Background(), repo, writer(map[string]string{"a_test.go": redTest + "\n", "testdata/foo": "new", "calc.go": "bad"}, executor.ExecResult{}), o, Correction{a.CommitSHA, a.Contents, []Diagnostic{{"a_test.go", 1, "missing return"}}})
	if err != nil || !b.Accepted || !b.Fix || len(b.IgnoredFiles) != 2 || string(b.Contents["testdata/foo"]) != "old" {
		t.Fatal(b, err)
	}
}

func TestRejectedCorrections(t *testing.T) {
	dir, base := initRepo(t)
	repo := gitx.NewRepo(dir)
	ctx := context.Background()
	o := opts(dir, base, "decline", "exit 1")
	const name = "issue_test.go"
	a, err := Run(ctx, repo, writer(map[string]string{name: redTest}, executor.ExecResult{}), o)
	if err != nil || !a.Accepted {
		t.Fatal(err)
	}
	fix := Correction{Frozen: a.CommitSHA, Files: a.Contents, Errors: []Diagnostic{{name, 1, "missing return"}}}
	o.Attempt = 2
	for _, reason := range []string{"deleted", "regular", "not changed", "syntax error", "gate timed out", "agent unavailable", "do not fail"} {
		t.Run(reason, func(t *testing.T) {
			opts := o
			if reason == "gate timed out" {
				opts.GateTimeout = 40 * time.Millisecond
				opts.GateCmd = "sleep 10"
			}
			if reason == "do not fail" {
				opts.GateCmd = "exit 0"
			}
			exec := &stubExec{fn: func(_ context.Context, q executor.ExecRequest) (executor.ExecResult, error) {
				file := filepath.Join(q.WorkDir, name)
				var result executor.ExecResult
				switch reason {
				case "deleted":
					return result, os.Remove(file)
				case "regular":
					if err := os.Remove(file); err != nil {
						t.Fatal(err)
					}
					return result, os.Symlink("missing", file)
				case "not changed":
					return result, nil
				case "syntax error":
					return result, os.WriteFile(file, []byte("not go"), 0644)
				case "agent unavailable":
					result.TimedOut = true
					return result, nil
				}
				return result, os.WriteFile(file, []byte(redTest+"\n"), 0644)
			}}
			result, err := Fix(ctx, repo, exec, opts, fix)
			if err != nil || result.Accepted || result.CommitSHA != "" || !strings.Contains(result.Failure, reason) {
				t.Fatal(result.Failure, err)
			}
			if reason != "agent unavailable" && result.Patch == "" {
				t.Fatal("missing full patch")
			}
			if reason != "gate timed out" && reason != "do not fail" && result.GateDuration != 0 {
				t.Error("unexpected gate")
			}
		})
	}
}

func TestShadowedHelper(t *testing.T) {
	const body = "package p\nfunc F(s string){}\nfunc TestX(){F:=func(i string){};F(nil)}"
	s := ParseSources(map[string][]byte{"x_test.go": []byte(body)}, "", "")
	col := strings.Index(strings.Split(body, "\n")[2], "nil") + 1
	log := fmt.Sprintf("x_test.go:3:%d: cannot use nil as string value in argument to F", col)
	if got := s.Diagnostics(log, true); len(got) > 0 {
		t.Fatal(got)
	}
}

func TestExternalTestPackageOwnType(t *testing.T) {
	const file = "pkg/p_test.go"
	src := ParseSources(map[string][]byte{file: []byte("package pkg_test\ntype Req struct{B bool}\nfunc TestA(){println(Req{})}")}, "", "m")
	for typ, want := range map[string]int{"m/pkg.Req": 0, "m/pkg_test.Req": 1, "old/pkg_test.Req": 0, "pkg.Req": 0} {
		got := src.Diagnostics(file+":3:14: (*testing.common).Errorf format %q has arg r of wrong type "+typ, false)
		if len(got) != want {
			t.Errorf("%s: %v, want %d", typ, got, want)
		}
	}
}

func TestUntrustedLogCoordinates(t *testing.T) {
	src := ParseSources(map[string][]byte{"svc/p_test.go": []byte("package p\nfunc f(){ unused := 1 }\n")}, "svc", "m")
	for _, msg := range []string{"p_test.go:9999:1: missing return", "p_test.go:2:1: declared and not used: fake", "p_test.go:2:1: missing return", "p_test.go:2:1: \"fmt\" imported and not used"} {
		if ds := src.Diagnostics(msg, false); len(ds) != 0 {
			t.Error(ds)
		}
	}
	if ds := src.Diagnostics("p_test.go:2:11: declared and not used: unused", false); len(ds) != 1 {
		t.Error(ds)
	}
}

func TestMovingEarlyExitAcrossFunctions(t *testing.T) {
	for _, fn := range []string{"func TestOther(){ %s }", "func helper(){ %s }", "func sub(){ f:=func(){ %s };f() }"} {
		before := "package p\nfunc TestX(){ t.Fatal() }\n" + fmt.Sprintf(fn, "return")
		after := "package p\nfunc TestX(){ return; t.Fatal() }\n" + fmt.Sprintf(fn, "")
		if reason := checkFile("x_test.go", []byte(before), []byte(after), nil); !strings.Contains(reason, "return") {
			t.Errorf("accepted return from %s: %s", fn, reason)
		}
	}
}

func TestBadReceiverInCorrection(t *testing.T) {
	// Пустая группа получателя разбирается парсером, но не образует метод.
	bad := redTest + "\nfunc () extra(){}"
	if reason := checkFile("x_test.go", []byte(redTest), []byte(bad), nil); reason == "" {
		t.Error("accepted empty receiver")
	}
}

func TestFixRejectsPartialCLIResult(t *testing.T) {
	dir, base := initRepo(t)
	repo := gitx.NewRepo(dir)
	o := opts(dir, base, "failed-cli", "exit 1")
	ctx := context.Background()
	a, err := Run(ctx, repo, writer(map[string]string{"a_test.go": redTest}, executor.ExecResult{}), o)
	if err != nil || !a.Accepted {
		t.Fatal(err)
	}
	o.Attempt = 2
	exec := writer(map[string]string{"a_test.go": redTest + "\n"}, executor.ExecResult{ExitCode: 2})
	b, err := Fix(ctx, repo, exec, o, Correction{a.CommitSHA, a.Contents, []Diagnostic{{"a_test.go", 1, "missing return"}}})
	if err != nil || b.Accepted || b.GateStarted || !strings.Contains(b.Failure, "exit code 2") {
		t.Fatalf("%v accepted=%v gate=%v failure=%s", err, b.Accepted, b.GateStarted, b.Failure)
	}
}

func TestAuthorSandboxFailureIsSystemError(t *testing.T) {
	dir, base := initRepo(t)
	for _, failure := range []error{sandbox.ErrRuntime, sandbox.ErrTainted} {
		exec := &stubExec{fn: func(context.Context, executor.ExecRequest) (executor.ExecResult, error) {
			return executor.ExecResult{}, fmt.Errorf("sandbox: %w", failure)
		}}
		a, err := Run(context.Background(), gitx.NewRepo(dir), exec, opts(dir, base, "sandbox-error", "exit 1"))
		if !errors.Is(err, failure) || a.Accepted || a.GateStarted {
			t.Fatal(a, err)
		}
	}
}

func TestChecksStayOnTestReceiver(t *testing.T) {
	const before = `package demo
import ("testing"; "log/slog")
func TestX(test *testing.T){ test.Fatalf("%q",reqs) }`
	for _, call := range []string{`slog.Error("oops")`, `println(err.Error())`, `func(){test:=logger;test.Fatal("oops")}()`} {
		after := strings.Replace(before, `test.Fatalf("%q",reqs)`, call, 1)
		if reason := checkFile("x_test.go", []byte(before), []byte(after), nil); reason == "" {
			t.Errorf("accepted %s", call)
		}
	}
	after := strings.ReplaceAll(strings.Replace(before, "%q", "%+v", 1), "test ", "renamed ")
	after = strings.Replace(after, "test.Fatalf", "renamed.Fatalf", 1)
	if reason := checkFile("x_test.go", []byte(before), []byte(after), nil); reason != "" {
		t.Error(reason)
	}
}

func TestCorrectionUsesKeptDeclarations(t *testing.T) {
	dir, base := initRepo(t)
	repo := gitx.NewRepo(dir)
	ctx := context.Background()
	o := opts(dir, base, "helper", "exit 1")
	const helper = "package demo\nfunc helper(){}\n"
	a, err := Run(ctx, repo, writer(map[string]string{"a_test.go": redTest, "b_test.go": helper}, executor.ExecResult{}), o)
	if err != nil || !a.Accepted {
		t.Fatal(err)
	}
	fix := Correction{a.CommitSHA, a.Contents, []Diagnostic{{"a_test.go", 1, "missing return"}}}
	o.Attempt = 2
	for _, tc := range []struct {
		callee, file, body string
		accept             bool
	}{
		{"helper()", "b_test.go", helper + "\n", true},
		{"helper()", "new_test.go", helper, true},
		{"Sub(1,2)", "sub.go", "package demo\nfunc Sub(a,b int)int{return a-b}\n", true},
		{"newCall()", "sub.go", "package demo\nfunc newCall(){}\n", false},
	} {
		files := map[string]string{"a_test.go": strings.Replace(redTest, "if Add", tc.callee+";if Add", 1), tc.file: tc.body}
		b, err := Fix(ctx, repo, writer(files, executor.ExecResult{}), o, fix)
		if err != nil || b.Accepted != tc.accept {
			t.Errorf("%s %s: accepted=%v failure=%s err=%v", tc.file, tc.callee, b.Accepted, b.Failure, err)
		}
	}
}
