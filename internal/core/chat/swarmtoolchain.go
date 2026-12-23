package chat

// Рой в проекте без набора инструментов (swarm-unknown-toolchain, design §1–§4, §7):
// предложение набора оркестратором, данные карточки, проба и сохранение.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/openfibe/openfibe/internal/core/executor"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/native/tools"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// ErrToolchainAppeared — у проекта появился набор, пока прогон с предложенным
// ждал: предложение стёрто, прогон снова ждёт подтверждения.
var ErrToolchainAppeared = errors.New("the project has a toolchain now")

// SwarmToolchain — предложенный набор: параметр toolchain у start_swarm; name
// ставит приложение (custom).
type SwarmToolchain struct {
	config.ToolchainConfig
	// GateTimeoutMin — срок подготовки и проверки; 0 — как у прогона.
	GateTimeoutMin int `json:"gate_timeout_min,omitempty"`
}

// custom — набор как ключ toolchain конфига.
func (t SwarmToolchain) custom() config.ToolchainConfig {
	c := t.ToolchainConfig
	c.Name = config.ToolchainCustom
	return c
}

// check применяет к набору правила предложения на коммите ref.
func (t SwarmToolchain) check(ctx context.Context, repo, ref string) (toolchain.Proposal, error) {
	if t.GateTimeoutMin < 0 {
		return toolchain.Proposal{}, errors.New("toolchain.gate_timeout_min: must not be negative")
	}
	return toolchain.CheckProposal(ctx, repo, ref, t.custom())
}

// SwarmTrial — неудачная проба набора; Error — проба не состоялась.
type SwarmTrial struct {
	Step     string `json:"step,omitempty"`
	Command  string `json:"command,omitempty"`
	ExitCode int    `json:"exit_code,omitempty"`
	TimedOut bool   `json:"timed_out,omitempty"`
	Output   string `json:"output,omitempty"`
	Error    string `json:"error,omitempty"`
}

// canAccept — проверка завершилась сама с кодом не 0, 126, 127: красную базу можно принять.
func (t SwarmTrial) canAccept() bool {
	return t.Error == "" && t.Step == run.TryStepCheck && !t.TimedOut && t.ExitCode != 0 && t.ExitCode != 126 && t.ExitCode != 127
}

// SwarmProposal — данные карточки прогона с предложенным набором; считаются от базы прогона.
type SwarmProposal struct {
	Toolchain SwarmToolchain
	// Gate — действующая команда проверки; GateFromConfig — она из gate_cmd конфига.
	Gate           string
	GateFromConfig bool
	Tests          []toolchain.PatternCount
	TestFiles      int
	// Unprotected — файлы, похожие на тесты, но вне шаблонов; Sample — до пяти путей.
	Unprotected       int
	UnprotectedSample []string
	// OpenNetwork — прогон пойдёт без песочницы: сеть командам кандидата не закрыта.
	OpenNetwork bool
	Trial       *SwarmTrial
	CanAccept   bool
	// Error — причина отказа: набор не проходит правила предложения.
	Error string
}

// decodeToolchain читает набор прогона.
func decodeToolchain(raw json.RawMessage) (SwarmToolchain, error) {
	var tc SwarmToolchain
	if err := json.Unmarshal(raw, &tc); err != nil {
		return SwarmToolchain{}, fmt.Errorf("read the proposed toolchain: %w", err)
	}
	return tc, nil
}

// proposalOf собирает данные карточки прогона r с набором в проекте repo.
func (s *Service) proposalOf(ctx context.Context, repo string, r history.Run) SwarmProposal {
	tc, err := decodeToolchain(r.Toolchain)
	if err != nil {
		return SwarmProposal{Error: err.Error()}
	}
	p := SwarmProposal{Toolchain: tc, Gate: tc.Check}
	if cfg, err := s.opts.Config(repo); err == nil && cfg.GateCmd != "" {
		p.Gate, p.GateFromConfig = cfg.GateCmd, true
	}
	app, err := s.app()
	p.OpenNetwork = err != nil || !app.SwarmSandbox
	if len(r.Trial) > 0 {
		var tr SwarmTrial
		if json.Unmarshal(r.Trial, &tr) == nil {
			p.Trial, p.CanAccept = &tr, tr.canAccept()
		}
	}
	found, err := tc.check(ctx, repo, r.Base)
	if err != nil {
		p.Error = err.Error()
		return p
	}
	p.Tests, p.TestFiles, p.Unprotected, p.UnprotectedSample = found.Tests, found.TestFiles, found.Unprotected, found.UnprotectedSample
	return p
}

