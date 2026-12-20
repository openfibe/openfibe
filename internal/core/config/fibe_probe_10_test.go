package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

// Проба: таблица ошибок проверки этапов через LoadApp.
func probe10Load(t *testing.T, yaml string) (config.AppSettings, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "app.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	s, _, err := config.LoadApp(dir)
	return s, err
}

func TestProbe10StageValidation(t *testing.T) {
	cases := []struct{ name, yaml, want string }{
		{"empty name", "stage_profiles:\n  \"\":\n    stages:\n      - {id: a, command: [x]}\n", "stage_profiles: invalid profile name"},
		{"upper name", "stage_profiles:\n  Mr:\n    stages:\n      - {id: a, command: [x]}\n", "stage_profiles: invalid profile name"},
		{"dash name", "stage_profiles:\n  \"-a\":\n    stages:\n      - {id: a, command: [x]}\n", "stage_profiles: invalid profile name"},
		{"no stages", "stage_profiles:\n  mr:\n    stages: []\n", "stage_profiles.mr: no stages"},
		{"missing stages", "stage_profiles:\n  mr:\n    require_full_rules: true\n", "stage_profiles.mr: no stages"},
		{"bad id", "stage_profiles:\n  mr:\n    stages:\n      - {id: A, command: [x]}\n", "stage_profiles.mr: invalid stage id"},
		{"empty id", "stage_profiles:\n  mr:\n    stages:\n      - {command: [x]}\n", "stage_profiles.mr: invalid stage id"},
		{"dup id", "stage_profiles:\n  mr:\n    stages:\n      - {id: a, command: [x]}\n      - {id: a, command: [y]}\n", "stage_profiles.mr: duplicate stage id a"},
		{"both", "stage_profiles:\n  mr:\n    stages:\n      - {id: a, command: [x], review: {reviewers: [p, q]}}\n", "stage_profiles.mr.a: set exactly one of command or review"},
		{"neither", "stage_profiles:\n  mr:\n    stages:\n      - {id: a}\n", "stage_profiles.mr.a: set exactly one of command or review"},
		{"blank command", "stage_profiles:\n  mr:\n    stages:\n      - {id: a, command: [\"  \", x]}\n", "stage_profiles.mr.a: empty command"},
		{"empty first", "stage_profiles:\n  mr:\n    stages:\n      - {id: a, command: [\"\"]}\n", "stage_profiles.mr.a: empty command"},
		{"abs dir", "stage_profiles:\n  mr:\n    stages:\n      - {id: a, command: [x], dir: /abs}\n", "stage_profiles.mr.a: dir must be a relative path inside the project"},
		{"dotdot dir", "stage_profiles:\n  mr:\n    stages:\n      - {id: a, command: [x], dir: ../x}\n", "dir must be a relative path inside the project"},
		{"deep dotdot", "stage_profiles:\n  mr:\n    stages:\n      - {id: a, command: [x], dir: a/../../x}\n", "dir must be a relative path inside the project"},
		{"backslash", "stage_profiles:\n  mr:\n    stages:\n      - {id: a, command: [x], dir: 'a\\b'}\n", "dir must be a relative path inside the project"},
		{"neg timeout", "stage_profiles:\n  mr:\n    stages:\n      - {id: a, command: [x], timeout_min: -1}\n", "stage_profiles.mr.a: timeout_min must not be negative"},
		{"review dir", "stage_profiles:\n  mr:\n    stages:\n      - {id: a, dir: sub, review: {reviewers: [p, q]}}\n", "stage_profiles.mr.a: dir and timeout_min apply only to command"},
		{"review timeout", "stage_profiles:\n  mr:\n    stages:\n      - {id: a, timeout_min: 5, review: {reviewers: [p, q]}}\n", "stage_profiles.mr.a: dir and timeout_min apply only to command"},
		{"one reviewer", "stage_profiles:\n  mr:\n    stages:\n      - {id: a, review: {reviewers: [p]}}\n", "stage_profiles.mr.a: review needs two different reviewers"},
		{"three reviewers", "stage_profiles:\n  mr:\n    stages:\n      - {id: a, review: {reviewers: [p, q, r]}}\n", "review needs two different reviewers"},
		{"same reviewers", "stage_profiles:\n  mr:\n    stages:\n      - {id: a, review: {reviewers: [p, p]}}\n", "review needs two different reviewers"},
		{"empty reviewer", "stage_profiles:\n  mr:\n    stages:\n      - {id: a, review: {reviewers: [p, \"\"]}}\n", "review needs two different reviewers"},
		{"no reviewers", "stage_profiles:\n  mr:\n    stages:\n      - {id: a, review: {}}\n", "review needs two different reviewers"},
		{"unknown key", "stage_profiles:\n  mr:\n    stages:\n      - {id: a, comand: [x]}\n", "comand"},
		{"unknown profile key", "stage_profiles:\n  mr:\n    bogus: 1\n    stages:\n      - {id: a, command: [x]}\n", "bogus"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := probe10Load(t, c.yaml)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want %q, got %v", c.want, err)
			}
		})
	}
}

func TestProbe10StageValidOK(t *testing.T) {
	y := "stage_profiles:\n  a_b-1:\n    stages:\n      - {id: x, command: [go], dir: ''}\n      - {id: y, command: [go], dir: .}\n      - {id: z, command: [go], dir: sub/dir, timeout_min: 0}\n      - {id: w, command: [go], dir: a/../b}\n  \"0x\":\n    stages:\n      - {id: x, review: {reviewers: [p, q]}}\n"
	s, err := probe10Load(t, y)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.StageProfiles) != 2 || len(s.StageProfiles["a_b-1"].Stages) != 4 {
		t.Fatalf("%+v", s.StageProfiles)
	}
}

// Ошибки детерминированы: из нескольких плохих профилей называется первый по имени.
func TestProbe10DeterministicOrder(t *testing.T) {
	y := "stage_profiles:\n  zz:\n    stages: []\n  aa:\n    stages: []\n  mm:\n    stages: []\n"
	for i := 0; i < 20; i++ {
		_, err := probe10Load(t, y)
		if err == nil || !strings.Contains(err.Error(), "stage_profiles.aa: no stages") {
			t.Fatalf("%v", err)
		}
	}
}
