package config

import (
	"strings"
	"testing"
)

// add-journal-store: ключ journal_min_n — порог достаточности данных ячейки журнала.

func TestJournalMinNRepoLayerOverridesGlobal(t *testing.T) {
	g, r := writeLayers(t, "journal_min_n: 4\n", "journal_min_n: 7\n")
	cfg, err := Load(g, r)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.JournalMinN != 7 {
		t.Fatalf("слой репозитория должен переопределить порог: ожидали 7, получили %d", cfg.JournalMinN)
	}
}

func TestJournalMinNZeroInRepoLayerKeepsGlobal(t *testing.T) {
	g, r := writeLayers(t, "journal_min_n: 4\n", "journal_min_n: 0\n")
	cfg, err := Load(g, r)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.JournalMinN != 4 {
		t.Fatalf("0 в слое репозитория не должен сбрасывать глобальный порог: ожидали 4, получили %d", cfg.JournalMinN)
	}
}

func TestJournalMinNAbsentIsZero(t *testing.T) {
	g, r := writeLayers(t, "gate_timeout_min: 8\n", "")
	cfg, err := Load(g, r)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.JournalMinN != 0 {
		t.Fatalf("без ключа порог в конфиге — 0 (умолчание решает store.ResolveMinN), получили %d", cfg.JournalMinN)
	}
}

func TestJournalMinNNegativeIsLoadError(t *testing.T) {
	for _, tc := range []struct{ name, global, repo string }{
		{"глобальный слой", "journal_min_n: -3\n", ""},
		{"слой репозитория", "", "journal_min_n: -3\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, r := writeLayers(t, tc.global, tc.repo)
			_, err := Load(g, r)
			if err == nil {
				t.Fatalf("отрицательный journal_min_n должен быть ошибкой загрузки")
			}
			if !strings.Contains(err.Error(), "journal_min_n должен быть неотрицательным: -3") {
				t.Fatalf("ошибка должна называть ключ и значение, получили %v", err)
			}
		})
	}
}