// proposalFor — данные карточки для события прогона: пока он ждёт или идёт проба.
func (s *Service) proposalFor(ctx context.Context, r history.Run) (SwarmProposal, bool) {
	if len(r.Toolchain) == 0 || (r.State != history.RunProposed && r.State != history.RunTrying) {
		return SwarmProposal{}, false
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(s.base, cancel)
	defer stop()
	x, err := s.execution(ctx, r.SessionID, r.ID, 0)
	if err != nil {
		return SwarmProposal{}, false
	}
	return s.proposalOf(ctx, x.Repo, r), true
}

// activeToolchain — действующий набор проекта словами для ошибки.
func (s *Service) activeToolchain(ctx context.Context, repo string) string {
	var cfg *config.Config
	if s.opts.Config != nil {
		cfg, _ = s.opts.Config(repo)
	}
	tc, err := toolchain.Resolve(ctx, repo, cfg)
	var pe *toolchain.ProjectsError
	switch {
	case errors.As(err, &pe):
		return toolchain.Summary(pe.Projects)
	case err != nil:
		return err.Error()
	}
	return fmt.Sprintf("toolchain %s (%s)", tc.Name, tc.Source)
}

// startSwarmToolchainSpec — start_swarm в проекте без набора: набор обязателен.
var startSwarmToolchainSpec = tools.Spec{
	Name: startSwarmSpec.Name,
	Description: swarmDescription + " The turn waits for user confirmation. This project has no known toolchain, so the swarm needs one from you: " +
		"pass toolchain together with the task. Find the commands in the repository itself: the CI configuration, the Makefile, " +
		"the README and the repository's instructions (AGENTS.md, CLAUDE.md, CONTRIBUTING), the build manifests. " +
		"check is one command that runs the whole test suite of the project; it must be green on a clean commit of the project, " +
		"because the app runs it on the last commit before anything else and the swarm does not start if it fails. " +
		"tests are glob patterns of the test files (* inside a path segment, ** for any depth, paths from the repository root); " +
		"they must cover every test file of the project, because a file outside the patterns is not protected from the candidates. " +
		"Set serial to true when the check takes a shared resource such as Docker, so that the project commands (the check and commands) run one at a time; the candidates still write code at the same time. " +
		"commands lists the commands a candidate may run to check its work. An entry allows every command that starts with its words: " +
		"`make test` allows `make test T=AnyTest`, so write the command that runs one test without a test name, and the formatter if there is one. " +
		"If one test is run by the check's own command with an argument (`./mvnw -B test -Dtest=AnyTest`), list that command (`./mvnw -B test`). " +
		"Leave a separate command of the full check out: the gate runs it for every candidate, and a candidate's command has a time limit of a few minutes. " +
		"env lists KEY=value pairs for those commands: use it for the offline mode of the package manager. " +
		"check does not get env: a variable the tests need goes into the check command itself, as KEY=value before it. " +
		"commands run without a shell: list them without KEY=value, and if the check needs a variable, repeat it in env. " +
		"setup prepares a fresh copy of the project (installs the dependencies); deps lists the directories it creates, they must be in .gitignore. " +
		"The user sees every command in full and confirms or edits them before anything runs; after a green trial the toolchain is saved in the project.",
	InputSchema: json.RawMessage(`{"type":"object","properties":{` +
		`"task":{"type":"string","description":"the task for the swarm, complete and self-contained: the swarm does not see this chat"},` +
		`"reason":{"type":"string","description":"why the swarm suits this task better than doing it here"},` +
		`"toolchain":{"type":"object","description":"how to check this project and which files are tests","properties":{` +
		`"check":{"type":"string","description":"one shell command that runs the whole test suite, green on a clean commit"},` +
		`"tests":{"type":"array","items":{"type":"string"},"description":"glob patterns of every test file of the project"},` +
		`"setup":{"type":"string","description":"optional: one command that prepares a fresh copy (dependencies)"},` +
		`"deps":{"type":"array","items":{"type":"string"},"description":"optional: directories that setup creates, listed in .gitignore"},` +
		`"commands":{"type":"array","items":{"type":"string"},"description":"optional: beginnings of the commands a candidate may run, such as the one that runs one test, without a test name"},` +
		`"env":{"type":"array","items":{"type":"string"},"description":"optional: KEY=value for those commands, such as the offline mode of the package manager"},` +
		`"test_hint":{"type":"string","description":"optional: one sentence on how tests are written in this project"},` +
		`"serial":{"type":"boolean","description":"optional: project commands run one at a time, because the check takes a shared resource such as Docker"},` +
		`"gate_timeout_min":{"type":"integer","description":"optional: minutes allowed for setup and the check"}},` +
		`"required":["check","tests"]}},"required":["task","toolchain"]}`),
}

// swarmSpec — start_swarm, объявленный ходу: с набором или прежний.
func (m turnModel) swarmSpec() tools.Spec {
	if m.swarmToolchain {
		return startSwarmToolchainSpec
	}
	return startSwarmSpec
}

// readToolchainInput читает параметр toolchain; nil — его нет.
func readToolchainInput(raw json.RawMessage) (*SwarmToolchain, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var tc SwarmToolchain
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&tc); err != nil {
		return nil, fmt.Errorf("invalid toolchain: %w", err)
	}
	return &tc, nil
}

