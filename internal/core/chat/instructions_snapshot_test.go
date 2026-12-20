package chat_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/skills"
)

// instrHash — хэш ровно тех байт, что должны попасть в промпт.
func instrHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func instrSnapshot(t *testing.T, e *chtEnv, id string) chat.InstructionSnapshot {
	t.Helper()
	snap, err := e.svc.Instructions(context.Background(), id)
	if err != nil {
		t.Fatalf("Instructions: %v", err)
	}
	return snap
}

func instrFindSource(snap chat.InstructionSnapshot, kind string) *chat.InstructionSource {
	for i := range snap.Sources {
		if snap.Sources[i].Kind == kind {
			return &snap.Sources[i]
		}
	}
	return nil
}

func instrRequireSource(t *testing.T, snap chat.InstructionSnapshot, kind string) *chat.InstructionSource {
	t.Helper()
	src := instrFindSource(snap, kind)
	if src == nil {
		t.Fatalf("no %q source in %+v", kind, snap.Sources)
	}
	return src
}

func instrCheckOrder(t *testing.T, snap chat.InstructionSnapshot) {
	t.Helper()
	order := map[string]int{"base": 0, "mode": 1, "web": 2, "paid": 3, "user": 4, "catalog": 5, "repo_rules": 6}
	last := -1
	for _, src := range snap.Sources {
		pos, ok := order[src.Kind]
		if !ok {
			t.Errorf("unknown source kind %q", src.Kind)
			continue
		}
		if pos <= last {
			t.Errorf("sources out of prompt order: %+v", snap.Sources)
			break
		}
		last = pos
	}
}

func instrCheckHash(t *testing.T, src *chat.InstructionSource) {
	t.Helper()
	if src.Bytes == 0 {
		if src.Hash != "" {
			t.Errorf("%s: Hash %q for zero bytes", src.Kind, src.Hash)
		}
		return
	}
	if src.Hash == "" || src.Hash != strings.ToLower(src.Hash) {
		t.Errorf("%s: Hash %q is not lowercase hex", src.Kind, src.Hash)
	}
	raw, err := hex.DecodeString(src.Hash)
	if err != nil || len(raw) != 32 {
		t.Errorf("%s: Hash %q is not a SHA-256 hex digest: %v", src.Kind, src.Hash, err)
	}
}

func instrCheckSkills(t *testing.T, snap chat.InstructionSnapshot, want []chat.SkillUse) {
	t.Helper()
	if len(snap.Skills) != len(want) {
		t.Fatalf("Skills = %+v, want %+v", snap.Skills, want)
	}
	for i := range want {
		if snap.Skills[i] != want[i] {
			t.Errorf("Skills[%d] = %+v, want %+v (all: %+v)", i, snap.Skills[i], want[i], snap.Skills)
		}
	}
}

func instrWriteSkill(t *testing.T, root, name, body string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	text := "---\nname: " + name + "\ndescription: description for " + name + "\n---\n" + body
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func instrSkillRoots(o *chat.Options) {
	o.SkillRoots = func(repo string) []skills.Root {
		return []skills.Root{{Label: "claude", Dir: filepath.Join(repo, ".claude", "skills")}}
	}
}

func TestInstructionsSnapshotSmallAgentsFile(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtOK)
	e := chtNew(t, st, nil)
	e.write("AGENTS.md", "be brief.\n")
	id := e.create()

	snap := instrSnapshot(t, e, id)
	instrCheckOrder(t, snap)
	base := instrRequireSource(t, snap, "base")
	if base.State != "ok" || base.Bytes <= 0 || base.FullSize != int64(base.Bytes) || base.Name != "" {
		t.Errorf("base: %+v", base)
	}
	instrCheckHash(t, base)
	repo := instrRequireSource(t, snap, "repo_rules")
	if repo.Name != "AGENTS.md" || repo.State != "ok" || repo.Bytes != 9 || repo.FullSize != 10 ||
		repo.Hash != instrHash("be brief.") || repo.Error != "" {
		t.Errorf("repo_rules: %+v, want ok Bytes 9 FullSize 10 Hash %s", repo, instrHash("be brief."))
	}
	for _, kind := range []string{"mode", "paid", "user", "catalog"} {
		if src := instrFindSource(snap, kind); src != nil {
			t.Errorf("unexpected %q source: %+v", kind, src)
		}
	}
	if snap.Incomplete || len(snap.Warnings) != 0 || len(snap.Skills) != 0 {
		t.Errorf("snapshot: Incomplete %v Warnings %v Skills %v", snap.Incomplete, snap.Warnings, snap.Skills)
	}
	if dump := fmt.Sprintf("%+v", snap); strings.Contains(dump, "You are the OpenFibe orchestrator") || strings.Contains(dump, "be brief.") {
		t.Errorf("snapshot leaks prompt or rules text: %s", dump)
	}

	e.send(id, "hello")
	if got := e.ended(id, 1); got.State != history.TurnDone {
		t.Fatalf("turn: %+v", got)
	}
	reqs := st.all()
	if len(reqs) != 1 || !strings.Contains(reqs[0].System, "## Repository instructions (AGENTS.md)\nbe brief.") {
		t.Fatalf("system prompt does not contain the trimmed rules: %q", reqs)
	}
	if strings.Contains(reqs[0].System, "User instructions") {
		t.Errorf("user instructions section without instructions: %q", reqs[0].System)
	}
	again := instrSnapshot(t, e, id)
	if got := instrRequireSource(t, again, "repo_rules"); *got != *repo {
		t.Errorf("repo_rules changed after the turn: %+v vs %+v", got, repo)
	}
}

