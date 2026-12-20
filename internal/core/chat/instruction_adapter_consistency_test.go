package chat_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/codex/codextest"
	"github.com/openfibe/openfibe/internal/core/config"
)

// iacCodexParagraph is the exact paragraph codexOnce used to append after
// systemPrompt. After the change it must be the last part of the prompt
// built by buildPrompt for Codex profiles only.
const iacCodexParagraph = "Codex native sandbox and approval settings govern native actions. OpenFibe exposes separate MCP tools through fibe, subject to OpenFibe permissions and explicit environment and user restrictions. Native read-only alone does not establish that fibe cannot write. Use available fibe write_file, edit_file and terminal for authorized project work, including checks and requested Git operations. Let OpenFibe handle confirmation. Do not delegate available actions to the user. Respect tool errors and denials, report the specific reason and never bypass a restriction through another tool or command."

func iacFingerprint(prompt string) string {
	sum := sha256.Sum256([]byte(prompt))
	return hex.EncodeToString(sum[:8])
}

func iacClaudeFlag(t *testing.T, run fakeLog, name string) string {
	t.Helper()
	value, ok := argOf(run.Args, name)
	if !ok {
		t.Fatalf("run %d has no %s: %q", run.Run, name, run.Args)
	}
	return value
}

func iacClaudeSystem(t *testing.T, run fakeLog) string {
	t.Helper()
	return iacClaudeFlag(t, run, "--system-prompt")
}

func iacStoredLink(t *testing.T, e *chtEnv, id string) history.ClaudeLink {
	t.Helper()
	link, ok, err := e.store.ClaudeLink(context.Background(), id)
	if err != nil {
		t.Fatalf("ClaudeLink: %v", err)
	}
	if !ok {
		t.Fatalf("no stored ClaudeLink for %s", id)
	}
	return link
}

func iacRequireNoStoredLink(t *testing.T, e *chtEnv, id string) {
	t.Helper()
	if _, ok, err := e.store.ClaudeLink(context.Background(), id); err != nil {
		t.Fatalf("ClaudeLink: %v", err)
	} else if ok {
		t.Errorf("stored ClaudeLink remains for %s", id)
	}
}

func iacCheckSnapshotFingerprint(t *testing.T, snap chat.InstructionSnapshot, prompt string) {
	t.Helper()
	if snap.Fingerprint == "" {
		t.Errorf("snapshot Fingerprint is empty")
	}
	if snap.Fingerprint != iacFingerprint(prompt) {
		t.Errorf("snapshot Fingerprint = %q, want fingerprint(prompt) %q", snap.Fingerprint, iacFingerprint(prompt))
	}
	if len(snap.Fingerprint) != 16 {
		t.Errorf("snapshot Fingerprint = %q, want 16 hex chars", snap.Fingerprint)
	}
}

func iacCheckStoredLinkMatches(t *testing.T, e *chtEnv, id, prompt string) {
	t.Helper()
	link := iacStoredLink(t, e, id)
	if link.SessionID != id {
		t.Errorf("stored link SessionID = %q, want %q", link.SessionID, id)
	}
	if link.Prompt != iacFingerprint(prompt) {
		t.Errorf("stored link Prompt = %q, want fingerprint(prompt) %q", link.Prompt, iacFingerprint(prompt))
	}
	snap := instrSnapshot(t, e, id)
	if snap.Fingerprint != link.Prompt {
		t.Errorf("Instructions Fingerprint = %q, stored link Prompt = %q", snap.Fingerprint, link.Prompt)
	}
}

func iacCheckNoLeak(t *testing.T, snap chat.InstructionSnapshot, secrets ...string) {
	t.Helper()
	encoded, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	for _, dump := range []string{fmt.Sprintf("%+v", snap), string(encoded)} {
		for _, secret := range secrets {
			if strings.Contains(dump, secret) {
				t.Errorf("snapshot leaks %q: %s", secret, dump)
			}
		}
	}
}

func iacCheckNoAdapterSource(t *testing.T, snap chat.InstructionSnapshot) {
	t.Helper()
	for _, src := range snap.Sources {
		if src.Kind == "adapter" {
			t.Errorf("unexpected adapter source for a non-Codex profile: %+v (all: %+v)", src, snap.Sources)
		}
	}
}

func iacCheckAdapterMetadata(t *testing.T, snap chat.InstructionSnapshot) {
	t.Helper()
	if len(snap.Sources) == 0 {
		t.Fatalf("snapshot has no sources")
	}
	last := snap.Sources[len(snap.Sources)-1]
	if last.Kind != "adapter" || last.Name != "codex" || last.State != "ok" {
		t.Errorf("last source = %+v, want Kind adapter Name codex State ok", last)
	}
	if last.Bytes != len(iacCodexParagraph) || last.FullSize != int64(len(iacCodexParagraph)) ||
		last.Hash != instrHash(iacCodexParagraph) || last.Error != "" {
		t.Errorf("adapter source = %+v, want Bytes/FullSize %d Hash %s (paragraph only)",
			last, len(iacCodexParagraph), instrHash(iacCodexParagraph))
	}
	if len(snap.Sources) < 2 || snap.Sources[len(snap.Sources)-2].Kind != "repo_rules" {
		t.Errorf("adapter source is not immediately after repo_rules: %+v", snap.Sources)
	}
}

func iacCheckCodexDeveloper(t *testing.T, prompt, wantRepo, wantUser string) {
	t.Helper()
	if !strings.HasSuffix(prompt, "\n\n"+iacCodexParagraph) {
		t.Errorf("Codex prompt does not end with the separator and paragraph: ...%q", prompt[max(0, len(prompt)-len(iacCodexParagraph)-10):])
	}
	if strings.Count(prompt, iacCodexParagraph) != 1 {
		t.Errorf("Codex paragraph occurs %d times, want 1", strings.Count(prompt, iacCodexParagraph))
	}
	repoAt := strings.Index(prompt, "## Repository instructions (AGENTS.md)\n"+wantRepo)
	paraAt := strings.Index(prompt, iacCodexParagraph)
	if repoAt < 0 {
		t.Errorf("Codex prompt has no repository section with %q", wantRepo)
	}
	if paraAt < 0 || paraAt <= repoAt {
		t.Errorf("Codex paragraph is not after the repository section: repo at %d, paragraph at %d", repoAt, paraAt)
	}
	if wantUser != "" {
		userAt := strings.Index(prompt, "## User instructions (OpenFibe settings)\n"+wantUser)
		if userAt < 0 || userAt > repoAt {
			t.Errorf("Codex prompt user section at %d, want it before repository section at %d", userAt, repoAt)
		}
	}
}

