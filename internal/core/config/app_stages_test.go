package config

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

// Примеры и проверки новых полей app.yaml: instructions и stage_profiles.

const appStagesValidExample = `instructions: |
  Answer in Russian.
stage_profiles:
  mr:
    require_full_rules: true
    stages:
      - id: test
        command: [go, test, -count=1, ./...]
        timeout_min: 30
      - id: review
        review:
          reviewers: [glm, gemini]
`

func appStagesWriteApp(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(AppPath(dir), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func appStagesLoad(t *testing.T, content string) AppSettings {
	t.Helper()
	dir := t.TempDir()
	appStagesWriteApp(t, dir, content)
	s, _, err := LoadApp(dir)
	if err != nil {
		t.Fatalf("LoadApp: %v\nфайл:\n%s", err, content)
	}
	return s
}

func appStagesExpectError(t *testing.T, content string, fragments ...string) {
	t.Helper()
	dir := t.TempDir()
	appStagesWriteApp(t, dir, content)
	_, _, err := LoadApp(dir)
	if err == nil {
		t.Fatalf("LoadApp: записано без ошибки, ждали фрагменты %q:\n%s", fragments, content)
	}
	for _, frag := range fragments {
		if !strings.Contains(err.Error(), frag) {
			t.Errorf("LoadApp: ошибка %q не содержит %q:\n%s", err.Error(), frag, content)
		}
	}
}

// Должен быть отказ и с другими фрагментами — порядок проверок.
func appStagesExpectErrorOnly(t *testing.T, content string, want string, unwanted ...string) {
	t.Helper()
	dir := t.TempDir()
	appStagesWriteApp(t, dir, content)
	_, _, err := LoadApp(dir)
	if err == nil {
		t.Fatalf("LoadApp: записано без ошибки, ждали %q:\n%s", want, content)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("LoadApp: ошибка %q не содержит %q:\n%s", err.Error(), want, content)
	}
	for _, frag := range unwanted {
		if strings.Contains(err.Error(), frag) {
			t.Errorf("LoadApp: ошибка %q не должна содержать %q:\n%s", err.Error(), frag, content)
		}
	}
}

func TestAppStagesValidExample(t *testing.T) {
	s := appStagesLoad(t, appStagesValidExample)
	if s.Instructions != "Answer in Russian.\n" {
		t.Fatalf("instructions: %q", s.Instructions)
	}
	prof, ok := s.StageProfiles["mr"]
	if !ok {
		t.Fatalf("профиля mr нет: %+v", s.StageProfiles)
	}
	if !prof.RequireFullRules {
		t.Errorf("require_full_rules не установлен: %+v", prof)
	}
	if len(prof.Stages) != 2 {
		t.Fatalf("этапов %d, ждали 2: %+v", len(prof.Stages), prof.Stages)
	}
	if prof.Stages[0].ID != "test" || !reflect.DeepEqual(prof.Stages[0].Command, []string{"go", "test", "-count=1", "./..."}) || prof.Stages[0].TimeoutMin != 30 || prof.Stages[0].Review != nil {
		t.Errorf("этап test: %+v", prof.Stages[0])
	}
	if prof.Stages[1].ID != "review" || prof.Stages[1].Command != nil || prof.Stages[1].Review == nil || !reflect.DeepEqual(prof.Stages[1].Review.Reviewers, []string{"glm", "gemini"}) {
		t.Errorf("этап review: %+v", prof.Stages[1])
	}
	if got, ok := s.StageProfile("mr"); !ok || !reflect.DeepEqual(got, prof) {
		t.Errorf("StageProfile: %+v, %v", got, ok)
	}
}

func TestAppStagesInstructionsBoundary(t *testing.T) {
	if MaxInstructionsBytes != 65536 {
		t.Fatalf("MaxInstructionsBytes = %d, ждали 65536", MaxInstructionsBytes)
	}
	// Ровно 65536 байт — допустимо.
	ok := appStagesLoad(t, "instructions: "+strings.Repeat("a", 65536)+"\n")
	if len(ok.Instructions) != 65536 {
		t.Fatalf("длина instructions: %d", len(ok.Instructions))
	}
	// 65537 байт — отказ с двумя обязательными фрагментами.
	appStagesExpectError(t,
		"instructions: "+strings.Repeat("a", 65537)+"\n",
		"instructions: ", "at most 65536 bytes")
	// Пустые instructions допустимы.
	if s := appStagesLoad(t, "instructions: \"\"\n"); s.Instructions != "" {
		t.Errorf("пустые instructions: %q", s.Instructions)
	}
}

func TestAppStagesValidationErrors(t *testing.T) {
	cases := []struct {
		name      string
		content   string
		fragments []string
	}{
		{
			name: "имя профиля с заглавной",
			content: `stage_profiles:
  MR:
    stages:
      - id: a
        command: [x]
`,
			fragments: []string{`stage_profiles: invalid profile name "MR"`},
		},
		{
			name: "имя профиля с подчёркиванием в начале",
			content: `stage_profiles:
  _mr:
    stages:
      - id: a
        command: [x]
`,
			fragments: []string{`stage_profiles: invalid profile name "_mr"`},
		},
		{
			name: "пустое имя профиля",
			content: `stage_profiles:
  "":
    stages:
      - id: a
        command: [x]
`,
			fragments: []string{`stage_profiles: invalid profile name ""`},
		},
		{
			name: "имя профиля с точкой",
			content: `stage_profiles:
  mr.prod:
    stages:
      - id: a
        command: [x]
`,
			fragments: []string{`stage_profiles: invalid profile name "mr.prod"`},
		},
		{
			name: "нет stages",
			content: `stage_profiles:
  mr:
    require_full_rules: true
`,
			fragments: []string{"stage_profiles.mr: no stages"},
		},
		{
			name: "пустой stages",
			content: `stage_profiles:
  mr:
    stages: []
`,
			fragments: []string{"stage_profiles.mr: no stages"},
		},
		{
			name: "пустой id этапа",
			content: `stage_profiles:
  mr:
    stages:
      - id: ""
        command: [x]
`,
			fragments: []string{"stage_profiles.mr: invalid stage id"},
		},
		{
			name: "id этапа с заглавной",
			content: `stage_profiles:
  mr:
    stages:
      - id: Test
        command: [x]
`,
			fragments: []string{"stage_profiles.mr: invalid stage id"},
		},
		{
			name: "id этапа с пробелом",
			content: `stage_profiles:
  mr:
    stages:
      - id: "bad id"
        command: [x]
`,
			fragments: []string{"stage_profiles.mr: invalid stage id"},
		},
		{
			name: "дубликат id этапа",
			content: `stage_profiles:
  mr:
    stages:
      - id: test
        command: [go]
      - id: test
        command: [make]
`,
			fragments: []string{"stage_profiles.mr: duplicate stage id test"},
		},
		{
			name: "и command, и review",
			content: `stage_profiles:
  mr:
    stages:
      - id: x
        command: [go]
        review:
          reviewers: [a, b]
`,
			fragments: []string{"stage_profiles.mr.x: set exactly one of command or review"},
		},
		{
			name: "ни command, ни review",
			content: `stage_profiles:
  mr:
    stages:
      - id: x
`,
			fragments: []string{"stage_profiles.mr.x: set exactly one of command or review"},
		},
		{
			name: "пустой первый элемент command",
			content: `stage_profiles:
  mr:
    stages:
      - id: x
        command: [""]
`,
			fragments: []string{"stage_profiles.mr.x: empty command"},
		},
		{
			name: "пробельный первый элемент command",
			content: `stage_profiles:
  mr:
    stages:
      - id: x
        command: ["  "]
`,
			fragments: []string{"stage_profiles.mr.x: empty command"},
		},
		{
			name: "абсолютный dir",
			content: `stage_profiles:
  mr:
    stages:
      - id: x
        command: [go]
        dir: /tmp
`,
			fragments: []string{"stage_profiles.mr.x: dir must be a relative path inside the project"},
		},
		{
			name: "dir с обратным слешем",
			content: `stage_profiles:
  mr:
    stages:
      - id: x
        command: [go]
        dir: 'sub\dir'
`,
			fragments: []string{"stage_profiles.mr.x: dir must be a relative path inside the project"},
		},
		{
			name: "dir с ..",
			content: `stage_profiles:
  mr:
    stages:
      - id: x
        command: [go]
        dir: ../outside
`,
			fragments: []string{"stage_profiles.mr.x: dir must be a relative path inside the project"},
		},
		{
			name: "dir с .. после Clean",
			content: `stage_profiles:
  mr:
    stages:
      - id: x
        command: [go]
        dir: sub/../../outside
`,
			fragments: []string{"stage_profiles.mr.x: dir must be a relative path inside the project"},
		},
		{
			name: "dir только ..",
			content: `stage_profiles:
  mr:
    stages:
      - id: x
        command: [go]
        dir: ..
`,
			fragments: []string{"stage_profiles.mr.x: dir must be a relative path inside the project"},
		},
		{
			name: "отрицательный timeout_min",
			content: `stage_profiles:
  mr:
    stages:
      - id: x
        command: [go]
        timeout_min: -1
`,
			fragments: []string{"stage_profiles.mr.x: timeout_min must not be negative"},
		},
		{
			name: "dir на этапе review",
			content: `stage_profiles:
  mr:
    stages:
      - id: x
        dir: sub
        review:
          reviewers: [a, b]
`,
			fragments: []string{"stage_profiles.mr.x: dir and timeout_min apply only to command"},
		},
		{
			name: "timeout_min на этапе review",
			content: `stage_profiles:
  mr:
    stages:
      - id: x
        timeout_min: 5
        review:
          reviewers: [a, b]
`,
			fragments: []string{"stage_profiles.mr.x: dir and timeout_min apply only to command"},
		},
		{
			name: "один ревьювер",
			content: `stage_profiles:
  mr:
    stages:
      - id: x
        review:
          reviewers: [glm]
`,
			fragments: []string{"stage_profiles.mr.x: review needs two different reviewers"},
		},
		{
			name: "три ревьювера",
			content: `stage_profiles:
  mr:
    stages:
      - id: x
        review:
          reviewers: [a, b, c]
`,
			fragments: []string{"stage_profiles.mr.x: review needs two different reviewers"},
		},
		{
			name: "дублирующиеся ревьюверы",
			content: `stage_profiles:
  mr:
    stages:
      - id: x
        review:
          reviewers: [glm, glm]
`,
			fragments: []string{"stage_profiles.mr.x: review needs two different reviewers"},
		},
		{
			name: "пустое имя ревьювера",
			content: `stage_profiles:
  mr:
    stages:
      - id: x
        review:
          reviewers: ["", gemini]
`,
			fragments: []string{"stage_profiles.mr.x: review needs two different reviewers"},
		},
		{
			name: "reviewers не заданы",
			content: `stage_profiles:
  mr:
    stages:
      - id: x
        review: {}
`,
			fragments: []string{"stage_profiles.mr.x: review needs two different reviewers"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			appStagesExpectError(t, c.content, c.fragments...)
		})
	}

	// Порядок: проверка «ровно один из» — раньше dir и timeout_min.
	appStagesExpectErrorOnly(t, `stage_profiles:
  mr:
    stages:
      - id: x
        command: [go]
        dir: /abs
        timeout_min: -1
        review:
          reviewers: [a, b]
`, "stage_profiles.mr.x: set exactly one of command or review",
		"dir must be a relative path", "timeout_min must not be negative")
	// Порядок: пустой command — раньше dir.
	appStagesExpectErrorOnly(t, `stage_profiles:
  mr:
    stages:
      - id: x
        command: [""]
        dir: /abs
        timeout_min: -1
`, "stage_profiles.mr.x: empty command",
		"dir must be a relative path", "timeout_min must not be negative")
	// Порядок: dir/timeout на review — раньше проверки ревьюверов.
	appStagesExpectErrorOnly(t, `stage_profiles:
  mr:
    stages:
      - id: x
        dir: sub
        review:
          reviewers: [only]
`, "stage_profiles.mr.x: dir and timeout_min apply only to command",
		"review needs two different reviewers")
	// Профили проверяются в отсортированном порядке имён.
	appStagesExpectErrorOnly(t, `stage_profiles:
  zzz:
  aaa:
`, "stage_profiles.aaa: no stages")
}

func TestAppStagesValidVariants(t *testing.T) {
	// Один и тот же id в разных профилях допустим.
	s := appStagesLoad(t, `stage_profiles:
  mr:
    stages:
      - id: test
        command: [go]
  ci:
    stages:
      - id: test
        command: [make]
`)
	if len(s.StageProfiles) != 2 || len(s.StageProfiles["mr"].Stages) != 1 || len(s.StageProfiles["ci"].Stages) != 1 {
		t.Fatalf("одинаковые id в разных профилях: %+v", s.StageProfiles)
	}
	// dir: пустой, ., sub/dir и путь, сходящийся к внутреннему после Clean; timeout_min 0.
	s = appStagesLoad(t, `stage_profiles:
  mr:
    stages:
      - id: a
        command: [go]
      - id: b
        command: [go]
        dir: .
      - id: c
        command: [go]
        dir: sub/dir
        timeout_min: 0
      - id: d
        command: [go]
        dir: a/../b
`)
	if len(s.StageProfiles["mr"].Stages) != 4 {
		t.Fatalf("dir-варианты: %+v", s.StageProfiles["mr"])
	}
}

func TestAppStagesUnknownKeyComand(t *testing.T) {
	// Строгий разбор: опечатка comand внутри этапа не должна молчать.
	appStagesExpectError(t, `stage_profiles:
  mr:
    stages:
      - id: a
        comand: [x]
`, "comand")
	// И опечатка внутри профиля тоже.
	appStagesExpectError(t, `stage_profiles:
  mr:
    require_full_rule: true
    stages:
      - id: a
        command: [x]
`, "require_full_rule")
}

func TestAppStagesOldConfigAndMissing(t *testing.T) {
	// Старый app.yaml без новых ключей загружается как раньше.
	s := appStagesLoad(t, `orchestrator: stand
allowed_commands: [npm test]
snapshot_days: 45
new_chat_mode: plan
new_chat_permissions: allow
swarm_sandbox: true
`)
	if s.Orchestrator != "stand" || !reflect.DeepEqual(s.AllowedCommands, []string{"npm test"}) ||
		s.SnapshotDays != 45 || s.NewChatMode != "plan" || s.NewChatPermissions != "allow" || !s.SwarmSandbox {
		t.Fatalf("старые поля: %+v", s)
	}
	if s.Instructions != "" {
		t.Errorf("instructions: %q", s.Instructions)
	}
	if s.StageProfiles != nil {
		t.Errorf("stage_profiles не nil: %+v", s.StageProfiles)
	}
	// Нет файла — пустые настройки.
	dir := t.TempDir()
	s, f, err := LoadApp(dir)
	if err != nil || s.Instructions != "" || s.StageProfiles != nil || s.Orchestrator != "" || f.Version != "" || f.Path != AppPath(dir) {
		t.Fatalf("пусто: %+v %+v %v", s, f, err)
	}
	if _, ok := s.StageProfile("mr"); ok {
		t.Error("StageProfile у пустых настроек нашёл профиль")
	}
}

func TestAppStagesStageProfileCopy(t *testing.T) {
	orig := AppSettings{
		Instructions: "x",
		StageProfiles: map[string]StageProfile{
			"mr": {
				RequireFullRules: true,
				Stages: []Stage{
					{ID: "test", Command: []string{"go", "test"}, Dir: "sub", TimeoutMin: 30},
					{ID: "review", Review: &ReviewStage{Reviewers: []string{"glm", "gemini"}}},
				},
			},
		},
	}
	want := orig.StageProfiles["mr"]
	origReview := orig.StageProfiles["mr"].Stages[1].Review

	got, ok := orig.StageProfile("mr")
	if !ok {
		t.Fatal("профиль mr не найден")
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("копия отличается: %+v", got)
	}
	if got.Stages[1].Review == origReview {
		t.Error("Review — тот же указатель, что и в настройках")
	}
	// Изменения результата не должны проникать в настройки.
	got.RequireFullRules = false
	got.Stages[0].ID = "mutated"
	got.Stages[0].Command[0] = "changed"
	got.Stages[0].Command = append(got.Stages[0].Command, "extra")
	got.Stages[0].Dir = "elsewhere"
	got.Stages[0].TimeoutMin = -5
	got.Stages[1].Review.Reviewers[0] = "mutated"
	got.Stages[1].Review.Reviewers = append(got.Stages[1].Review.Reviewers, "extra")
	got.Stages = append(got.Stages, Stage{ID: "extra", Command: []string{"x"}})

	again, ok := orig.StageProfile("mr")
	// Ожидаемые значения — независимые литералы, а не снимок до мутации:
	// снимок делил бы слайсы с настройками и пропустил бы общий срез.
	checkUnchanged := func(name string, prof StageProfile) {
		t.Helper()
		if !prof.RequireFullRules || len(prof.Stages) != 2 ||
			prof.Stages[0].ID != "test" || !reflect.DeepEqual(prof.Stages[0].Command, []string{"go", "test"}) ||
			prof.Stages[0].Dir != "sub" || prof.Stages[0].TimeoutMin != 30 ||
			prof.Stages[1].Review == nil || !reflect.DeepEqual(prof.Stages[1].Review.Reviewers, []string{"glm", "gemini"}) {
			t.Errorf("%s изменились через копию: %+v", name, prof)
		}
	}
	if !ok {
		t.Fatal("после мутации профиль mr не найден")
	}
	checkUnchanged("повторный StageProfile", again)
	if !reflect.DeepEqual(again, want) {
		t.Errorf("повторная копия отличается от исходной: %+v", again)
	}
	checkUnchanged("карта настроек", orig.StageProfiles["mr"])
	if _, ok := orig.StageProfile("nope"); ok {
		t.Error("несуществующий профиль найден")
	}
	if _, ok := (AppSettings{}).StageProfile("mr"); ok {
		t.Error("пустые настройки вернули профиль")
	}
}

func TestAppStagesSaveAppKeepsStageProfiles(t *testing.T) {
	dir := t.TempDir()
	appStagesWriteApp(t, dir, "snapshot_days: 30\n"+appStagesValidExample)
	cur, err := ReadFile(AppPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SaveApp(dir, cur.Version, []Edit{{Key: []string{"snapshot_days"}, Value: 45}}); err != nil {
		t.Fatal(err)
	}
	s, _, err := LoadApp(dir)
	if err != nil || s.SnapshotDays != 45 {
		t.Fatalf("после правки snapshot_days: %+v %v", s, err)
	}
	prof, ok := s.StageProfiles["mr"]
	if !ok || !prof.RequireFullRules || len(prof.Stages) != 2 ||
		!reflect.DeepEqual(prof.Stages[0].Command, []string{"go", "test", "-count=1", "./..."}) ||
		prof.Stages[1].Review == nil || !reflect.DeepEqual(prof.Stages[1].Review.Reviewers, []string{"glm", "gemini"}) ||
		s.Instructions != "Answer in Russian.\n" {
		t.Fatalf("stage_profiles после правки старого поля: %+v instructions %q", s.StageProfiles, s.Instructions)
	}
	data, err := os.ReadFile(AppPath(dir))
	if err != nil || !strings.Contains(string(data), "stage_profiles:") || !strings.Contains(string(data), "snapshot_days: 45") {
		t.Fatalf("файл после правки:\n%s %v", data, err)
	}
}

func TestAppStagesSaveAppCreatesInstructions(t *testing.T) {
	dir := t.TempDir()
	appStagesWriteApp(t, dir, "orchestrator: stand\n")
	cur, err := ReadFile(AppPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SaveApp(dir, cur.Version, []Edit{{Key: []string{"instructions"}, Value: "Answer in Russian."}}); err != nil {
		t.Fatal(err)
	}
	s, _, err := LoadApp(dir)
	if err != nil || s.Instructions != "Answer in Russian." || s.Orchestrator != "stand" {
		t.Fatalf("после создания instructions: %+v %v", s, err)
	}
	data, err := os.ReadFile(AppPath(dir))
	if err != nil || !strings.Contains(string(data), "instructions:") {
		t.Fatalf("файл без instructions:\n%s %v", data, err)
	}
}

func TestAppStagesSaveAppRefusesBothCommandAndReview(t *testing.T) {
	dir := t.TempDir()
	appStagesWriteApp(t, dir, appStagesValidExample)
	before, err := os.ReadFile(AppPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	cur, err := ReadFile(AppPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	_, err = SaveApp(dir, cur.Version, []Edit{{
		Key: []string{"stage_profiles"},
		Value: map[string]any{
			"mr": map[string]any{
				"require_full_rules": true,
				"stages": []any{
					map[string]any{
						"id":      "test",
						"command": []string{"go", "test"},
						"review": map[string]any{
							"reviewers": []string{"glm", "gemini"},
						},
					},
				},
			},
		},
	}})
	if err == nil || !strings.Contains(err.Error(), "stage_profiles.mr.test: set exactly one of command or review") {
		t.Fatalf("правку с command и review не отказали: %v", err)
	}
	after, err := os.ReadFile(AppPath(dir))
	if err != nil || string(after) != string(before) {
		t.Fatalf("файл изменён после отказа:\n%s\nждали:\n%s", after, before)
	}
}

func TestAppStagesProfilesYAMLRefusesAppOnlyKeys(t *testing.T) {
	const appOnly = "can be set only in the app settings (~/.config/fibe/app.yaml)"

	t.Run("global instructions", func(t *testing.T) {
		dir := t.TempDir()
		dsWrite(t, GlobalPath(dir), "instructions: hello\n")
		if _, err := Load(dir, ""); err == nil || !strings.Contains(err.Error(), "instructions "+appOnly) {
			t.Fatalf("global instructions: %v", err)
		}
	})

	t.Run("global stage_profiles", func(t *testing.T) {
		dir := t.TempDir()
		dsWrite(t, GlobalPath(dir), `stage_profiles:
  mr:
    stages:
      - id: test
        command: [go, test]
`)
		if _, err := Load(dir, ""); err == nil || !strings.Contains(err.Error(), "stage_profiles "+appOnly) {
			t.Fatalf("global stage_profiles: %v", err)
		}
	})

	t.Run("project instructions", func(t *testing.T) {
		global, repo := t.TempDir(), t.TempDir()
		dsWrite(t, RepoPath(repo), "instructions: hello\n")
		if _, err := Load(global, repo); err == nil || !strings.Contains(err.Error(), "instructions "+appOnly) {
			t.Fatalf("project instructions: %v", err)
		}
	})

	t.Run("project stage_profiles", func(t *testing.T) {
		global, repo := t.TempDir(), t.TempDir()
		dsWrite(t, RepoPath(repo), `stage_profiles:
  mr:
    stages:
      - id: test
        command: [go, test]
`)
		if _, err := Load(global, repo); err == nil || !strings.Contains(err.Error(), "stage_profiles "+appOnly) {
			t.Fatalf("project stage_profiles: %v", err)
		}
	})

	t.Run("instructions раньше stage_profiles", func(t *testing.T) {
		dir := t.TempDir()
		dsWrite(t, GlobalPath(dir), "stage_profiles: {}\ninstructions: hello\n")
		_, err := Load(dir, "")
		if err == nil || !strings.Contains(err.Error(), "instructions "+appOnly) || strings.Contains(err.Error(), "stage_profiles "+appOnly) {
			t.Fatalf("порядок ключей: %v", err)
		}
	})

	t.Run("без ключей как прежде", func(t *testing.T) {
		dir := t.TempDir()
		dsWrite(t, GlobalPath(dir), "gate_cmd: make check\nprofiles:\n  stand:\n    kind: local_stand\n    family: qwen\n")
		cfg, err := Load(dir, "")
		if err != nil || cfg.GateCmd != "make check" {
			t.Fatalf("обычный profiles.yaml: %+v %v", cfg, err)
		}
	})

	t.Run("Save global отказывает", func(t *testing.T) {
		dir := t.TempDir()
		dsWrite(t, GlobalPath(dir), "gate_cmd: make\n")
		before := wrRead(t, GlobalPath(dir))
		cur, err := ReadFile(GlobalPath(dir))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Save(dir, "", false, cur.Version, []Edit{{Key: []string{"stage_profiles"}, Value: map[string]any{}}}); err == nil || !strings.Contains(err.Error(), "stage_profiles "+appOnly) {
			t.Fatalf("Save stage_profiles: %v", err)
		}
		if got := wrRead(t, GlobalPath(dir)); got != before {
			t.Fatalf("файл изменён после отказа:\n%s", got)
		}
	})

	t.Run("Save project отказывает", func(t *testing.T) {
		global, repo := t.TempDir(), t.TempDir()
		dsWrite(t, RepoPath(repo), "gate_cmd: make\n")
		before := wrRead(t, RepoPath(repo))
		cur, err := ReadFile(RepoPath(repo))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Save(global, repo, true, cur.Version, []Edit{{Key: []string{"instructions"}, Value: "hello"}}); err == nil || !strings.Contains(err.Error(), "instructions "+appOnly) {
			t.Fatalf("Save instructions: %v", err)
		}
		if got := wrRead(t, RepoPath(repo)); got != before {
			t.Fatalf("файл изменён после отказа:\n%s", got)
		}
	})
}

func TestAppStagesCheckAppOnlyKeys(t *testing.T) {
	if err := checkAppOnlyKeys([]byte("instructions: hello\n")); err == nil || !strings.Contains(err.Error(), "instructions can be set only in the app settings (~/.config/fibe/app.yaml)") {
		t.Errorf("instructions: %v", err)
	}
	if err := checkAppOnlyKeys([]byte("stage_profiles: {}\n")); err == nil || !strings.Contains(err.Error(), "stage_profiles can be set only in the app settings (~/.config/fibe/app.yaml)") {
		t.Errorf("stage_profiles: %v", err)
	}
	if err := checkAppOnlyKeys([]byte("gate_cmd: make\n")); err != nil {
		t.Errorf("обычный ключ: %v", err)
	}
	// Ошибка синтаксиса YAML — не дело этой проверки: её назовёт основной разбор.
	if err := checkAppOnlyKeys([]byte("instructions: [\n")); err != nil {
		t.Errorf("синтаксическая ошибка должна игнорироваться: %v", err)
	}
	// Порядок фиксированный: instructions раньше stage_profiles.
	err := checkAppOnlyKeys([]byte("stage_profiles: {}\ninstructions: hello\n"))
	if err == nil || !strings.Contains(err.Error(), "instructions can be set only in the app settings") || strings.Contains(err.Error(), "stage_profiles can be set only") {
		t.Errorf("порядок: %v", err)
	}
}