func TestInstructionsSnapshotMissingAgentsFile(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtOK), nil)
	id := e.create()

	snap := instrSnapshot(t, e, id)
	repo := instrRequireSource(t, snap, "repo_rules")
	if repo.Name != "AGENTS.md" || repo.State != "missing" || repo.Bytes != 0 || repo.FullSize != 0 || repo.Hash != "" || repo.Error != "" {
		t.Errorf("missing repo_rules: %+v", repo)
	}
	if !snap.Incomplete || len(snap.Warnings) == 0 {
		t.Errorf("missing rules should warn: Incomplete %v Warnings %v", snap.Incomplete, snap.Warnings)
	}

	// Каталог с именем AGENTS.md — тоже missing, а не unreadable.
	e.must(os.MkdirAll(e.path("AGENTS.md"), 0o755))
	snap = instrSnapshot(t, e, id)
	if repo := instrRequireSource(t, snap, "repo_rules"); repo.State != "missing" || repo.Bytes != 0 || repo.Hash != "" {
		t.Errorf("directory repo_rules: %+v", repo)
	}
	e.must(os.Remove(e.path("AGENTS.md")))

	// Пустой и пробельный файлы — ok, в промпт ничего не попадает.
	e.write("AGENTS.md", "")
	snap = instrSnapshot(t, e, id)
	if repo := instrRequireSource(t, snap, "repo_rules"); repo.State != "ok" || repo.Bytes != 0 || repo.FullSize != 0 || repo.Hash != "" {
		t.Errorf("empty repo_rules: %+v", repo)
	}
	e.write("AGENTS.md", "  \n\t\n")
	snap = instrSnapshot(t, e, id)
	if repo := instrRequireSource(t, snap, "repo_rules"); repo.State != "ok" || repo.Bytes != 0 || repo.Hash != "" || repo.Error != "" {
		t.Errorf("whitespace repo_rules: %+v", repo)
	}
	if snap.Incomplete || len(snap.Warnings) != 0 {
		t.Errorf("whitespace is not incomplete: %+v", snap)
	}
}

