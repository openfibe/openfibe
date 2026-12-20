package chat_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
)

// warn-unavailable-helpers: профиль субагентов поиска и готовность поиска и роя.

// hlpStand — сервер моделей: считает запросы и отвечает answer; nil — живой стенд.
func hlpStand(t *testing.T, answer http.HandlerFunc) (url string, asked *atomic.Int64) {
	t.Helper()
	asked = &atomic.Int64{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/v1/models" {
			t.Errorf("проверка спросила %s %s", r.Method, r.URL.Path)
		}
		if answer != nil {
			answer(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"m"}]}`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL, asked
}

// hlpDead — адрес, на котором никто не слушает.
func hlpDead() string {
	srv := httptest.NewServer(nil)
	defer srv.Close()
	return srv.URL
}

func hlpLocal(url string) config.Profile {
	return config.Profile{Kind: config.KindLocalStand, Lane: config.LaneFree, BaseURL: url, Model: "m", ContextWindow: 32768}
}

func hlpPaid() config.Profile {
	return config.Profile{Kind: config.KindClaudeSub, Lane: config.LanePaid, Model: "opus"}
}

// hlpNew — диалог в проекте files с конфигом cfg; рой — стаб.
func hlpNew(t *testing.T, files map[string]string, cfg *config.Config, extra func(*chat.Options)) (*chtEnv, string, func(args ...string) string) {
	t.Helper()
	e := chtNew(t, chtNewStand(t, chtSteps(chtText("ок"))), func(o *chat.Options) {
		o.Swarm, o.HelpersTimeout = &swmEngine{}, 300*time.Millisecond
		if extra != nil {
			extra(o)
		}
	})
	e.load = func(string) (*config.Config, error) { return cfg, nil }
	e.restart()
	git := stlGit(e, files)
	return e, e.create(), git
}

func hlpGet(e *chtEnv, id string) chat.Helpers {
	e.t.Helper()
	h, err := e.svc.Helpers(context.Background(), id)
	e.must(err)
	return h
}

var hlpGo = map[string]string{"go.mod": "module x\n"}

func TestHelpers(t *testing.T) {
	t.Parallel()
	live, _ := hlpStand(t, nil)
	dead := hlpDead()
	ok := chat.Helper{Profile: "stand", Address: live}
	for _, tt := range []struct {
		name     string
		def      string
		profiles map[string]config.Profile
		modes    *config.Modes
		plan     bool
		want     chat.Helpers
	}{
		{"всё готово", "stand", map[string]config.Profile{"stand": hlpLocal(live), "paid": hlpPaid()}, nil, false,
			chat.Helpers{DefaultLocal: "stand", Explore: ok, Swarm: ok}},
		{"стенд не отвечает", "stand", map[string]config.Profile{"stand": hlpLocal(dead), "paid": hlpPaid()}, nil, false,
			chat.Helpers{DefaultLocal: "stand", Explore: chat.Helper{Profile: "stand", Address: dead, Problem: chat.HelperUnreachable},
				Swarm: chat.Helper{Profile: "stand", Address: dead, Problem: chat.HelperUnreachable}}},
		{"битый default_local, есть запасной", "basalt", map[string]config.Profile{"stand": hlpLocal(live), "paid": hlpPaid()}, nil, false,
			chat.Helpers{DefaultLocal: "basalt", DefaultProblem: chat.HelperMissing, Explore: ok, Swarm: chat.Helper{Profile: "basalt", Problem: chat.HelperMissing}}},
		{"битый default_local, годных два", "basalt", map[string]config.Profile{"a": hlpLocal(live), "b": hlpLocal(live), "paid": hlpPaid()}, nil, false,
			chat.Helpers{DefaultLocal: "basalt", DefaultProblem: chat.HelperMissing, Explore: chat.Helper{Problem: chat.HelperNotChosen},
				Swarm: chat.Helper{Profile: "basalt", Problem: chat.HelperMissing}}},
		{"локальных моделей нет", "", map[string]config.Profile{"paid": hlpPaid()}, nil, false,
			chat.Helpers{DefaultProblem: chat.HelperUnset, Explore: chat.Helper{Problem: chat.HelperUnset}, Swarm: chat.Helper{Problem: chat.HelperUnset}}},
		{"default_local пуст, годный один", "", map[string]config.Profile{"stand": hlpLocal(live), "paid": hlpPaid()}, nil, false,
			chat.Helpers{DefaultProblem: chat.HelperUnset, Explore: ok, Swarm: ok}},
		{"default_local без адреса", "empty", map[string]config.Profile{"empty": hlpLocal(""), "stand": hlpLocal(live), "paid": hlpPaid()}, nil, false,
			chat.Helpers{DefaultLocal: "empty", DefaultProblem: chat.HelperUnusable, Explore: ok, Swarm: chat.Helper{Profile: "empty", Problem: chat.HelperUnusable}}},
		{"режим задаёт свой профиль роя", "basalt", map[string]config.Profile{"stand": hlpLocal(live), "paid": hlpPaid()},
			&config.Modes{Balanced: &config.ModeSettings{Local: "stand"}}, false,
			chat.Helpers{DefaultLocal: "basalt", DefaultProblem: chat.HelperMissing, Explore: ok, Swarm: ok}},
		{"нет платного профиля режима", "stand", map[string]config.Profile{"stand": hlpLocal(live), "paid": hlpPaid()},
			&config.Modes{Balanced: &config.ModeSettings{Paid: "gone"}}, false,
			chat.Helpers{DefaultLocal: "stand", Explore: ok, Swarm: chat.Helper{Profile: "gone", Problem: chat.HelperMissing}}},
		{"Plan", "basalt", map[string]config.Profile{"stand": hlpLocal(live), "paid": hlpPaid()}, nil, true,
			chat.Helpers{DefaultLocal: "basalt", DefaultProblem: chat.HelperMissing, Explore: ok}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.Config{DefaultLocal: tt.def, Profiles: tt.profiles}
			if tt.modes != nil {
				cfg.Modes = *tt.modes
			}
			e, id, _ := hlpNew(t, hlpGo, cfg, nil)
			if tt.plan {
				e.must(e.svc.SetMode(context.Background(), id, chat.ModePlan))
			}
			got := hlpGet(e, id)
			for _, h := range []*chat.Helper{&got.Explore, &got.Swarm} {
				if h.Problem == chat.HelperUnreachable && h.Detail == "" {
					t.Error("у неответившего стенда нет подробности")
				}
				h.Detail = ""
			}
			if got != tt.want {
				t.Errorf("готовность:\n%+v\nнужно:\n%+v", got, tt.want)
			}
		})
	}
}

// Сценарии «Рой недоступен в проекте» и «Набор предложит модель».
func TestHelpersSwarmInProject(t *testing.T) {
	t.Parallel()
	live, _ := hlpStand(t, nil)
	cfg := &config.Config{DefaultLocal: "stand", Profiles: map[string]config.Profile{"stand": hlpLocal(live), "paid": hlpPaid()}}
	save := func(o *chat.Options) {
		o.SaveToolchain = func(string, config.ToolchainConfig, int) error { return nil }
	}
	e, id, _ := hlpNew(t, map[string]string{"pom.xml": "<project/>\n", ".fibe/profiles.yaml": "gate_timeout_min: 5\n"}, cfg, save)
	why := e.open(id).Swarm.Unavailable
	if h := hlpGet(e, id); h.Swarm.Problem != chat.HelperProject || why == "" || h.Swarm.Detail != why || h.Explore.Problem != "" {
		t.Errorf("конфиг под git без набора: %+v, у кнопки %q", h, why)
	}
	e, id, _ = hlpNew(t, map[string]string{"pom.xml": "<project/>\n"}, cfg, save)
	if h := hlpGet(e, id); h.Swarm.Problem != "" {
		t.Errorf("набор предложит модель: %+v", h.Swarm)
	}
}

// Сценарий «Один стенд у поиска и роя»: один запрос, хвостовой «/» адреса не различает.
func TestHelpersAskSharedStandOnce(t *testing.T) {
	t.Parallel()
	url, asked := hlpStand(t, nil)
	cfg := &config.Config{DefaultLocal: "a", Profiles: map[string]config.Profile{"a": hlpLocal(url), "b": hlpLocal(url + "/"), "paid": hlpPaid()},
		Modes: config.Modes{Balanced: &config.ModeSettings{Local: "b"}}}
	e, id, _ := hlpNew(t, hlpGo, cfg, nil)
	if h := hlpGet(e, id); h.Explore.Problem != "" || h.Swarm.Problem != "" || asked.Load() != 1 {
		t.Errorf("запросов %d, готовность %+v", asked.Load(), h)
	}
}

// Сценарий «Недоверенный конфиг»: к адресу из конфига под git запроса нет.
func TestHelpersUntrustedConfig(t *testing.T) {
	t.Parallel()
	url, asked := hlpStand(t, nil)
	cfg := &config.Config{DefaultLocal: "stand", Profiles: map[string]config.Profile{"stand": hlpLocal(url), "paid": hlpPaid()}}
	files := map[string]string{"go.mod": "module x\n", ".fibe/profiles.yaml": "default_local: stand\n"}
	e, id, _ := hlpNew(t, files, cfg, nil)
	cfg.RepoExec, cfg.RepoDir = []string{"profiles.stand.base_url"}, e.root
	h := hlpGet(e, id)
	for name, x := range map[string]chat.Helper{"поиск": h.Explore, "рой": h.Swarm} {
		if x.Problem != chat.HelperConfig || !strings.Contains(x.Detail, "tracked by git") {
			t.Errorf("%s: %+v", name, x)
		}
	}
	if asked.Load() != 0 {
		t.Errorf("запросов на недоверенный адрес: %d", asked.Load())
	}
}

// Сценарии «Зависший стенд» и «Ход не ждёт проверку».
func TestHelpersDoNotHoldTurn(t *testing.T) {
	t.Parallel()
	asked, release := make(chan struct{}, 1), make(chan struct{})
	url, _ := hlpStand(t, func(_ http.ResponseWriter, r *http.Request) {
		asked <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	defer close(release)
	cfg := &config.Config{DefaultLocal: "stand", Profiles: map[string]config.Profile{"stand": hlpLocal(url), "paid": hlpPaid()}}
	e, id, _ := hlpNew(t, hlpGo, cfg, func(o *chat.Options) { o.HelpersTimeout = 2 * time.Second })
	cfg.Profiles["main"] = hlpLocal(e.stand.url)
	e.must(e.svc.SetModel(context.Background(), id, "main"))
	done := make(chan chat.Helpers, 1)
	go func() {
		h, _ := e.svc.Helpers(context.Background(), id)
		done <- h
	}()
	<-asked
	e.send(id, "привет")
	e.ended(id, 1)
	select {
	case <-done:
		t.Fatal("проверка кончилась раньше хода: тест ничего не доказывает")
	default:
	}
	select {
	case h := <-done:
		if h.Explore.Problem != chat.HelperUnreachable {
			t.Errorf("зависший стенд: %+v", h.Explore)
		}
	case <-time.After(chtWait):
		t.Fatal("проверка не уложилась в срок")
	}
}

// Требование «Профиль субагентов поиска»: запасной профиль, несколько годных, исправный default_local.
func TestExploreProfile(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, def string
		names     []string
		want      string // "" — explore не объявлен
	}{
		{"запасной", "basalt", []string{"stand"}, "stand"},
		{"годных несколько", "basalt", []string{"a", "b"}, ""},
		{"единственный другой — платный", "basalt", []string{"paid"}, ""},
		{"исправный default_local", "b", []string{"a", "b"}, "b"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			x := &agtExplorer{run: func(context.Context, executor.ExecRequest) (executor.ExecResult, error) {
				return executor.ExecResult{ResultText: "нашёл"}, nil
			}}
			st := chtNewStand(t, chtSteps(chtCalls(agtExplore("e1", "ищи")), chtText("ок")))
			e := chtNew(t, st, agtUse(x))
			cfg := &config.Config{DefaultLocal: tt.def, Profiles: map[string]config.Profile{
				"lead": {Kind: config.KindAPI, Format: config.FormatAnthropic, Lane: config.LaneFree, BaseURL: st.url, Model: "lead", ContextWindow: 32768}}}
			for _, n := range tt.names {
				p := hlpLocal(st.url)
				p.Model = n
				if n == "paid" {
					p.Lane = config.LanePaid
				}
				cfg.Profiles[n] = p
			}
			file := e.path(".fibe/profiles.yaml")
			e.must(os.MkdirAll(e.path(".fibe"), 0o755))
			e.must(os.WriteFile(file, []byte("default_local: "+tt.def+"\n"), 0o644))
			e.load = func(string) (*config.Config, error) { return cfg, nil }
			e.restart()
			id := e.create()
			e.must(e.svc.SetModel(context.Background(), id, "lead"))
			e.send(id, "где это?")
			e.ended(id, 1)
			declared := slices.Contains(swmTools(st.all()[0]), "explore")
			got := ""
			if len(x.asked) > 0 {
				got = x.asked[0].Profile.Model
			}
			if declared != (tt.want != "") || got != tt.want {
				t.Errorf("объявлен %v, профиль %q", declared, got)
			}
			if b, _ := os.ReadFile(file); string(b) != "default_local: "+tt.def+"\n" {
				t.Errorf("конфиг изменён: %s", b)
			}
		})
	}
}