func iacCheckClaudePrompt(t *testing.T, prompt, wantRepo, wantUser string) {
	t.Helper()
	if strings.Contains(prompt, iacCodexParagraph) || strings.Contains(prompt, "Codex native sandbox") {
		t.Errorf("Claude prompt contains the Codex paragraph")
	}
	if wantRepo != "" && !strings.Contains(prompt, "## Repository instructions (AGENTS.md)\n"+wantRepo) {
		t.Errorf("Claude prompt has no repository section with %q", wantRepo)
	}
	if wantUser != "" && !strings.Contains(prompt, "## User instructions (OpenFibe settings)\n"+wantUser) {
		t.Errorf("Claude prompt has no user section with %q", wantUser)
	}
	if wantUser != "" && wantRepo != "" {
		if strings.Index(prompt, "## User instructions") > strings.Index(prompt, "## Repository instructions") {
			t.Errorf("Claude user section must come before the repository section")
		}
	}
}

func iacCodexDeveloper(t *testing.T, c *cxEnv, method string, index int) string {
	t.Helper()
	reqs := c.sent(method)
	if index >= len(reqs) {
		t.Fatalf("%s requests = %d, want index %d", method, len(reqs), index)
	}
	var params struct {
		DeveloperInstructions string `json:"developerInstructions"`
	}
	if err := json.Unmarshal(reqs[index].Params, &params); err != nil {
		t.Fatal(err)
	}
	return params.DeveloperInstructions
}

type iacThreadStartParams struct {
	Ephemeral             bool                       `json:"ephemeral"`
	DeveloperInstructions string                     `json:"developerInstructions"`
	Config                map[string]json.RawMessage `json:"config"`
}

func iacThreadStart(t *testing.T, c *cxEnv, index int) iacThreadStartParams {
	t.Helper()
	reqs := c.sent("thread/start")
	if index >= len(reqs) {
		t.Fatalf("thread/start requests = %d, want index %d", len(reqs), index)
	}
	var params iacThreadStartParams
	if err := json.Unmarshal(reqs[index].Params, &params); err != nil {
		t.Fatal(err)
	}
	return params
}

func TestInstructionAdapterConsistencyClaudeFirstTurnAndUnchangedResume(t *testing.T) {
	t.Parallel()
	settings := &config.AppSettings{Instructions: "USER-IAC-CL-FIRST"}
	c := clNew(t, fakeScript{Runs: [][]fakeStep{
		{step("First claude answer.")},
		{step("Second claude answer.")},
	}}, appSettings(settings))
	c.write("AGENTS.md", "RULE-IAC-CL-FIRST\n")

	before := instrSnapshot(t, c.chtEnv, c.id)
	iacCheckNoAdapterSource(t, before)
	instrRequireSource(t, before, "repo_rules")
	instrRequireSource(t, before, "user")
	if before.Fingerprint == "" {
		t.Fatal("Instructions before the first turn has an empty Fingerprint")
	}
	iacCheckNoLeak(t, before, "RULE-IAC-CL-FIRST", "USER-IAC-CL-FIRST", iacCodexParagraph)

	if got := rvtTurn(c.chtEnv, c.id, 1, "first prompt", 0); got.State != history.TurnDone {
		t.Fatalf("first turn: %+v", got)
	}
	runs := c.runs()
	if len(runs) != 1 {
		t.Fatalf("runs = %d, want 1", len(runs))
	}
	firstSession := iacClaudeFlag(t, runs[0], "--session-id")
	if slices.Contains(runs[0].Args, "--resume") {
		t.Errorf("first turn resumed: %q", runs[0].Args)
	}
	if runs[0].Stdin != "first prompt" {
		t.Errorf("first stdin = %q, want %q", runs[0].Stdin, "first prompt")
	}
	system := iacClaudeSystem(t, runs[0])
	iacCheckClaudePrompt(t, system, "RULE-IAC-CL-FIRST", "USER-IAC-CL-FIRST")
	iacCheckSnapshotFingerprint(t, before, system)
	iacCheckStoredLinkMatches(t, c.chtEnv, c.id, system)

	if got := rvtTurn(c.chtEnv, c.id, 2, "second prompt", 0); got.State != history.TurnDone {
		t.Fatalf("second turn: %+v", got)
	}
	runs = c.runs()
	if len(runs) != 2 {
		t.Fatalf("runs = %d, want 2", len(runs))
	}
	if got := iacClaudeFlag(t, runs[1], "--resume"); got != firstSession {
		t.Errorf("--resume = %q, want %q", got, firstSession)
	}
	if slices.Contains(runs[1].Args, "--session-id") {
		t.Errorf("unchanged second turn started a new session: %q", runs[1].Args)
	}
	if runs[1].Stdin != "second prompt" {
		t.Errorf("resumed stdin = %q, want only the new prompt", runs[1].Stdin)
	}
	if iacClaudeSystem(t, runs[1]) != system {
		t.Errorf("unchanged Claude prompt changed between turns")
	}
	iacCheckStoredLinkMatches(t, c.chtEnv, c.id, system)
}