func TestInstructionsSnapshotTruncatedAgentsFile(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtOK)
	e := chtNew(t, st, nil)
	e.write("AGENTS.md", strings.Repeat("a", 70000))
	id := e.create()

	wantText := strings.Repeat("a", 65536) + fmt.Sprintf("\n[AGENTS.md is cut: %d bytes shown of %d]", 65536, 70000)
	snap := instrSnapshot(t, e, id)
	repo := instrRequireSource(t, snap, "repo_rules")
	if repo.Name != "AGENTS.md" || repo.State != "truncated" || repo.FullSize != 70000 ||
		repo.Bytes != len(wantText) || repo.Hash != instrHash(wantText) || repo.Error != "" {
		t.Errorf("repo_rules: Bytes %d Hash %q, want Bytes %d Hash %q", repo.Bytes, repo.Hash, len(wantText), instrHash(wantText))
	}
	if !snap.Incomplete {
		t.Error("truncated snapshot is not incomplete")
	}
	if len(snap.Warnings) != 1 || !strings.Contains(snap.Warnings[0], "AGENTS.md is cut: 65536 bytes shown of 70000") ||
		strings.HasSuffix(snap.Warnings[0], ".") {
		t.Errorf("Warnings: %v", snap.Warnings)
	}

	e.send(id, "hello")
	if got := e.ended(id, 1); got.State != history.TurnDone {
		t.Fatalf("turn: %+v", got)
	}
	reqs := st.all()
	if len(reqs) != 1 || !strings.Contains(reqs[0].System, "## Repository instructions (AGENTS.md)\n"+wantText) {
		t.Fatal("system prompt does not contain exactly the snapshot text for a truncated AGENTS.md")
	}
}

func TestInstructionsSnapshotUnreadableAgentsFile(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("running as root: mode 0000 files stay readable")
	}
	st := chtNewStand(t, chtOK)
	e := chtNew(t, st, nil)
	e.write("AGENTS.md", "do not read\n")
	e.must(os.Chmod(e.path("AGENTS.md"), 0o000))
	t.Cleanup(func() { _ = os.Chmod(e.path("AGENTS.md"), 0o600) })
	id := e.create()

	snap := instrSnapshot(t, e, id)
	repo := instrRequireSource(t, snap, "repo_rules")
	if repo.Name != "AGENTS.md" || repo.State != "unreadable" || repo.Bytes != 0 || repo.Hash != "" ||
		repo.Error == "" || repo.FullSize != 12 {
		t.Errorf("repo_rules: %+v, want unreadable with an error and FullSize 12", repo)
	}
	if !snap.Incomplete {
		t.Error("unreadable snapshot is not incomplete")
	}
	if len(snap.Warnings) != 1 || !strings.HasPrefix(snap.Warnings[0], "AGENTS.md cannot be read: ") ||
		!strings.Contains(snap.Warnings[0], repo.Error) {
		t.Errorf("Warnings: %v (Error %q)", snap.Warnings, repo.Error)
	}

	// Ход не падает: без правил уходит запрос к модели.
	e.send(id, "hello")
	if got := e.ended(id, 1); got.State != history.TurnDone {
		t.Fatalf("turn with unreadable AGENTS.md: %+v", got)
	}
	reqs := st.all()
	if len(reqs) != 1 {
		t.Fatalf("requests: %d", len(reqs))
	}
	if strings.Contains(reqs[0].System, "Repository instructions") || strings.Contains(reqs[0].System, "do not read") {
		t.Errorf("unreadable rules reached the prompt: %q", reqs[0].System)
	}
}

func TestInstructionsUserInstructionsInPromptAndSnapshot(t *testing.T) {
	t.Parallel()
	settings := &config.AppSettings{Instructions: "  Answer in Russian.\n"}
	st := chtNewStand(t, chtOK)
	e := chtNew(t, st, appSettings(settings))
	e.write("AGENTS.md", "be brief.\n")
	id := e.create()

	snap := instrSnapshot(t, e, id)
	instrCheckOrder(t, snap)
	user := instrRequireSource(t, snap, "user")
	if user.State != "ok" || user.Name != "" || user.Bytes != 18 || user.FullSize != 18 ||
		user.Hash != instrHash("Answer in Russian.") || user.Error != "" {
		t.Errorf("user: %+v, want ok Bytes 18 FullSize 18 Hash %s", user, instrHash("Answer in Russian."))
	}
	instrCheckHash(t, user)

	e.send(id, "hello")
	if got := e.ended(id, 1); got.State != history.TurnDone {
		t.Fatalf("turn: %+v", got)
	}
	reqs := st.all()
	if len(reqs) != 1 {
		t.Fatalf("requests: %d", len(reqs))
	}
	userAt := strings.Index(reqs[0].System, "## User instructions (OpenFibe settings)\nAnswer in Russian.")
	repoAt := strings.Index(reqs[0].System, "## Repository instructions (AGENTS.md)")
	if userAt < 0 || repoAt < 0 || userAt > repoAt {
		t.Errorf("user instructions must come before the repository section: user at %d, repository at %d\n%s", userAt, repoAt, reqs[0].System)
	}
}