// errToolchainRequired — предложение без набора в проекте без набора.
var errToolchainRequired = errors.New("the project has no toolchain: pass toolchain with the task, check (one command that runs " +
	"the whole test suite) and tests (glob patterns of every test file) are required")

// dropToolchain стирает предложение прогона: у проекта появился набор; d.mu взят.
// Возвращает причину; ошибка — прогон не записан.
func (s *Service) dropToolchain(ctx context.Context, d *dialog, r *history.Run, repo string) (string, error) {
	why := fmt.Sprintf("the project has %s now; the proposed toolchain was dropped, check the run and confirm it again", s.activeToolchain(ctx, repo))
	r.Toolchain, r.Trial, r.Error = nil, nil, why
	r.State, r.QueuedAt = history.RunProposed, time.Time{}
	return why, s.saveRun(ctx, d, *r)
}

// checkToolchain проверяет предложенный набор прогона перед очередью и пробой: набора
// у проекта всё ещё нет и предложение проходит правила; d.mu взят. Появившийся набор
// стирает предложение (ErrToolchainAppeared).
func (s *Service) checkToolchain(ctx context.Context, d *dialog, r *history.Run, repo string) error {
	why, propose := s.swarmUnavailable(ctx, repo)
	if !propose {
		if why != "" {
			return errors.New(why)
		}
		reason, err := s.dropToolchain(ctx, d, r, repo)
		return errors.Join(fmt.Errorf("%w: %s", ErrToolchainAppeared, reason), err)
	}
	tc, err := decodeToolchain(r.Toolchain)
	if err != nil {
		return err
	}
	_, err = tc.check(ctx, repo, r.Base)
	return err
}

// EditSwarmToolchain меняет набор прогона до подтверждения; правка стирает итог пробы.
// Набор проверяется по тем же правилам, что предложение, но неверный сохраняется:
// карточка показывает причину, подтвердить его нельзя.
func (s *Service) EditSwarmToolchain(ctx context.Context, id string, runID int64, tc SwarmToolchain) error {
	d, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	defer d.mu.Unlock()
	r, err := s.proposed(ctx, d, runID)
	if err != nil {
		return err
	}
	if len(r.Toolchain) == 0 {
		return fmt.Errorf("edit swarm toolchain: swarm run %d has no proposed toolchain", runID)
	}
	tc.Name = config.ToolchainCustom
	raw, err := json.Marshal(tc)
	if err != nil {
		return fmt.Errorf("edit swarm toolchain: %w", err)
	}
	r.Toolchain, r.Trial, r.Error = raw, nil, ""
	return s.saveRun(ctx, d, r)
}