func TestInstructionAdapterConsistencyClaudeAgentsChangeRestartsWithRetelling(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{
		{step("First claude answer.")},
		{step("Second claude answer.")},
	}}, nil)
	c.write("AGENTS.md", "RULE-IAC-CL-AGENTS-V1\n")
	if got := rvtTurn(c.chtEnv, c.id, 1, "first prompt", 0); got.State != history.TurnDone {
		t.Fatalf("first turn: %+v", got)
	}
	oldLink := iacStoredLink(t, c.chtEnv, c.id)

	c.write("AGENTS.md", "RULE-IAC-CL-AGENTS-V2\n")
	changed := instrSnapshot(t, c.chtEnv, c.id)
	if changed.Fingerprint == "" || changed.Fingerprint == oldLink.Prompt {
		t.Errorf("changed Instructions Fingerprint = %q, stored link Prompt = %q", changed.Fingerprint, oldLink.Prompt)
	}
	if got := rvtTurn(c.chtEnv, c.id, 2, "second prompt", 0); got.State != history.TurnDone {
		t.Fatalf("second turn: %+v", got)
	}
	runs := c.runs()
	if len(runs) != 2 {
		t.Fatalf("runs = %d, want 2", len(runs))
	}
	newSession := iacClaudeFlag(t, runs[1], "--session-id")
	if newSession == iacClaudeFlag(t, runs[0], "--session-id") || slices.Contains(runs[1].Args, "--resume") {
		t.Errorf("changed AGENTS.md resumed the old session: %q", runs[1].Args)
	}
	system := iacClaudeSystem(t, runs[1])
	iacCheckClaudePrompt(t, system, "RULE-IAC-CL-AGENTS-V2", "")
	if strings.Contains(system, "RULE-IAC-CL-AGENTS-V1") {
		t.Errorf("changed prompt still contains the old AGENTS.md text")
	}
	chtContains(t, "retelling", runs[1].Stdin,
		"This conversation started before this session", "first prompt", "First claude answer.", "second prompt")
	if changed.Fingerprint != iacFingerprint(system) {
		t.Errorf("pre-turn Fingerprint = %q, fingerprint of sent prompt = %q", changed.Fingerprint, iacFingerprint(system))
	}
	iacCheckStoredLinkMatches(t, c.chtEnv, c.id, system)
}

func TestInstructionAdapterConsistencyClaudeUserInstructionsChangeRestarts(t *testing.T) {
	t.Parallel()
	settings := &config.AppSettings{Instructions: "USER-IAC-CL-ONE"}
	c := clNew(t, fakeScript{Runs: [][]fakeStep{
		{step("First claude answer.")},
		{step("Second claude answer.")},
	}}, appSettings(settings))
	c.write("AGENTS.md", "RULE-IAC-CL-USERCHANGE\n")
	if got := rvtTurn(c.chtEnv, c.id, 1, "first prompt", 0); got.State != history.TurnDone {
		t.Fatalf("first turn: %+v", got)
	}
	firstSystem := iacClaudeSystem(t, c.runs()[0])
	iacCheckClaudePrompt(t, firstSystem, "RULE-IAC-CL-USERCHANGE", "USER-IAC-CL-ONE")
	oldLink := iacStoredLink(t, c.chtEnv, c.id)

	settings.Instructions = "USER-IAC-CL-TWO"
	changed := instrSnapshot(t, c.chtEnv, c.id)
	if changed.Fingerprint == oldLink.Prompt {
		t.Errorf("changed user instructions did not change the Fingerprint")
	}
	if user := instrRequireSource(t, changed, "user"); user.Hash != instrHash("USER-IAC-CL-TWO") || user.Bytes != len("USER-IAC-CL-TWO") {
		t.Errorf("user source after change: %+v", user)
	}
	if got := rvtTurn(c.chtEnv, c.id, 2, "second prompt", 0); got.State != history.TurnDone {
		t.Fatalf("second turn: %+v", got)
	}
	runs := c.runs()
	if len(runs) != 2 {
		t.Fatalf("runs = %d, want 2", len(runs))
	}
	if slices.Contains(runs[1].Args, "--resume") || !slices.Contains(runs[1].Args, "--session-id") {
		t.Errorf("changed AppSettings.Instructions resumed the old session: %q", runs[1].Args)
	}
	system := iacClaudeSystem(t, runs[1])
	iacCheckClaudePrompt(t, system, "RULE-IAC-CL-USERCHANGE", "USER-IAC-CL-TWO")
	if strings.Contains(system, "USER-IAC-CL-ONE") {
		t.Errorf("changed prompt still contains the old user instructions")
	}
	chtContains(t, "retelling", runs[1].Stdin,
		"This conversation started before this session", "first prompt", "First claude answer.", "second prompt")
	iacCheckStoredLinkMatches(t, c.chtEnv, c.id, system)
}

func TestInstructionAdapterConsistencyClaudeNoAdapterSource(t *testing.T) {
	t.Parallel()
	settings := &config.AppSettings{Instructions: "USER-IAC-CL-NOADAPTER"}
	c := clNew(t, fakeScript{Runs: [][]fakeStep{{step("Only claude answer.")}}}, appSettings(settings))
	c.write("AGENTS.md", "RULE-IAC-CL-NOADAPTER\n")
	before := instrSnapshot(t, c.chtEnv, c.id)
	iacCheckNoAdapterSource(t, before)
	if got := rvtTurn(c.chtEnv, c.id, 1, "only prompt", 0); got.State != history.TurnDone {
		t.Fatalf("turn: %+v", got)
	}
	system := iacClaudeSystem(t, c.runs()[0])
	iacCheckClaudePrompt(t, system, "RULE-IAC-CL-NOADAPTER", "USER-IAC-CL-NOADAPTER")
	iacCheckSnapshotFingerprint(t, before, system)
	after := instrSnapshot(t, c.chtEnv, c.id)
	iacCheckNoAdapterSource(t, after)
	iacCheckSnapshotFingerprint(t, after, system)
}