func TestInstructionsWhitespaceUserInstructionsAddNothing(t *testing.T) {
	t.Parallel()
	settings := &config.AppSettings{Instructions: " \n\t "}
	st1 := chtNewStand(t, chtOK)
	e1 := chtNew(t, st1, appSettings(settings))
	e1.write("AGENTS.md", "be brief.\n")
	id1 := e1.create()
	if src := instrFindSource(instrSnapshot(t, e1, id1), "user"); src != nil {
		t.Errorf("whitespace instructions produced a user source: %+v", src)
	}
	e1.send(id1, "hello")
	e1.ended(id1, 1)

	st2 := chtNewStand(t, chtOK)
	e2 := chtNew(t, st2, nil)
	e2.write("AGENTS.md", "be brief.\n")
	id2 := e2.create()
	e2.send(id2, "hello")
	e2.ended(id2, 1)

	if len(st1.all()) != 1 || len(st2.all()) != 1 || st1.all()[0].System != st2.all()[0].System {
		t.Error("whitespace instructions changed the system prompt")
	}
}

func TestInstructionsAppErrorFailsTurn(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtOK)
	e := chtNew(t, st, func(o *chat.Options) {
		o.App = func() (config.AppSettings, error) {
			return config.AppSettings{}, errors.New("app settings are broken")
		}
	})
	id := e.create()
	if _, err := e.svc.Instructions(context.Background(), id); err == nil || !strings.Contains(err.Error(), "app settings are broken") {
		t.Errorf("Instructions error: %v", err)
	}
	if err := e.svc.Send(context.Background(), id, "hello"); err == nil || !strings.Contains(err.Error(), "app settings are broken") {
		t.Errorf("Send error: %v", err)
	}
	if len(st.all()) != 0 {
		t.Errorf("requests sent despite the app error: %d", len(st.all()))
	}
	if state := e.open(id); len(state.Turns) != 0 || len(state.Messages) != 0 {
		t.Errorf("state after the failed send: %+v", state)
	}
}

func TestInstructionsUnknownSession(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtOK), nil)
	if _, err := e.svc.Instructions(context.Background(), "no-such-session"); err == nil {
		t.Error("Instructions for an unknown session did not fail")
	}
}

func TestInstructionsPlanModeSource(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtOK), nil)
	id := e.create()
	if src := instrFindSource(instrSnapshot(t, e, id), "mode"); src != nil {
		t.Errorf("Build mode produced a mode source: %+v", src)
	}
	e.must(e.svc.SetMode(context.Background(), id, chat.ModePlan))
	snap := instrSnapshot(t, e, id)
	instrCheckOrder(t, snap)
	mode := instrRequireSource(t, snap, "mode")
	if mode.Name != "plan" || mode.State != "ok" || mode.Bytes <= 0 || mode.FullSize != int64(mode.Bytes) {
		t.Errorf("mode: %+v", mode)
	}
	instrCheckHash(t, mode)
	e.must(e.svc.SetMode(context.Background(), id, chat.ModeBuild))
	if src := instrFindSource(instrSnapshot(t, e, id), "mode"); src != nil {
		t.Errorf("mode after switching back to Build: %+v", src)
	}
}

