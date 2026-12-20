package chat

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

// prefer-swarm-for-code 1.1, спека chat-swarm «Платный оркестратор отдаёт код рою» и
// «Что платный оркестратор делает сам».
func TestPaidCodeHint(t *testing.T) {
	t.Parallel()
	paid := func(kind config.Kind) config.Profile { return config.Profile{Kind: kind, Lane: config.LanePaid} }
	free := config.Profile{Kind: config.KindLocalStand, Lane: config.LaneFree}
	for _, tc := range []struct {
		name string
		m    turnModel
		want bool
	}{
		{"платный Claude", turnModel{mode: ModeBuild, profile: paid(config.KindClaudeSub)}, true},
		{"платный api", turnModel{mode: ModeBuild, profile: paid(config.KindAPI)}, true},
		{"набор предложит модель", turnModel{mode: ModeBuild, profile: paid(config.KindAPI), swarmToolchain: true}, true},
		{"бесплатная модель", turnModel{mode: ModeBuild, profile: free}, false},
		{"рой не объявлен", turnModel{mode: ModeBuild, profile: paid(config.KindClaudeSub), swarm: "no toolchain"}, false},
		{"режим Plan", turnModel{mode: ModePlan, profile: paid(config.KindClaudeSub), swarm: "Plan"}, false},
	} {
		got := systemPrompt(tc.m)
		if strings.Contains(got, paidCodePrompt) != tc.want {
			t.Errorf("%s: указание о коде %v, нужно %v", tc.name, !tc.want, tc.want)
		}
	}
	for _, part := range []string{
		"your own code is paid", "local model", "propose it with start_swarm, even if the code is small",
		"one or two existing lines", "a new function, method or branch is not such an edit", "no test can check it", "only about tests", "uncommitted changes", "ask you to do it here",
		"existing tests must change together with the behavior", "declined the swarm", "start_swarm returned an error that a corrected call cannot fix",
	} {
		if !strings.Contains(paidCodePrompt, part) {
			t.Errorf("в указании нет %q", part)
		}
	}
}

// Спека chat-swarm «Задача для роя без просьбы о тестах»: оба вида описания.
func TestSwarmSpecAboutTests(t *testing.T) {
	t.Parallel()
	for name, desc := range map[string]string{"с набором": startSwarmSpec.Description, "без набора": startSwarmToolchainSpec.Description} {
		if strings.Contains(desc, "a lot of code") {
			t.Errorf("%s: рой только для больших задач", name)
		}
		for _, part := range []string{"a test can check", "examples of input and result", "a separate agent writes the tests", "existing tests are frozen", "do not ask to write or change tests, do not say where or how to write them", "do not name the commands"} {
			if !strings.Contains(desc, part) {
				t.Errorf("%s: нет %q", name, part)
			}
		}
	}
}

// Спека chat-swarm «Команды набора для одного теста», сценарий «Описание для модели».
func TestSwarmSpecCommands(t *testing.T) {
	t.Parallel()
	desc, schema := startSwarmToolchainSpec.Description, string(startSwarmToolchainSpec.InputSchema)
	for _, part := range []string{"starts with its words", "`make test` allows `make test T=AnyTest`", "one test", "Leave a separate command of the full check out", "list that command (`./mvnw -B test`)", "time limit"} {
		if !strings.Contains(desc, part) {
			t.Errorf("описание commands: нет %q", part)
		}
	}
	if strings.Contains(desc, "the check command itself and the formatter") || !strings.Contains(schema, "without a test name") {
		t.Errorf("описание commands: %s\n%s", desc, schema)
	}
}