// AcceptSwarmToolchain — «Use anyway»: набор, чья проба красна на базе, сохраняется,
// и прогон встаёт в очередь без новой пробы.
func (s *Service) AcceptSwarmToolchain(ctx context.Context, id string, runID int64) error {
	d, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	defer d.mu.Unlock()
	r, err := s.proposed(ctx, d, runID)
	if err != nil {
		return err
	}
	var tr SwarmTrial
	if len(r.Toolchain) == 0 || len(r.Trial) == 0 || json.Unmarshal(r.Trial, &tr) != nil || !tr.canAccept() {
		return fmt.Errorf("accept swarm toolchain: the toolchain of swarm run %d has no trial that can be accepted", runID)
	}
	x, err := s.execution(ctx, id, runID, 0)
	if err != nil {
		return err
	}
	if head, dirty, err := projectBase(ctx, x.Repo); err != nil {
		return err
	} else if head != r.Base {
		r.Base, r.Dirty, r.Trial, r.Error = head, dirty, nil, ""
		return errors.Join(ErrBaseMoved, s.saveRun(ctx, d, r))
	}
	if err := s.checkToolchain(ctx, d, &r, x.Repo); err != nil {
		return err
	}
	tc, err := decodeToolchain(r.Toolchain)
	if err != nil {
		return err
	}
	if d.follow.Enabled() && d.follow.RunID == r.ID {
		_, r.Dirty, err = projectBase(ctx, x.Repo)
		if err != nil {
			return err
		}
		f, e := s.bindRun(ctx, d, x, r)
		if e != nil {
			return e
		}
		if e = s.saveFollow(d, f); e != nil {
			return e
		}
	}
	if err := s.guardSpecRun(ctx, d.id, r.ID, false); err != nil {
		return err
	}
	if err := s.opts.SaveToolchain(x.Repo, tc.custom(), tc.GateTimeoutMin); err != nil {
		return fmt.Errorf("save the toolchain: %w", err)
	}
	r.Toolchain, r.Trial, r.Error = nil, nil, ""
	r.ReserveModel = x.Model
	r.State, r.QueuedAt = history.RunQueued, time.Now().UTC()
	if err := s.saveRun(ctx, d, r); err != nil {
		return err
	}
	s.kick()
	return nil
}