func TestInstructionAdapterConsistencyClaudeModelChangeStartsNewSession(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{
		{step("First claude answer.")},
		{step("Second claude answer.")},
	}}, nil)
	c.write("AGENTS.md", "RULE-IAC-CL-MODELCHANGE\n")
	if got := rvtTurn(c.chtEnv, c.id, 1, "first prompt", 0); got.State != history.TurnDone {
		t.Fatalf("first turn: %+v", got)
	}
	if link := iacStoredLink(t, c.chtEnv, c.id); link.Model != "opus" {
		t.Fatalf("first link Model = %q, want opus", link.Model)
	}
	c.must(c.svc.SetModel(context.Background(), c.id, "sonnet"))
	if got := rvtTurn(c.chtEnv, c.id, 2, "second prompt", 0); got.State != history.TurnDone {
		t.Fatalf("second turn: %+v", got)
	}
	runs := c.runs()
	if len(runs) != 2 || slices.Contains(runs[1].Args, "--resume") || !slices.Contains(runs[1].Args, "--session-id") {
		t.Fatalf("model change resumed: %+v", runs)
	}
	if model, _ := argOf(runs[1].Args, "--model"); model != "sonnet" {
		t.Errorf("--model = %q, want sonnet", model)
	}
	chtContains(t, "retelling", runs[1].Stdin, "first prompt", "First claude answer.", "second prompt")
	system := iacClaudeSystem(t, runs[1])
	iacCheckStoredLinkMatches(t, c.chtEnv, c.id, system)
	if link := iacStoredLink(t, c.chtEnv, c.id); link.Model != "sonnet" {
		t.Errorf("second link Model = %q, want sonnet", link.Model)
	}
}

func TestInstructionAdapterConsistencyCodexFirstTurnAdapterSourceAndFingerprint(t *testing.T) {
	t.Parallel()
	settings := &config.AppSettings{Instructions: "USER-IAC-CX-FIRST"}
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{cxText("First codex answer.")}}, fakeScript{}, appSettings(settings))
	c.write("AGENTS.md", "RULE-IAC-CX-FIRST\n")

	before := instrSnapshot(t, c.chtEnv, c.id)
	iacCheckAdapterMetadata(t, before)
	instrRequireSource(t, before, "repo_rules")
	instrRequireSource(t, before, "user")
	if before.Fingerprint == "" {
		t.Fatal("Codex Instructions before the first turn has an empty Fingerprint")
	}
	iacCheckNoLeak(t, before, "RULE-IAC-CX-FIRST", "USER-IAC-CX-FIRST", iacCodexParagraph, "Codex native sandbox")

	if got := rvtTurn(c.chtEnv, c.id, 1, "first prompt", 0); got.State != history.TurnDone {
		t.Fatalf("first turn: %+v", got)
	}
	if len(c.sent("thread/start")) != 1 || len(c.sent("thread/resume")) != 0 {
		t.Fatalf("starts = %d, resumes = %d, want 1 start and no resume", len(c.sent("thread/start")), len(c.sent("thread/resume")))
	}
	dev := iacCodexDeveloper(t, c, "thread/start", 0)
	iacCheckCodexDeveloper(t, dev, "RULE-IAC-CX-FIRST", "USER-IAC-CX-FIRST")
	if before.Fingerprint != iacFingerprint(dev) {
		t.Errorf("pre-turn Fingerprint = %q, fingerprint(developerInstructions) = %q", before.Fingerprint, iacFingerprint(dev))
	}
	iacCheckStoredLinkMatches(t, c.chtEnv, c.id, dev)
	after := instrSnapshot(t, c.chtEnv, c.id)
	iacCheckAdapterMetadata(t, after)
	iacCheckSnapshotFingerprint(t, after, dev)
	iacCheckNoLeak(t, after, "RULE-IAC-CX-FIRST", "USER-IAC-CX-FIRST", iacCodexParagraph)
}

func TestInstructionAdapterConsistencyCodexUnchangedResume(t *testing.T) {
	t.Parallel()
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{
		cxText("First codex answer."),
		cxText("Second codex answer."),
	}}, fakeScript{}, nil)
	c.write("AGENTS.md", "RULE-IAC-CX-RESUME\n")
	if got := rvtTurn(c.chtEnv, c.id, 1, "first prompt", 0); got.State != history.TurnDone {
		t.Fatalf("first turn: %+v", got)
	}
	firstDev := iacCodexDeveloper(t, c, "thread/start", 0)
	if got := rvtTurn(c.chtEnv, c.id, 2, "second prompt", 0); got.State != history.TurnDone {
		t.Fatalf("second turn: %+v", got)
	}
	if len(c.sent("thread/start")) != 1 || len(c.sent("thread/resume")) != 1 {
		t.Fatalf("starts = %d, resumes = %d, want 1 each", len(c.sent("thread/start")), len(c.sent("thread/resume")))
	}
	if text, _ := c.input(1); text != "second prompt" {
		t.Errorf("resumed input = %q, want only the new prompt", text)
	}
	resumedDev := iacCodexDeveloper(t, c, "thread/resume", 0)
	if resumedDev != firstDev {
		t.Errorf("resumed developerInstructions differ from the first turn")
	}
	iacCheckCodexDeveloper(t, resumedDev, "RULE-IAC-CX-RESUME", "")
	iacCheckStoredLinkMatches(t, c.chtEnv, c.id, resumedDev)
}

