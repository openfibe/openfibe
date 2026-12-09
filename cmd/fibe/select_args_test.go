package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/run"
)

// fix-select-cli: флаги после идентификатора и один префикс команды.

func TestCmdSelectFlagsAfterID(t *testing.T) {
	scHome(t)
	jcSetJournal(t)
	repo := t.TempDir()
	code, stderr := captureStderr(t, func() int { return cmdSelect([]string{"demo", "--repo", repo, "--json"}) })
	if code == 2 {
		t.Fatalf("флаги после идентификатора должны разбираться, получили код 2: %s", stderr)
	}
	if !strings.Contains(stderr, repo) {
		t.Fatalf("--repo после идентификатора должен примениться (ошибка про каталог %s):\n%s", repo, stderr)
	}
	if strings.Contains(stderr, "fibe select: fibe select") {
		t.Fatalf("двойной префикс команды:\n%s", stderr)
	}
}

func TestCmdSelectExtraArgs(t *testing.T) {
	scHome(t)
	jcSetJournal(t)
	for _, args := range [][]string{{"demo", "other"}, {"--id", "a", "b"}, {"demo", "--json", "other"}} {
		args := args
		code, stderr := captureStderr(t, func() int { return cmdSelect(append([]string{"--repo", t.TempDir()}, args...)) })
		if code != 2 || !strings.Contains(stderr, "extra arguments") {
			t.Fatalf("%v: ожидали код 2 со словом «лишние», получили %d: %s", args, code, stderr)
		}
	}
}

func TestPrintCmdError(t *testing.T) {
	var b bytes.Buffer
	printCmdError(&b, "fibe select", errors.New("fibe select demo: прогон находится в статусе READY_FOR_REVIEW"))
	if got := b.String(); got != "fibe select demo: прогон находится в статусе READY_FOR_REVIEW\n" {
		t.Fatalf("текст с именем команды печатается как есть, получили %q", got)
	}
	b.Reset()
	printCmdError(&b, "fibe run", errors.New("fibe run: неизвестный скилл nope"))
	if got := b.String(); got != "fibe run: неизвестный скилл nope\n" {
		t.Fatalf("получили %q", got)
	}
	b.Reset()
	printCmdError(&b, "fibe run", errors.New("чтение каталога: нет доступа"))
	if got := b.String(); got != "fibe run: чтение каталога: нет доступа\n" {
		t.Fatalf("без имени команды — с префиксом, получили %q", got)
	}
}

func TestCmdSelectUnknownFlagAfterID(t *testing.T) {
	scHome(t)
	jcSetJournal(t)
	code, stderr := captureStderr(t, func() int { return cmdSelect([]string{"--repo", t.TempDir(), "demo", "--bogus"}) })
	if code != 2 {
		t.Fatalf("неизвестный флаг после идентификатора — код 2, получили %d: %s", code, stderr)
	}
}

func TestEmptyIDFlagWithPositional(t *testing.T) {
	scHome(t)
	jcSetJournal(t)
	repo := t.TempDir()
	code, stderr := captureStderr(t, func() int { return cmdSelect([]string{"--id", "", "demo", "--repo", repo}) })
	if code == 2 || !strings.Contains(stderr, repo) {
		t.Fatalf("пустой --id считается незаданным, позиционный — идентификатор: код %d\n%s", code, stderr)
	}
}

func TestSummaryRepairError(t *testing.T) {
	out := captureSummary(t, func() {
		printRunSummary(&run.RunReport{TaskID: "x", Status: run.StatusNeedsHuman, RepairError: "исполнение кандидата repair1: обрыв соединения"})
	})
	if !strings.Contains(out, "repair(1): error:") || !strings.Contains(out, "обрыв соединения") {
		t.Fatalf("сводка должна сообщать об ошибке repair(1):\n%s", out)
	}
	plain := captureSummary(t, func() { printRunSummary(&run.RunReport{TaskID: "x", Status: run.StatusNeedsHuman}) })
	if strings.Contains(plain, "repair(1): error") {
		t.Fatalf("без ошибки repair(1) строки нет:\n%s", plain)
	}
}
