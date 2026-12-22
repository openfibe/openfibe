package config

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Имена режимов — значения ползунка fibe run и fibe do.
const (
	ModeCheap    = "cheap"
	ModeBalanced = "balanced"
	ModeQuality  = "quality"
)

// Значения modes.balanced.probes.
const (
	ProbesAuto   = "auto"
	ProbesAlways = "always"
)

// ModeSettings — параметры одного режима из раздела modes (add-gui, design §9).
// Незаданное поле — прежнее значение.
type ModeSettings struct {
	Effort       map[string]string `yaml:"effort,omitempty" json:"effort,omitempty"`
	Local        string            `yaml:"local,omitempty" json:"local,omitempty"`
	Paid         string            `yaml:"paid,omitempty" json:"paid,omitempty"`
	Candidates   *int              `yaml:"candidates,omitempty" json:"candidates,omitempty"`
	MaxPaidCalls *int              `yaml:"max_paid_calls,omitempty" json:"max_paid_calls,omitempty"`
	Probes       string            `yaml:"probes,omitempty" json:"probes,omitempty"`
	Orchestrator string            `yaml:"orchestrator,omitempty" json:"orchestrator,omitempty"`
	// Reviewers — ревьюеры итогового патча; только у balanced и quality.
	Reviewers []string `yaml:"reviewers,omitempty" json:"reviewers,omitempty"`
	// Judge — судья режима; только у balanced и quality.
	Judge string `yaml:"judge,omitempty" json:"judge,omitempty"`
	// TestAuthor — явный платный автор тестов в balanced и quality.
	TestAuthor string `yaml:"test_author,omitempty" json:"test_author,omitempty"`
	// Planner — планировщик режима.
	Planner string `yaml:"planner,omitempty" json:"planner,omitempty"`
}

// Modes — раздел modes; nil — режим не настраивался.
type Modes struct {
	Cheap    *ModeSettings `yaml:"cheap,omitempty" json:"cheap,omitempty"`
	Balanced *ModeSettings `yaml:"balanced,omitempty" json:"balanced,omitempty"`
	Quality  *ModeSettings `yaml:"quality,omitempty" json:"quality,omitempty"`
}

func (m Modes) empty() bool { return m.Cheap == nil && m.Balanced == nil && m.Quality == nil }

func (m Modes) get(name string) *ModeSettings {
	switch name {
	case ModeCheap:
		return m.Cheap
	case ModeBalanced:
		return m.Balanced
	case ModeQuality:
		return m.Quality
	}
	return nil
}

// Mode — действующие параметры режима: заданные в modes и умолчания.
type Mode struct {
	Effort map[string]string `json:"effort,omitempty"`
	Name   string            `json:"name"`
	// Local — профиль кандидатов (бесплатная полоса).
	Local string `json:"local"`
	// Paid — платный профиль: зонды, платный кандидат, эскалация, а без Judge и
	// Planner — ещё судья и планировщик; у cheap — только планировщик.
	Paid       string `json:"paid,omitempty"`
	Candidates int    `json:"candidates"`
	// MaxPaidCalls — потолок платных вызовов fibe do вместе с планировщиком;
	// у fibe run он на единицу меньше.
	MaxPaidCalls int `json:"max_paid_calls"`
	// Probes — auto или always у balanced, always у quality, пусто у cheap.
	Probes       string `json:"probes,omitempty"`
	Orchestrator string `json:"orchestrator,omitempty"`
	// Reviewers — ревьюеры итогового патча в порядке конфига; пуст — ревьюеров нет.
	Reviewers []string `json:"reviewers,omitempty"`
	// Judge и Planner — судья и планировщик; пусто — платный профиль режима.
	Judge      string `json:"judge,omitempty"`
	TestAuthor string `json:"test_author,omitempty"`
	// Planner — планировщик режима.
	Planner string `json:"planner,omitempty"`
}

// JudgeProfile — действующий судья: judge, а без него платный профиль режима
// (spec run-modes «Роль без отдельного профиля»).
func (m Mode) JudgeProfile() string {
	if m.Judge != "" {
		return m.Judge
	}
	return m.Paid
}

// PlannerProfile — действующий планировщик: planner, а без него платный профиль режима.
func (m Mode) PlannerProfile() string {
	if m.Planner != "" {
		return m.Planner
	}
	return m.Paid
}

// RunCeiling — потолок платных вызовов fibe run: потолок режима без
// планировщика; у cheap (1 вызов, планировщик) — 0.
func (m Mode) RunCeiling() int { return m.MaxPaidCalls - 1 }

// Пределы параметров режима (spec run-modes «Параметры режима»).
const (
	minCandidates   = 1
	maxCandidates   = 3 // по числу ракурсов
	minModePaidCall = 4 // три попытки планировщика и хотя бы один вызов прогону
	maxModePaidCall = 8
	maxReviewers    = 3 // по числу локальных кандидатов (advisory-reviewers, решение 8)
)