func TestInstructionAdapterConsistencyCodexAgentsChangeStartsNewThread(t *testing.T) {
	t.Parallel()
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{
		cxText("First codex answer."),
		cxText("Second codex answer."),
	}}, fakeScript{}, nil)
	c.write("AGENTS.md", "RULE-IAC-CX-AGENTS-V1\n")
	if got := rvtTurn(c.chtEnv, c.id, 1, "first prompt", 0); got.State != history.TurnDone {
		t.Fatalf("first turn: %+v", got)
	}
	oldLink := iacStoredLink(t, c.chtEnv, c.id)

	c.write("AGENTS.md", "RULE-IAC-CX-AGENTS-V2\n")
	changed := instrSnapshot(t, c.chtEnv, c.id)
	iacCheckAdapterMetadata(t, changed)
	if changed.Fingerprint == oldLink.Prompt {
		t.Errorf("changed AGENTS.md did not change the Codex Fingerprint")
	}
	if got := rvtTurn(c.chtEnv, c.id, 2, "second prompt", 0); got.State != history.TurnDone {
		t.Fatalf("second turn: %+v", got)
	}
	if len(c.sent("thread/start")) != 2 || len(c.sent("thread/resume")) != 0 {
		t.Fatalf("starts = %d, resumes = %d, want 2 starts and no resume", len(c.sent("thread/start")), len(c.sent("thread/resume")))
	}
	dev := iacCodexDeveloper(t, c, "thread/start", 1)
	iacCheckCodexDeveloper(t, dev, "RULE-IAC-CX-AGENTS-V2", "")
	if strings.Contains(dev, "RULE-IAC-CX-AGENTS-V1") {
		t.Errorf("new thread still contains the old AGENTS.md text")
	}
	text, _ := c.input(1)
	chtContains(t, "retelling", text,
		"This conversation started before this session", "first prompt", "First codex answer.", "second prompt")
	if changed.Fingerprint != iacFingerprint(dev) {
		t.Errorf("pre-turn Fingerprint = %q, fingerprint(developerInstructions) = %q", changed.Fingerprint, iacFingerprint(dev))
	}
	iacCheckStoredLinkMatches(t, c.chtEnv, c.id, dev)
}

func TestInstructionAdapterConsistencyCodexUserInstructionsChangeStartsNewThread(t *testing.T) {
	t.Parallel()
	settings := &config.AppSettings{Instructions: "USER-IAC-CX-ONE"}
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{
		cxText("First codex answer."),
		cxText("Second codex answer."),
	}}, fakeScript{}, appSettings(settings))
	c.write("AGENTS.md", "RULE-IAC-CX-USERCHANGE\n")
	if got := rvtTurn(c.chtEnv, c.id, 1, "first prompt", 0); got.State != history.TurnDone {
		t.Fatalf("first turn: %+v", got)
	}
	iacCheckCodexDeveloper(t, iacCodexDeveloper(t, c, "thread/start", 0), "RULE-IAC-CX-USERCHANGE", "USER-IAC-CX-ONE")
	oldLink := iacStoredLink(t, c.chtEnv, c.id)

	settings.Instructions = "USER-IAC-CX-TWO"
	changed := instrSnapshot(t, c.chtEnv, c.id)
	if changed.Fingerprint == oldLink.Prompt {
		t.Errorf("changed AppSettings.Instructions did not change the Codex Fingerprint")
	}
	if got := rvtTurn(c.chtEnv, c.id, 2, "second prompt", 0); got.State != history.TurnDone {
		t.Fatalf("second turn: %+v", got)
	}
	if len(c.sent("thread/start")) != 2 || len(c.sent("thread/resume")) != 0 {
		t.Fatalf("starts = %d, resumes = %d, want 2 starts and no resume", len(c.sent("thread/start")), len(c.sent("thread/resume")))
	}
	dev := iacCodexDeveloper(t, c, "thread/start", 1)
	iacCheckCodexDeveloper(t, dev, "RULE-IAC-CX-USERCHANGE", "USER-IAC-CX-TWO")
	if strings.Contains(dev, "USER-IAC-CX-ONE") {
		t.Errorf("new thread still contains the old user instructions")
	}
	text, _ := c.input(1)
	chtContains(t, "retelling", text,
		"This conversation started before this session", "first prompt", "First codex answer.", "second prompt")
	iacCheckStoredLinkMatches(t, c.chtEnv, c.id, dev)
}

func TestInstructionAdapterConsistencyCodexParagraphByteForBytePlacement(t *testing.T) {
	t.Parallel()
	settings := &config.AppSettings{Instructions: "USER-IAC-CX-PLACEMENT"}
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{cxText("Placement answer.")}}, fakeScript{}, appSettings(settings))
	c.write("AGENTS.md", "RULE-IAC-CX-PLACEMENT\n")

	before := instrSnapshot(t, c.chtEnv, c.id)
	iacCheckAdapterMetadata(t, before)
	if got := rvtTurn(c.chtEnv, c.id, 1, "placement prompt", 0); got.State != history.TurnDone {
		t.Fatalf("turn: %+v", got)
	}
	dev := iacCodexDeveloper(t, c, "thread/start", 0)
	paraAt := strings.LastIndex(dev, iacCodexParagraph)
	if paraAt != len(dev)-len(iacCodexParagraph) {
		t.Fatalf("paragraph is not at the very end: index %d, prompt length %d", paraAt, len(dev))
	}
	if paraAt < 2 || dev[paraAt-2:paraAt] != "\n\n" {
		t.Fatalf("paragraph is not preceded by exactly the original separator: %q", dev[max(0, paraAt-4):paraAt])
	}
	if paraAt >= 3 && dev[paraAt-3] == '\n' {
		t.Errorf("paragraph is preceded by more than the original separator")
	}
	if strings.Count(dev, "\n\n"+iacCodexParagraph) != 1 {
		t.Errorf("separator-plus-paragraph occurs %d times, want 1", strings.Count(dev, "\n\n"+iacCodexParagraph))
	}
	iacCheckCodexDeveloper(t, dev, "RULE-IAC-CX-PLACEMENT", "USER-IAC-CX-PLACEMENT")
	iacCheckSnapshotFingerprint(t, before, dev)
	after := instrSnapshot(t, c.chtEnv, c.id)
	iacCheckAdapterMetadata(t, after)
	iacCheckSnapshotFingerprint(t, after, dev)
}

