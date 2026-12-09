package bench_test

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/bench"
)

func TestProbe04LoadTasksEnglishErrors(t *testing.T) {
	good := `{"id":"a","commit":"abcdef1","base":"abcdef0","tests":["x_test.go"],"pkgs":["./x"],"red":"test"}`
	cases := []struct{ name, in, want string }{
		{"parse", "not json", "line 2: parse task: "},
		{"commit", strings.Replace(good, "abcdef1", "XYZ", 1), `invalid commit "XYZ": expected 7–40 lower-case hexadecimal characters`},
		{"base", strings.Replace(good, "abcdef0", "XYZ", 1), `invalid base "XYZ": expected 7–40 lower-case hexadecimal characters`},
		{"notests", strings.Replace(good, `["x_test.go"]`, `[]`, 1), "empty test list"},
		{"abs", strings.Replace(good, "x_test.go", "/x_test.go", 1), `absolute test path "/x_test.go"`},
		{"unclean", strings.Replace(good, "x_test.go", "a/../x_test.go", 1), `unclean test path "a/../x_test.go"`},
		{"escape", strings.Replace(good, "x_test.go", "../x_test.go", 1), `test path "../x_test.go" leaves the repository root`},
		{"nopkgs", strings.Replace(good, `["./x"]`, `[]`, 1), "empty package list"},
		{"badpkg", strings.Replace(good, "./x", "x y", 1), `invalid package "x y": expected a path like ./package`},
		{"red", strings.Replace(good, `"test"`, `"zzz"`, 1), `invalid red "zzz": expected test or build`},
		{"dup", good + "\n" + good, `duplicate task identifier "a" (first seen on line 2)`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := bench.LoadTasks(strings.NewReader("\n" + c.in))
			if err == nil {
				t.Fatal("expected error")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %q, want substring %q", err, c.want)
			}
		})
	}
}