// modeParams — параметры, которые есть у режима.
var modeParams = map[string][]string{
	ModeCheap:    {"effort", "local", "paid", "candidates", "orchestrator", "planner"},
	ModeBalanced: {"effort", "local", "paid", "candidates", "max_paid_calls", "probes", "orchestrator", "reviewers", "judge", "planner", "test_author"},
	ModeQuality:  {"effort", "local", "paid", "candidates", "max_paid_calls", "orchestrator", "reviewers", "judge", "planner", "test_author"},
}

// Mode возвращает действующие параметры режима name (cheap, balanced, quality;
// другое имя — ошибка). Профили по умолчанию — default_local и default_paid,
// без них — первый по имени профиль своей полосы. Годится и для nil.
func (c *Config) Mode(name string) (Mode, error) {
	m := Mode{Name: name}
	switch name {
	case ModeCheap:
		m.Candidates, m.MaxPaidCalls = 2, 1
	case ModeBalanced:
		m.Candidates, m.MaxPaidCalls, m.Probes = 3, 5, ProbesAuto
	case ModeQuality:
		m.Candidates, m.MaxPaidCalls, m.Probes = 3, 8, ProbesAlways
	default:
		return Mode{}, fmt.Errorf("unknown mode %q (allowed: cheap, balanced, quality)", name)
	}
	if c == nil {
		return m, nil
	}
	m.Local = c.DefaultLocal
	if m.Local == "" {
		m.Local = c.firstInLane(LaneFree)
	}
	m.Paid = c.DefaultPaid
	if m.Paid == "" {
		m.Paid = c.firstInLane(LanePaid)
	}
	s := c.Modes.get(name)
	if s == nil {
		return m, nil
	}
	if s.Local != "" {
		m.Local = s.Local
	}
	if s.Paid != "" {
		m.Paid = s.Paid
	}
	if s.Candidates != nil {
		m.Candidates = *s.Candidates
	}
	if s.MaxPaidCalls != nil {
		m.MaxPaidCalls = *s.MaxPaidCalls
	}
	if s.Probes != "" {
		m.Probes = s.Probes
	}
	m.Effort = maps.Clone(s.Effort)
	m.Orchestrator = s.Orchestrator
	m.Judge = s.Judge
	m.Planner = s.Planner
	m.TestAuthor = s.TestAuthor
	// Копия среза: вызывающий (бенч) может его обнулить, конфиг не портится.
	if len(s.Reviewers) > 0 {
		m.Reviewers = slices.Clone(s.Reviewers)
	}
	return m, nil
}