func TestInstructionAdapterConsistencyNativePromptRefreshAndNoAdapter(t *testing.T) {
	t.Parallel()
	settings := &config.AppSettings{Instructions: "USER-IAC-NATIVE-ONE"}
	st := chtNewStand(t, chtSteps(
		chtText("first native answer."),
		chtText("second native answer."),
		chtText("third native answer."),
		chtText("fourth native answer."),
	))
	e := chtNew(t, st, appSettings(settings))
	e.write("AGENTS.md", "RULE-IAC-NATIVE-ONE\n")
	id := e.create()

	before := instrSnapshot(t, e, id)
	iacCheckNoAdapterSource(t, before)
	if before.Fingerprint == "" {
		t.Fatal("native Instructions has an empty Fingerprint")
	}
	iacCheckNoLeak(t, before, "RULE-IAC-NATIVE-ONE", "USER-IAC-NATIVE-ONE", iacCodexParagraph)

	e.send(id, "first prompt")
	if got := e.ended(id, 1); got.State != history.TurnDone {
		t.Fatalf("first turn: %+v", got)
	}
	reqs := st.all()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(reqs))
	}
	firstSystem := reqs[0].System
	if strings.Contains(firstSystem, iacCodexParagraph) || !strings.Contains(firstSystem, "## Repository instructions (AGENTS.md)\nRULE-IAC-NATIVE-ONE") ||
		!strings.Contains(firstSystem, "## User instructions (OpenFibe settings)\nUSER-IAC-NATIVE-ONE") {
		t.Errorf("first native system prompt is wrong: %q", firstSystem)
	}
	iacCheckSnapshotFingerprint(t, before, firstSystem)

	e.send(id, "second prompt")
	if got := e.ended(id, 2); got.State != history.TurnDone {
		t.Fatalf("second turn: %+v", got)
	}
	reqs = st.all()
	if len(reqs) != 2 || reqs[1].System != firstSystem {
		t.Errorf("unchanged native prompt changed: %d requests", len(reqs))
	}
	iacCheckSnapshotFingerprint(t, instrSnapshot(t, e, id), firstSystem)

	e.write("AGENTS.md", "RULE-IAC-NATIVE-TWO\n")
	changed := instrSnapshot(t, e, id)
	if changed.Fingerprint == before.Fingerprint {
		t.Errorf("changed AGENTS.md did not change the native Fingerprint")
	}
	e.send(id, "third prompt")
	if got := e.ended(id, 3); got.State != history.TurnDone {
		t.Fatalf("third turn: %+v", got)
	}
	reqs = st.all()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d, want 3", len(reqs))
	}
	if !strings.Contains(reqs[2].System, "RULE-IAC-NATIVE-TWO") || strings.Contains(reqs[2].System, "RULE-IAC-NATIVE-ONE") ||
		!strings.Contains(reqs[2].System, "USER-IAC-NATIVE-ONE") || strings.Contains(reqs[2].System, iacCodexParagraph) {
		t.Errorf("native prompt did not refresh AGENTS.md: %q", reqs[2].System)
	}
	iacCheckSnapshotFingerprint(t, changed, reqs[2].System)
	iacCheckSnapshotFingerprint(t, instrSnapshot(t, e, id), reqs[2].System)

	settings.Instructions = "USER-IAC-NATIVE-TWO"
	e.send(id, "fourth prompt")
	if got := e.ended(id, 4); got.State != history.TurnDone {
		t.Fatalf("fourth turn: %+v", got)
	}
	reqs = st.all()
	if len(reqs) != 4 || !strings.Contains(reqs[3].System, "USER-IAC-NATIVE-TWO") || strings.Contains(reqs[3].System, "USER-IAC-NATIVE-ONE") ||
		!strings.Contains(reqs[3].System, "RULE-IAC-NATIVE-TWO") || strings.Contains(reqs[3].System, iacCodexParagraph) {
		t.Errorf("native prompt did not refresh AppSettings.Instructions: %q", reqs[3].System)
	}
	iacCheckSnapshotFingerprint(t, instrSnapshot(t, e, id), reqs[3].System)
	iacCheckNoAdapterSource(t, instrSnapshot(t, e, id))
}

func TestInstructionAdapterConsistencyClaudeCompactionUsesCurrentInstructions(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{
		{step(strings.Repeat("first word ", 200))},
		{step("Second claude answer.")},
		{step("Third claude answer.")},
		{step("Fourth claude answer.")},
		{step("SUMMARY-IAC-CL-CURRENT")},
		{step("After compaction answer.")},
	}}, nil)
	c.write("AGENTS.md", "RULE-IAC-CL-COMPACT-V1\n")
	for i, prompt := range []string{"first prompt", "second prompt", "third prompt", "fourth prompt"} {
		if got := rvtTurn(c.chtEnv, c.id, i+1, prompt, 0); got.State != history.TurnDone {
			t.Fatalf("turn %d: %+v", i+1, got)
		}
	}
	firstSystem := iacClaudeSystem(t, c.runs()[0])
	iacCheckClaudePrompt(t, firstSystem, "RULE-IAC-CL-COMPACT-V1", "")

	c.write("AGENTS.md", "RULE-IAC-CL-COMPACT-V2\n")
	changed := instrSnapshot(t, c.chtEnv, c.id)
	if changed.Fingerprint == iacStoredLink(t, c.chtEnv, c.id).Prompt {
		t.Errorf("changed AGENTS.md did not change the Fingerprint before compaction")
	}
	c.must(c.svc.Compact(context.Background(), c.id))

	runs := c.runs()
	if len(runs) != 5 {
		t.Fatalf("runs after compaction = %d, want 4 turns plus the summary run", len(runs))
	}
	summary := runs[4]
	if format, _ := argOf(summary.Args, "--output-format"); format != "json" {
		t.Errorf("compaction summary --output-format = %q, want json", format)
	}
	if slices.Contains(summary.Args, "--mcp-config") || slices.Contains(summary.Args, "--resume") || slices.Contains(summary.Args, "--session-id") {
		t.Errorf("compaction summary must not use a chat session: %q", summary.Args)
	}
	summaryPrompt := iacClaudeSystem(t, summary)
	if summaryPrompt == firstSystem || strings.Contains(summaryPrompt, "RULE-IAC-CL-COMPACT") ||
		strings.Contains(summaryPrompt, "## Repository instructions") || strings.Contains(summaryPrompt, iacCodexParagraph) {
		t.Errorf("compaction summary prompt was changed to the built prompt: %q", summaryPrompt)
	}
	chtContains(t, "summary input", summary.Stdin, "first prompt", "first word")
	iacRequireNoStoredLink(t, c.chtEnv, c.id)

	if got := rvtTurn(c.chtEnv, c.id, 5, "after compaction prompt", 0); got.State != history.TurnDone {
		t.Fatalf("after compaction turn: %+v", got)
	}
	runs = c.runs()
	if len(runs) != 6 {
		t.Fatalf("runs = %d, want 6", len(runs))
	}
	if slices.Contains(runs[5].Args, "--resume") || !slices.Contains(runs[5].Args, "--session-id") {
		t.Errorf("after compaction the old session was resumed: %q", runs[5].Args)
	}
	system := iacClaudeSystem(t, runs[5])
	iacCheckClaudePrompt(t, system, "RULE-IAC-CL-COMPACT-V2", "")
	if strings.Contains(system, "RULE-IAC-CL-COMPACT-V1") {
		t.Errorf("after-compaction prompt still contains the old AGENTS.md text")
	}
	chtContains(t, "after-compaction retelling", runs[5].Stdin, "SUMMARY-IAC-CL-CURRENT", "after compaction prompt")
	if changed.Fingerprint != iacFingerprint(system) {
		t.Errorf("pre-compaction Fingerprint = %q, fingerprint of after-compaction prompt = %q", changed.Fingerprint, iacFingerprint(system))
	}
	iacCheckStoredLinkMatches(t, c.chtEnv, c.id, system)
}

