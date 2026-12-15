package chat

// Готовность дешёвых помощников диалога — поиска на локальной модели и роя
// (warn-unavailable-helpers): без них платная модель молча делает всё сама.

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/stand"
)

const defaultHelpersTimeout = 5 * time.Second

// HelperProblem — почему помощник не готов; "" — готов.
type HelperProblem string

const (
	HelperUnset       HelperProblem = "unset"       // не настроен: в конфиге нет ни имени, ни профилей
	HelperNotChosen   HelperProblem = "not_chosen"  // default_local не годится, замены нет или их несколько
	HelperMissing     HelperProblem = "missing"     // профиля с таким именем нет
	HelperUnusable    HelperProblem = "unusable"    // профиль — не бесплатный local_stand с адресом
	HelperUnreachable HelperProblem = "unreachable" // стенд не отвечает
	HelperConfig      HelperProblem = "config"      // конфиг репозитория нельзя использовать (run.CheckRepoTrust)
	HelperProject     HelperProblem = "project"     // рой недоступен в проекте
)

// Helper — готовность одного помощника. Detail — текст ошибки ядра.
type Helper struct {
	Profile string
	Address string // адрес стенда профиля
	Problem HelperProblem
	Detail  string
}

// Helpers — готовность поиска и роя диалога. DefaultProblem отдельно от Explore: поиск
// на запасном профиле готов, хотя default_local сломан.
type Helpers struct {
	DefaultLocal   string // как в конфиге
	DefaultProblem HelperProblem
	Explore        Helper
	Swarm          Helper // в режиме Plan — всегда готов
}

// Helpers проверяет помощников диалога id. У стенда спрашивается только список моделей;
// замок диалога не берётся, поэтому ход проверку не ждёт.
func (s *Service) Helpers(ctx context.Context, id string) (Helpers, error) {
	x, err := s.opts.Store.Session(ctx, id)
	if err != nil {
		return Helpers{}, err
	}
	cfg, err := s.opts.Config(x.Repo)
	if err != nil {
		return Helpers{}, err
	}
	h := Helpers{DefaultLocal: cfg.DefaultLocal, DefaultProblem: defaultProblem(cfg)}
	build := x.Mode != ModePlan
	// Доверие — до сети: чужой конфиг не решает, куда уйдёт запрос.
	if err := run.CheckRepoTrust(ctx, cfg); err != nil {
		h.Explore = Helper{Problem: HelperConfig, Detail: err.Error()}
		if build {
			h.Swarm = h.Explore
		}
		return h, nil
	}
	var ask []*Helper // чьи стенды опросить
	if sc := scoutOf(cfg); sc.name != "" {
		h.Explore = Helper{Profile: sc.name, Address: sc.profile.BaseURL}
		ask = append(ask, &h.Explore)
	} else if h.Explore.Problem = HelperNotChosen; h.DefaultProblem == HelperUnset && !hasScout(cfg) {
		h.Explore.Problem = HelperUnset
	}
	if build {
		if h.Swarm, err = s.swarmHelper(ctx, x.Repo, sliderOf(x), cfg); err != nil {
			return Helpers{}, err
		}
		if h.Swarm.Problem == "" && h.Swarm.Address != "" {
			ask = append(ask, &h.Swarm)
		}
	}
	s.askStands(ctx, ask)
	return h, ctx.Err()
}

// defaultProblem — что не так с default_local как с профилем поиска.
func defaultProblem(cfg *config.Config) HelperProblem {
	p, ok := cfg.Profiles[cfg.DefaultLocal]
	switch {
	case cfg.DefaultLocal == "":
		return HelperUnset
	case !ok:
		return HelperMissing
	case !canScout(p):
		return HelperUnusable
	}
	return ""
}

func hasScout(cfg *config.Config) bool {
	for _, p := range cfg.Profiles {
		if canScout(p) {
			return true
		}
	}
	return false
}

// swarmHelper — можно ли запустить рой, до опроса стенда: проект, профили режима цены.
func (s *Service) swarmHelper(ctx context.Context, repo, slider string, cfg *config.Config) (Helper, error) {
	if why, propose := s.swarmUnavailable(ctx, repo); why != "" && !propose {
		return Helper{Problem: HelperProject, Detail: why}, nil
	}
	m, err := cfg.Mode(slider)
	if err != nil {
		return Helper{}, err
	}
	local, ok := cfg.Profiles[m.Local]
	h := Helper{Profile: m.Local, Address: local.BaseURL}
	switch {
	case m.Local == "":
		h.Problem = HelperUnset
	case !ok:
		h.Problem = HelperMissing
	case local.Kind == config.KindLocalStand && strings.TrimSpace(local.BaseURL) == "":
		h.Problem = HelperUnusable
	}
	if h.Problem != "" {
		return h, nil
	}
	// Платный профиль нужен каждому режиму: у cheap на нём планировщик.
	if _, ok := cfg.Profiles[m.Paid]; !ok {
		h = Helper{Profile: m.Paid, Problem: HelperMissing}
		if m.Paid == "" {
			h.Problem = HelperUnset
		}
		return h, nil
	}
	if local.Kind != config.KindLocalStand {
		h.Address = "" // свой исполнитель: спрашивать некого
	}
	return h, nil
}

// askStands опрашивает стенды помощников, каждый адрес один раз, и отмечает молчащие.
func (s *Service) askStands(ctx context.Context, helpers []*Helper) {
	ctx, cancel := context.WithTimeout(ctx, s.opts.HelpersTimeout)
	defer cancel()
	byURL := map[string][]*Helper{}
	for _, h := range helpers {
		key := strings.TrimRight(h.Address, "/")
		byURL[key] = append(byURL[key], h)
	}
	var wg sync.WaitGroup
	for url, hs := range byURL {
		wg.Go(func() {
			if _, err := stand.NewClient(nil).Probe(ctx, config.Profile{Name: hs[0].Profile, BaseURL: url}); err != nil {
				for _, h := range hs {
					h.Problem, h.Detail = HelperUnreachable, err.Error()
				}
			}
		})
	}
	wg.Wait()
}