// tryToolchain — проба набора прогона в очереди (первый шаг прогона): d.mu взят при
// входе и снят при выходе. true — набор сохранён, прогон снова queued и идёт дальше
// с тем же резервом диалога, false — прогон вернулся на карточку.
func (s *Service) tryToolchain(ctx context.Context, runCtx context.Context, d *dialog, job *swarmJob, queued history.Run) bool {
	r, err := s.opts.Store.GetRun(ctx, d.id, queued.ID)
	cancelled := func() bool {
		if runCtx.Err() == nil {
			return false
		}
		s.finishPreparation(d, job)
		d.mu.Unlock()
		return true
	}
	x, xErr := s.execution(runCtx, d.id, queued.ID, 0)
	if cancelled() {
		return false
	}
	if xErr == nil {
		xErr = s.guardSpecRun(runCtx, d.id, r.ID, false)
	}
	if xErr != nil && err == nil && r.State == history.RunQueued {
		r.State, r.Error, r.EndedAt = history.RunFailed, xErr.Error(), time.Now().UTC()
		if saveErr := s.saveRun(ctx, d, r); saveErr != nil {
			s.emit(d, Event{Kind: EventNotice, Notice: fmt.Sprintf("save failure of swarm run %d: %v", r.ID, saveErr)})
		}
	}
	if err != nil || xErr != nil || r.State != history.RunQueued || len(r.Toolchain) == 0 {
		s.wakeFollow(d)
		d.mu.Unlock()
		return false
	}
	back := func() { // прогон снова ждёт подтверждения; d.mu взят
		r.State, r.QueuedAt = history.RunProposed, time.Time{}
	}
	// Набор появился, сбой записи недоступен, предложение больше не проходит — карточка называет причину.
	if err := s.checkToolchain(runCtx, d, &r, x.Repo); err != nil {
		if cancelled() {
			return false
		}
		if !errors.Is(err, ErrToolchainAppeared) { // при появлении набора прогон уже записан
			back()
			r.Error = err.Error()
			_ = s.saveRun(ctx, d, r)
		}
		d.mu.Unlock()
		return false
	}
	if head, dirty, err := projectBase(runCtx, x.Repo); err != nil || head != r.Base {
		if cancelled() {
			return false
		}
		back()
		if err != nil {
			r.Error = err.Error()
		} else {
			r.Base, r.Dirty, r.Trial, r.Error = head, dirty, nil, ErrBaseMoved.Error()
		}
		_ = s.saveRun(ctx, d, r)
		d.mu.Unlock()
		return false
	}
	if cancelled() {
		return false
	}
	tc, spec, err := s.trySpec(runCtx, x.Repo, r)
	if cancelled() {
		return false
	}
	if err != nil {
		return s.trialFailed(ctx, d, r, SwarmTrial{Error: err.Error()})
	}
	r.State, r.Trial, r.Error = history.RunTrying, nil, ""
	// Снимок карточки нужен и при остановке, когда повторная проверка уже невозможна.
	proposal := s.proposalOf(runCtx, x.Repo, r)
	if cancelled() {
		return false
	}
	if err := s.saveRunWithProposal(runCtx, d, r, &proposal); err != nil {
		if cancelled() {
			return false
		}
		d.mu.Unlock()
		return false
	}
	if runCtx.Err() != nil {
		return s.tryStopped(ctx, d, r.ID, proposal)
	}
	d.mu.Unlock()

	project, tryErr := s.opts.Store.Session(runCtx, queued.SessionID)
	var res run.TryResult
	if tryErr == nil {
		s.assignCommands(job, project.Repo)
		res, tryErr = s.opts.Swarm.TryToolchain(executor.WithProjectQueue(runCtx, job.commands), spec)
	}

	d, err = s.lock(ctx, d.id)
	if err != nil {
		return false
	}
	// Остановка, закрытие приложения: прогон не начался, ждёт решения; сообщать нечего.
	if cause := context.Cause(runCtx); cause != nil {
		return s.tryStopped(ctx, d, r.ID, proposal)
	}
	switch {
	case tryErr != nil:
		return s.trialFailed(ctx, d, r, SwarmTrial{Error: tryErr.Error()})
	case !res.Passed:
		return s.trialFailed(ctx, d, r, SwarmTrial{Step: res.Step, Command: res.Command, ExitCode: res.ExitCode, TimedOut: res.TimedOut, Output: res.Output})
	}
	// Пока шла проба, файл конфига могли изменить: набора всё ещё нет?
	err = s.checkToolchain(runCtx, d, &r, x.Repo)
	if runCtx.Err() != nil {
		return s.tryStopped(ctx, d, r.ID, proposal)
	}
	if err != nil {
		if !errors.Is(err, ErrToolchainAppeared) {
			back()
			r.Error = err.Error()
			_ = s.saveRun(ctx, d, r)
		}

		d.mu.Unlock()
		return false
	}
	if runCtx.Err() != nil {
		return s.tryStopped(ctx, d, r.ID, proposal)
	}
	if err := s.guardSpecRun(ctx, d.id, r.ID, false); err != nil {
		return s.trialFailed(ctx, d, r, SwarmTrial{Error: err.Error()})
	}
	if err := s.opts.SaveToolchain(x.Repo, tc.custom(), tc.GateTimeoutMin); err != nil {
		return s.trialFailed(ctx, d, r, SwarmTrial{Error: "save the toolchain: " + err.Error()})
	}
	r.Toolchain, r.Trial, r.Error = nil, nil, ""
	r.State = history.RunQueued
	if err := s.saveRun(ctx, d, r); err != nil {

		d.mu.Unlock()
		return false
	}
	d.mu.Unlock()
	return true
}