// firstInLane — первый по имени профиль полосы lane или пустая строка. Профиль
// api ролью роя не бывает и здесь пропускается (chat-any-model).
func (c *Config) firstInLane(lane Lane) string {
	names := make([]string, 0, len(c.Profiles))
	for name, p := range c.Profiles {
		if p.Lane == lane && p.Kind != KindAPI {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

// checkModeKeys отказывает на незнакомом режиме и на параметре, которого у
// режима нет: yaml.Unmarshal их молча пропустил бы, и опечатка стала бы
// прежним значением.
func checkModeKeys(data []byte) error {
	var doc struct {
		Modes yaml.Node `yaml:"modes"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("parse YAML: %w", err)
	}
	n := &doc.Modes
	if n.Kind == 0 || n.Tag == "!!null" {
		return nil
	}
	if n.Kind != yaml.MappingNode {
		return errors.New("modes must be a mapping of mode names")
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		name, body := n.Content[i].Value, n.Content[i+1]
		allowed, ok := modeParams[name]
		if !ok {
			return fmt.Errorf("modes.%s: unknown mode (allowed: cheap, balanced, quality)", name)
		}
		if body.Tag == "!!null" {
			continue
		}
		if body.Kind != yaml.MappingNode {
			return fmt.Errorf("modes.%s must be a mapping of parameters", name)
		}
		for j := 0; j+1 < len(body.Content); j += 2 {
			if key := body.Content[j].Value; !slices.Contains(allowed, key) {
				return fmt.Errorf("modes.%s.%s: the %s mode has no such parameter", name, key, name)
			}
		}
	}
	return nil
}

// validateModes проверяет заданные режимы на собранном конфиге: профили
// существуют, кандидаты — в бесплатной полосе, число и потолок в пределах,
// кандидатов и платный профиль ведут разные семейства (spec run-modes
// «Режим не ослабляет гарантии»). Незаданный режим не проверяется: без раздела
// modes загрузка ведёт себя как прежде.
func validateModes(c *Config) error {
	for _, name := range []string{ModeCheap, ModeBalanced, ModeQuality} {
		s := c.Modes.get(name)
		if s == nil {
			continue
		}
		field := func(f string) string { return "modes." + name + "." + f }
		for f, prof := range map[string]string{"local": s.Local, "paid": s.Paid, "orchestrator": s.Orchestrator, "judge": s.Judge, "planner": s.Planner, "test_author": s.TestAuthor} {
			if prof == "" {
				continue
			}
			if _, ok := c.Profiles[prof]; !ok {
				return fmt.Errorf("%s: profile %q is not configured", field(f), prof)
			}
		}
		// Судья, планировщик и явный автор тестов — только платная полоса и не api (spec run-modes
		// «Режим не ослабляет гарантии»).
		for _, role := range [][2]string{{"judge", s.Judge}, {"planner", s.Planner}, {"test_author", s.TestAuthor}} {
			f, prof := role[0], role[1]
			if prof == "" {
				continue
			}
			p := c.Profiles[prof]
			if p.Kind == KindAPI {
				return fmt.Errorf("%s: profile %s is of kind api, this role must run on a paid subscription profile", field(f), prof)
			}
			if p.Lane != LanePaid {
				return fmt.Errorf("%s: profile %s is in the %s lane, this role must run on a paid profile", field(f), prof, p.Lane)
			}
		}
		if s.Candidates != nil && (*s.Candidates < minCandidates || *s.Candidates > maxCandidates) {
			return fmt.Errorf("%s: %d is out of range %d–%d", field("candidates"), *s.Candidates, minCandidates, maxCandidates)
		}
		if s.MaxPaidCalls != nil && (*s.MaxPaidCalls < minModePaidCall || *s.MaxPaidCalls > maxModePaidCall) {
			return fmt.Errorf("%s: %d is out of range %d–%d (three planner attempts and at least one call for the run)", field("max_paid_calls"), *s.MaxPaidCalls, minModePaidCall, maxModePaidCall)
		}
		if s.Probes != "" && s.Probes != ProbesAuto && s.Probes != ProbesAlways {
			return fmt.Errorf("%s: unknown value %q (allowed: auto, always)", field("probes"), s.Probes)
		}
		m, err := c.Mode(name)
		if err != nil {
			return err
		}
		if err := m.validateEffort(c); err != nil {
			return err
		}
		local, ok := c.Profiles[m.Local]
		if ok && local.Lane == LanePaid {
			return fmt.Errorf("%s: profile %s is in the paid lane, candidates must run in the free lane", field("local"), m.Local)
		}
		// У cheap платный профиль ведёт только планировщик: он код не проверяет.
		if name == ModeCheap {
			continue
		}
		paid, pok := c.Profiles[m.Paid]
		if ok && pok && local.Family != "" && local.Family == paid.Family {
			return fmt.Errorf("modes.%s: candidates profile %s and paid profile %s are of the same family %s, the judge must be of another family", name, m.Local, m.Paid, local.Family)
		}
		// Cross-Family и для судьи (design §8): он проверяет код кандидатов.
		if s.Judge != "" && ok {
			cand := strings.TrimSpace(local.Family)
			if cand != "" && strings.EqualFold(cand, strings.TrimSpace(c.Profiles[s.Judge].Family)) {
				return fmt.Errorf("modes.%s: candidates profile %s and judge profile %s are of the same family %s, the judge must be of another family", name, m.Local, s.Judge, local.Family)
			}
		}
		// Ревьюеры: 1–3 профиля, семейство задано, семейства попарно разные и не
		// семейства кандидатов; семейство платного профиля допустимо (spec run-modes
		// «Проверка ревьюеров при загрузке»).
		if len(s.Reviewers) > 0 {
			key := field("reviewers")
			if len(s.Reviewers) > maxReviewers {
				return fmt.Errorf("%s: at most %d reviewers, got %d", key, maxReviewers, len(s.Reviewers))
			}
			cand := strings.ToLower(strings.TrimSpace(local.Family))
			seen := map[string]string{} // семейство → имя ревьюера
			for _, r := range s.Reviewers {
				prof, ok := c.Profiles[r]
				if !ok {
					return fmt.Errorf("%s: profile %q is not configured", key, r)
				}
				fam := strings.ToLower(strings.TrimSpace(prof.Family))
				if fam == "" {
					return fmt.Errorf("%s: profile %s does not set family", key, r)
				}
				if cand != "" && fam == cand {
					return fmt.Errorf("%s: reviewer %s is of the candidates family %s", key, r, prof.Family)
				}
				if prev, dup := seen[fam]; dup {
					return fmt.Errorf("%s: reviewers %s and %s are of the same family %s", key, prev, r, prof.Family)
				}
				seen[fam] = r
			}
		}
	}
	return nil
}