func TestInstructionAdapterConsistencyCodexCompactionUsesCurrentInstructions(t *testing.T) {
	t.Parallel()
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{
		cxText(strings.Repeat("first word ", 400)),
		cxText("Second codex answer."),
		cxText("Third codex answer."),
		cxText("Fourth codex answer."),
		cxText("SUMMARY-IAC-CX-CURRENT"),
		cxText("After compaction answer."),
	}}, fakeScript{}, nil)
	c.write("AGENTS.md", "RULE-IAC-CX-COMPACT-V1\n")
	for i, prompt := range []string{"first prompt", "second prompt", "third prompt", "fourth prompt"} {
		if got := rvtTurn(c.chtEnv, c.id, i+1, prompt, 0); got.State != history.TurnDone {
			t.Fatalf("turn %d: %+v", i+1, got)
		}
	}
	if len(c.sent("thread/start")) != 1 || len(c.sent("thread/resume")) != 3 {
		t.Fatalf("before compaction starts = %d, resumes = %d, want 1 and 3", len(c.sent("thread/start")), len(c.sent("thread/resume")))
	}

	c.write("AGENTS.md", "RULE-IAC-CX-COMPACT-V2\n")
	changed := instrSnapshot(t, c.chtEnv, c.id)
	iacCheckAdapterMetadata(t, changed)
	if changed.Fingerprint == iacStoredLink(t, c.chtEnv, c.id).Prompt {
		t.Errorf("changed AGENTS.md did not change the Fingerprint before compaction")
	}
	c.must(c.svc.Compact(context.Background(), c.id))

	if len(c.sent("thread/start")) != 2 || len(c.sent("thread/resume")) != 3 {
		t.Fatalf("after compaction starts = %d, resumes = %d, want 2 and 3", len(c.sent("thread/start")), len(c.sent("thread/resume")))
	}
	summaryStart := iacThreadStart(t, c, 1)
	if !summaryStart.Ephemeral {
		t.Errorf("compaction summary thread is not ephemeral: %+v", summaryStart)
	}
	if _, ok := summaryStart.Config["mcp_servers.fibe.url"]; ok {
		t.Errorf("compaction summary thread has the chat MCP server: %+v", summaryStart)
	}
	if strings.Contains(summaryStart.DeveloperInstructions, "RULE-IAC-CX-COMPACT") ||
		strings.Contains(summaryStart.DeveloperInstructions, "## Repository instructions") ||
		strings.Contains(summaryStart.DeveloperInstructions, iacCodexParagraph) {
		t.Errorf("compaction summary prompt was changed to the built prompt: %q", summaryStart.DeveloperInstructions)
	}
	iacRequireNoStoredLink(t, c.chtEnv, c.id)

	if got := rvtTurn(c.chtEnv, c.id, 5, "after compaction prompt", 0); got.State != history.TurnDone {
		t.Fatalf("after compaction turn: %+v", got)
	}
	if len(c.sent("thread/start")) != 3 || len(c.sent("thread/resume")) != 3 {
		t.Fatalf("after next turn starts = %d, resumes = %d, want 3 and 3", len(c.sent("thread/start")), len(c.sent("thread/resume")))
	}
	dev := iacCodexDeveloper(t, c, "thread/start", 2)
	iacCheckCodexDeveloper(t, dev, "RULE-IAC-CX-COMPACT-V2", "")
	if strings.Contains(dev, "RULE-IAC-CX-COMPACT-V1") {
		t.Errorf("after-compaction prompt still contains the old AGENTS.md text")
	}
	text, _ := c.input(5)
	chtContains(t, "after-compaction retelling", text, "SUMMARY-IAC-CX-CURRENT", "after compaction prompt")
	if changed.Fingerprint != iacFingerprint(dev) {
		t.Errorf("pre-compaction Fingerprint = %q, fingerprint of after-compaction prompt = %q", changed.Fingerprint, iacFingerprint(dev))
	}
	iacCheckStoredLinkMatches(t, c.chtEnv, c.id, dev)
}