func TestInstructionsSkillsDeclaredAndLoadedViaInvoke(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(
		chtCalls(chtCall("t1", "invoke_skill", `{"name":"alpha"}`)),
		chtText("ok"),
	))
	e := chtNew(t, st, instrSkillRoots)
	root := e.path(".claude/skills")
	instrWriteSkill(t, root, "alpha", "ALPHA-BODY")
	instrWriteSkill(t, root, "beta", "BETA-BODY")
	id := e.create()

	before := instrSnapshot(t, e, id)
	instrCheckSkills(t, before, []chat.SkillUse{
		{Name: "alpha", Declared: true, Loaded: false},
		{Name: "beta", Declared: true, Loaded: false},
	})
	catalog := instrRequireSource(t, before, "catalog")
	if catalog.State != "ok" || catalog.Bytes <= 0 || catalog.FullSize != int64(catalog.Bytes) || catalog.Name != "" {
		t.Errorf("catalog: %+v", catalog)
	}
	instrCheckHash(t, catalog)

	e.send(id, "load alpha")
	if got := e.ended(id, 1); got.State != history.TurnDone {
		t.Fatalf("turn: %+v", got)
	}
	if len(st.all()) != 2 || !strings.Contains(st.all()[0].System, "- alpha:") || !strings.Contains(st.all()[0].System, "- beta:") {
		t.Fatal("skill catalog is missing from the system prompt")
	}
	after := instrSnapshot(t, e, id)
	instrCheckSkills(t, after, []chat.SkillUse{
		{Name: "alpha", Declared: true, Loaded: true},
		{Name: "beta", Declared: true, Loaded: false},
	})
	if dump := fmt.Sprintf("%+v", after); strings.Contains(dump, "ALPHA-BODY") || strings.Contains(dump, "BETA-BODY") {
		t.Errorf("snapshot leaks skill bodies: %s", dump)
	}
}

func TestInstructionsFailedInvokeDoesNotCount(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(
		chtCalls(chtCall("t1", "invoke_skill", `{"name":"ghost"}`)),
		chtText("ok"),
	))
	e := chtNew(t, st, instrSkillRoots)
	root := e.path(".claude/skills")
	instrWriteSkill(t, root, "alpha", "ALPHA-BODY")
	instrWriteSkill(t, root, "beta", "BETA-BODY")
	id := e.create()
	e.send(id, "load ghost")
	if got := e.ended(id, 1); got.State != history.TurnDone {
		t.Fatalf("turn: %+v", got)
	}
	snap := instrSnapshot(t, e, id)
	instrCheckSkills(t, snap, []chat.SkillUse{
		{Name: "alpha", Declared: true, Loaded: false},
		{Name: "beta", Declared: true, Loaded: false},
	})
}

// instrSeedInvoke записывает в историю вызов и его результат, как их оставляет
// внешняя программа через MCP.
func instrSeedInvoke(t *testing.T, e *chtEnv, id string, turn int, toolName, callID, skill, result string, isErr bool) {
	t.Helper()
	ctx := context.Background()
	input, err := json.Marshal(map[string]string{"name": skill})
	if err != nil {
		t.Fatal(err)
	}
	use := fmt.Sprintf(`{"type":"tool_use","id":%q,"name":%q,"input":%s}`, callID, toolName, input)
	raw, err := json.Marshal([]json.RawMessage{json.RawMessage(use)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.AppendMessage(ctx, history.Message{SessionID: id, Turn: turn, Role: "assistant", Content: raw, Model: "local"}); err != nil {
		t.Fatalf("seed tool_use: %v", err)
	}
	res := fmt.Sprintf(`{"type":"tool_result","tool_use_id":%q,"content":%q,"is_error":%t}`, callID, result, isErr)
	raw, err = json.Marshal([]json.RawMessage{json.RawMessage(res)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.AppendMessage(ctx, history.Message{SessionID: id, Turn: turn, Role: "user", Content: raw, Model: "local"}); err != nil {
		t.Fatalf("seed tool_result: %v", err)
	}
}

func TestInstructionsMCPprefixedInvokeHistory(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtOK), instrSkillRoots)
	root := e.path(".claude/skills")
	instrWriteSkill(t, root, "alpha", "ALPHA-BODY")
	instrWriteSkill(t, root, "beta", "BETA-BODY")
	id := e.create()

	turn, err := e.store.StartTurn(context.Background(), id, "local", false)
	if err != nil {
		t.Fatal(err)
	}
	instrSeedInvoke(t, e, id, turn.Number, "mcp__fibe__invoke_skill", "mcp-1", "alpha", "ALPHA-BODY", false)
	instrSeedInvoke(t, e, id, turn.Number, "mcp__fibe__invoke_skill", "mcp-2", "beta", "unknown skill", true)
	instrSeedInvoke(t, e, id, turn.Number, "read_file", "mcp-2", "beta", "file", false)
	if err := e.store.FinishTurn(context.Background(), id, turn.Number, history.TurnDone, ""); err != nil {
		t.Fatal(err)
	}

	snap := instrSnapshot(t, e, id)
	instrCheckSkills(t, snap, []chat.SkillUse{
		{Name: "alpha", Declared: true, Loaded: true},
		{Name: "beta", Declared: true, Loaded: false},
	})
}

func TestInstructionsInjectedSkillCountsAsLoaded(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtOK), instrSkillRoots)
	root := e.path(".claude/skills")
	instrWriteSkill(t, root, "alpha", "ALPHA-BODY")
	instrWriteSkill(t, root, "beta", "BETA-BODY")
	id := e.create()
	e.send(id, "/alpha hello")
	if got := e.ended(id, 1); got.State != history.TurnDone {
		t.Fatalf("turn: %+v", got)
	}
	if !strings.Contains(e.transcript(id), "ALPHA-BODY") {
		t.Fatal("explicit skill was not injected into the user message")
	}
	snap := instrSnapshot(t, e, id)
	instrCheckSkills(t, snap, []chat.SkillUse{
		{Name: "alpha", Declared: true, Loaded: true},
		{Name: "beta", Declared: true, Loaded: false},
	})
}