// trySpec собирает запуск пробы: конфиг и песочница — те же, что у прогона.
func (s *Service) trySpec(ctx context.Context, repo string, r history.Run) (SwarmToolchain, run.TrySpec, error) {
	tc, err := decodeToolchain(r.Toolchain)
	if err != nil {
		return tc, run.TrySpec{}, err
	}
	cfg, err := s.opts.Config(repo)
	if err != nil {
		return tc, run.TrySpec{}, fmt.Errorf("load config: %w", err)
	}
	spec := run.TrySpec{TaskID: fmt.Sprintf("t-try-%s-r%d", time.Now().Format("20060102-150405"), r.ID), RepoRoot: repo, BaseRef: r.Base,
		Config: cfg, Toolchain: tc.custom(), GateTimeout: time.Duration(tc.GateTimeoutMin) * time.Minute}
	app, err := s.app()
	if err != nil {
		return tc, spec, err // включена ли песочница, неизвестно
	}
	if app.SwarmSandbox {
		if s.opts.Sandbox == nil {
			return tc, spec, errors.New("the swarm sandbox is not available in this build")
		}
		if spec.Sandbox, err = s.opts.Sandbox(ctx, cfg); err != nil {
			return tc, spec, err
		}
	}
	return tc, spec, nil
}

// trialFailed возвращает прогон на карточку с итогом пробы и сообщает его оркестратору;
// d.mu взят при входе и снят при выходе.
func (s *Service) trialFailed(ctx context.Context, d *dialog, r history.Run, tr SwarmTrial) bool {
	raw, err := json.Marshal(tr)
	if err == nil {
		r.State, r.QueuedAt, r.Trial, r.Noted = history.RunProposed, time.Time{}, raw, false
		err = s.saveRun(ctx, d, r)
	}
	d.mu.Unlock()

	if err == nil {
		s.deliver(ctx, r)
	}
	return false
}

// tryStopped возвращает прогон на карточку после остановки пробы; d.mu взят при входе
// и снят при выходе.
func (s *Service) tryStopped(ctx context.Context, d *dialog, id int64, proposal SwarmProposal) bool {
	if r, err := s.opts.Store.GetRun(ctx, d.id, id); err == nil && r.State == history.RunTrying {
		r.State, r.QueuedAt = history.RunProposed, time.Time{}
		if err := s.saveRunWithProposal(ctx, d, r, &proposal); err != nil {
			s.emit(d, Event{Kind: EventNotice, Notice: fmt.Sprintf("save stopped trial: %v", err)})
		}
	}
	d.mu.Unlock()
	return false
}

// trialText — неудачная проба для модели.
func trialText(r history.Run) string {
	var tr SwarmTrial
	_ = json.Unmarshal(r.Trial, &tr)
	var b strings.Builder
	fmt.Fprintf(&b, "Swarm run %d did not start: the proposed toolchain failed its trial on the base commit, and nothing was saved.", r.ID)
	switch {
	case tr.Error != "":
		fmt.Fprintf(&b, " The trial could not be done: %s.", tr.Error)
	case tr.Step == run.TryStepDeps: // команды и кода у шага нет, причина — в выводе
		b.WriteString(" The dependency directories were refused before any command ran.")
	case tr.TimedOut:
		fmt.Fprintf(&b, " Step %s (%s) timed out.", tr.Step, tr.Command)
	default:
		fmt.Fprintf(&b, " Step %s (%s) exited with code %d.", tr.Step, tr.Command, tr.ExitCode)
	}
	if tr.Output != "" {
		fmt.Fprintf(&b, " The end of its output:\n%s\n", tr.Output)
	}
	fmt.Fprintf(&b, " Task: %q. Paid calls: 0. The run waits for the user, who can edit the toolchain on the card, accept it or decline the run; you can also propose the run again with a corrected toolchain.", r.Task)
	return b.String()
}

// trialFailedRun — прогон вернулся на карточку после неудачной пробы.
func trialFailedRun(r history.Run) bool {
	return r.State == history.RunProposed && len(r.Trial) > 0
}