func TestInstructionAdapterConsistencyClaudeRestartRetellsOnlyAfterRuleChange(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{
		{step("First claude answer.")},
		{step("Second claude answer.")},
		{step("Third claude answer.")},
	}}, nil)
	c.write("AGENTS.md", "RULE-IAC-CL-RESTART-V1\n")
	if got := rvtTurn(c.chtEnv, c.id, 1, "first prompt", 0); got.State != history.TurnDone {
		t.Fatalf("first turn: %+v", got)
	}
	firstSession := iacClaudeFlag(t, c.runs()[0], "--session-id")

	c.restart()
	if got := rvtTurn(c.chtEnv, c.id, 2, "second prompt", 0); got.State != history.TurnDone {
		t.Fatalf("second turn after restart: %+v", got)
	}
	runs := c.runs()
	if len(runs) != 2 || iacClaudeFlag(t, runs[1], "--resume") != firstSession || runs[1].Stdin != "second prompt" {
		t.Fatalf("unchanged restart did not resume: %+v", runs)
	}

	c.write("AGENTS.md", "RULE-IAC-CL-RESTART-V2\n")
	if got := rvtTurn(c.chtEnv, c.id, 3, "third prompt", 0); got.State != history.TurnDone {
		t.Fatalf("third turn: %+v", got)
	}
	runs = c.runs()
	if len(runs) != 3 || slices.Contains(runs[2].Args, "--resume") || !slices.Contains(runs[2].Args, "--session-id") {
		t.Fatalf("rule change after restart resumed: %+v", runs)
	}
	iacCheckClaudePrompt(t, iacClaudeSystem(t, runs[2]), "RULE-IAC-CL-RESTART-V2", "")
	chtContains(t, "retelling after restart", runs[2].Stdin,
		"This conversation started before this session", "first prompt", "First claude answer.",
		"second prompt", "Second claude answer.", "third prompt")
	iacCheckStoredLinkMatches(t, c.chtEnv, c.id, iacClaudeSystem(t, runs[2]))
}

func TestInstructionAdapterConsistencyCodexRestartRetellsOnlyAfterRuleChange(t *testing.T) {
	t.Parallel()
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{
		cxText("First codex answer."),
		cxText("Second codex answer."),
		cxText("Third codex answer."),
	}}, fakeScript{}, nil)
	c.write("AGENTS.md", "RULE-IAC-CX-RESTART-V1\n")
	if got := rvtTurn(c.chtEnv, c.id, 1, "first prompt", 0); got.State != history.TurnDone {
		t.Fatalf("first turn: %+v", got)
	}

	c.restart()
	if got := rvtTurn(c.chtEnv, c.id, 2, "second prompt", 0); got.State != history.TurnDone {
		t.Fatalf("second turn after restart: %+v", got)
	}
	if len(c.sent("thread/start")) != 1 || len(c.sent("thread/resume")) != 1 {
		t.Fatalf("unchanged restart did not resume: starts = %d, resumes = %d", len(c.sent("thread/start")), len(c.sent("thread/resume")))
	}
	if text, _ := c.input(1); text != "second prompt" {
		t.Errorf("resumed input after restart = %q, want only the new prompt", text)
	}

	c.write("AGENTS.md", "RULE-IAC-CX-RESTART-V2\n")
	changed := instrSnapshot(t, c.chtEnv, c.id)
	if got := rvtTurn(c.chtEnv, c.id, 3, "third prompt", 0); got.State != history.TurnDone {
		t.Fatalf("third turn: %+v", got)
	}
	if len(c.sent("thread/start")) != 2 || len(c.sent("thread/resume")) != 1 {
		t.Fatalf("rule change after restart resumed: starts = %d, resumes = %d", len(c.sent("thread/start")), len(c.sent("thread/resume")))
	}
	dev := iacCodexDeveloper(t, c, "thread/start", 1)
	iacCheckCodexDeveloper(t, dev, "RULE-IAC-CX-RESTART-V2", "")
	text, _ := c.input(2)
	chtContains(t, "retelling after restart", text,
		"This conversation started before this session", "first prompt", "First codex answer.",
		"second prompt", "Second codex answer.", "third prompt")
	if changed.Fingerprint != iacFingerprint(dev) {
		t.Errorf("pre-turn Fingerprint = %q, fingerprint(developerInstructions) = %q", changed.Fingerprint, iacFingerprint(dev))
	}
	iacCheckStoredLinkMatches(t, c.chtEnv, c.id, dev)
}

func TestInstructionAdapterConsistencySnapshotPrivacyForCodex(t *testing.T) {
	t.Parallel()
	settings := &config.AppSettings{Instructions: "IAC-PRIVATE-USER-564738"}
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{cxText("Private answer.")}}, fakeScript{}, appSettings(settings))
	c.write("AGENTS.md", "IAC-PRIVATE-RULE-918273\n")

	before := instrSnapshot(t, c.chtEnv, c.id)
	iacCheckNoLeak(t, before,
		"IAC-PRIVATE-RULE-918273", "IAC-PRIVATE-USER-564738", iacCodexParagraph,
		"Codex native sandbox", "Native read-only alone", "You are the OpenFibe orchestrator")
	if repo := instrRequireSource(t, before, "repo_rules"); repo.Hash != instrHash("IAC-PRIVATE-RULE-918273") {
		t.Errorf("repo_rules hash = %q, want hash of the rule bytes only", repo.Hash)
	}
	if user := instrRequireSource(t, before, "user"); user.Hash != instrHash("IAC-PRIVATE-USER-564738") {
		t.Errorf("user hash = %q, want hash of the user instruction bytes only", user.Hash)
	}
	iacCheckAdapterMetadata(t, before)
	if before.Fingerprint == "" {
		t.Error("Codex snapshot has an empty Fingerprint")
	}

	if got := rvtTurn(c.chtEnv, c.id, 1, "private prompt", 0); got.State != history.TurnDone {
		t.Fatalf("turn: %+v", got)
	}
	dev := iacCodexDeveloper(t, c, "thread/start", 0)
	iacCheckCodexDeveloper(t, dev, "IAC-PRIVATE-RULE-918273", "IAC-PRIVATE-USER-564738")
	after := instrSnapshot(t, c.chtEnv, c.id)
	iacCheckNoLeak(t, after,
		"IAC-PRIVATE-RULE-918273", "IAC-PRIVATE-USER-564738", iacCodexParagraph,
		"Codex native sandbox", "Native read-only alone", "You are the OpenFibe orchestrator")
	iacCheckSnapshotFingerprint(t, after, dev)
	iacCheckStoredLinkMatches(t, c.chtEnv, c.id, dev)
}