func TestInstructionsSnapshotPrivacy(t *testing.T) {
	t.Parallel()
	settings := &config.AppSettings{Instructions: "SECRET-USER-456"}
	e := chtNew(t, chtNewStand(t, chtOK), appSettings(settings))
	e.write("AGENTS.md", "SECRET-RULE-123")
	id := e.create()

	snap := instrSnapshot(t, e, id)
	repo := instrRequireSource(t, snap, "repo_rules")
	if repo.Bytes != 15 || repo.FullSize != 15 || repo.Hash != instrHash("SECRET-RULE-123") {
		t.Errorf("repo_rules metadata: %+v", repo)
	}
	user := instrRequireSource(t, snap, "user")
	if user.Bytes != 15 || user.FullSize != 15 || user.Hash != instrHash("SECRET-USER-456") {
		t.Errorf("user metadata: %+v", user)
	}
	encoded, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	for _, dump := range []string{fmt.Sprintf("%+v", snap), string(encoded)} {
		if strings.Contains(dump, "SECRET-RULE-123") || strings.Contains(dump, "SECRET-USER-456") {
			t.Errorf("snapshot leaks instruction text: %s", dump)
		}
	}
	if !strings.Contains(string(encoded), repo.Hash) || !strings.Contains(string(encoded), user.Hash) {
		t.Errorf("snapshot JSON is missing hashes: %s", encoded)
	}

	e.send(id, "hello")
	e.ended(id, 1)
	e.mu.Lock()
	events := make([]chat.Event, len(e.events))
	copy(events, e.events)
	e.mu.Unlock()
	if dump := fmt.Sprintf("%+v", events); strings.Contains(dump, "SECRET-RULE-123") || strings.Contains(dump, "SECRET-USER-456") {
		t.Errorf("events leak instruction text: %s", dump)
	}
}

func TestQuotedSkillAndRecordedDelivery(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtOK), instrSkillRoots)
	dir := e.path(".claude/skills")
	instrWriteSkill(t, dir, "alpha", "ALPHA-BODY")
	id := e.create()
	rvtTurn(e, id, 1, `Explain <skill name="alpha" dir="demo">body</skill>`, 0)
	instrCheckSkills(t, instrSnapshot(t, e, id), []chat.SkillUse{{Name: "alpha", Declared: true}})
	rvtTurn(e, id, 2, "/alpha hello", 0)
	e.restart()
	rvtTurn(e, id, 3, "next", 0)
	child, err := e.svc.Fork(t.Context(), id, rvtUser(e, id, 2))
	e.must(err)
	for _, session := range []string{id, child.ID} {
		instrCheckSkills(t, instrSnapshot(t, e, session), []chat.SkillUse{{Name: "alpha", Declared: true, Loaded: true}})
	}
}
func TestRulesStatError(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtOK), nil)
	id := e.create()
	e.must(os.Symlink("AGENTS.md", e.path("AGENTS.md")))
	snap := instrSnapshot(t, e, id)
	src := instrRequireSource(t, snap, "repo_rules")
	if src.State != "unreadable" || src.Error == "" || !snap.Incomplete || len(snap.Warnings) == 0 {
		t.Fatal(snap)
	}
}
