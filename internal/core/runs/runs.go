// Package runs читает прогоны проекта из .fibe/runs для окна (add-gui 5.5):
// и запущенные из диалога, и запущенные fibe в терминале. Только чтение.
package runs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

const (
	// MaxPatch — больший патч кандидата не показывается.
	MaxPatch = 5 << 20
	// MaxLog — от лога гейта показывается конец такой длины.
	MaxLog = 1 << 20
	// maxTask — сколько текста задачи читается.
	maxTask = 1 << 20
	// MaxReport — наибольший report.json и plan.json: больше — не отчёт fibe.
	MaxReport = 8 << 20
)

// ErrBadID — id не называет каталог прогона проекта.
var ErrBadID = errors.New("not a run of this project")

// Item — прогон в списке.
type Item struct {
	ID           string
	Task         string // первая строка задачи
	Status       run.Status
	EntryMode    string // "do" — fibe do, "" — fibe run
	Slider       run.Slider
	StartedAt    time.Time // нет отчёта — время каталога
	WallSeconds  float64
	PaidCalls    int
	MaxPaidCalls int
	Candidates   int
	WinnerIndex  int
	Error        string
	// Broken — почему отчёт не читается; остальные поля, кроме ID, Task и StartedAt, пусты.
	Broken string
}

// Candidate — кандидат прогона с его файлами.
type Candidate struct {
	Label      string // c1, c2, …, repair, escalation
	Result     swarm.CandidateResult
	Patch      string
	GateLog    string
	GateLogCut bool // показан только конец лога
	// Problem — почему патча нет или ему нельзя верить (не совпал с суммой в отчёте).
	Problem string
}

// Detail — прогон целиком.
type Detail struct {
	ID         string
	Report     run.RunReport
	Task       string
	Plan       json.RawMessage // plan.json fibe do; nil — плана нет
	Candidates []Candidate
}

// List — прогоны проекта root, новые первыми.
func List(ctx context.Context, root string) ([]Item, error) {
	base := filepath.Join(root, ".fibe", "runs")
	ents, err := os.ReadDir(base)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list runs: %w", err)
	}
	var out []Item
	for _, e := range ents {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !e.IsDir() {
			continue // ссылки и файлы — не прогоны
		}
		dir := filepath.Join(base, e.Name())
		it := Item{ID: e.Name(), Task: firstLine(readCapped(filepath.Join(dir, "task.md"), maxTask))}
		rep, err := readReport(dir)
		if err != nil {
			it.Broken = err.Error()
			if info, err := e.Info(); err == nil {
				it.StartedAt = info.ModTime()
			}
			out = append(out, it)
			continue
		}
		it.Status, it.EntryMode, it.Slider, it.StartedAt = rep.Status, rep.EntryMode, rep.Slider, rep.StartedAt
		it.WallSeconds, it.PaidCalls, it.MaxPaidCalls = rep.WallSeconds, rep.PaidCalls, rep.MaxPaidCalls
		it.Candidates, it.WinnerIndex, it.Error = len(rep.Candidates), rep.WinnerIndex, rep.Error
		out = append(out, it)
	}
	slices.SortStableFunc(out, func(a, b Item) int {
		if c := b.StartedAt.Compare(a.StartedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

// Load — прогон id проекта root с текстом задачи, планом, патчами и логами гейта.
func Load(ctx context.Context, root, id string) (Detail, error) {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, `/\`) {
		return Detail{}, fmt.Errorf("open run %q: %w", id, ErrBadID)
	}
	dir := filepath.Join(root, ".fibe", "runs", id)
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return Detail{}, fmt.Errorf("open run %q: %w", id, err)
		}
		return Detail{}, fmt.Errorf("open run %q: %w", id, ErrBadID)
	}
	rep, err := readReport(dir)
	if err != nil {
		return Detail{}, fmt.Errorf("open run %q: %w", id, err)
	}
	d := Detail{ID: id, Report: rep, Task: readCapped(filepath.Join(dir, "task.md"), maxTask)}
	if raw, err := readLimited(filepath.Join(dir, "plan.json"), MaxReport); err == nil && json.Valid(raw) {
		d.Plan = raw
	}
	for _, c := range rep.Candidates {
		name := fmt.Sprintf("c%d", c.Index)
		d.Candidates = append(d.Candidates, candidate(dir, name, name, c, rep.ArtifactSHA256))
	}
	if rep.Repair != nil {
		d.Candidates = append(d.Candidates, candidate(dir, "repair", "repair1", *rep.Repair, rep.ArtifactSHA256))
	}
	if rep.Escalation != nil {
		d.Candidates = append(d.Candidates, candidate(dir, "escalation", "escalate", *rep.Escalation, rep.ArtifactSHA256))
	}
	return d, ctx.Err()
}

func readReport(dir string) (run.RunReport, error) {
	var rep run.RunReport
	data, err := readLimited(filepath.Join(dir, "report.json"), MaxReport)
	if errors.Is(err, os.ErrNotExist) {
		return rep, errors.New("no report.json: the run is still going or stopped before it saved one")
	}
	if err != nil {
		return rep, fmt.Errorf("read report.json: %w", err)
	}
	if err := json.Unmarshal(data, &rep); err != nil {
		return rep, fmt.Errorf("parse report.json: %w", err)
	}
	return rep, nil
}

// candidate читает патч и лог гейта; сумма патча, если отчёт её знает, сверяется.
func candidate(dir, label, file string, res swarm.CandidateResult, sums map[string]string) Candidate {
	c := Candidate{Label: label, Result: res}
	data, err := readLimited(filepath.Join(dir, file+".patch"), MaxPatch)
	switch {
	case errors.Is(err, os.ErrNotExist):
		c.Problem = "the patch file is missing"
	case errors.Is(err, errTooLarge):
		c.Problem = "the patch is too large to show"
	case err != nil:
		c.Problem = fmt.Sprintf("read the patch: %v", err)
	default:
		if want, ok := sums[file+".patch"]; ok && want != hexSum(data) {
			c.Problem = "the patch file does not match report.json: it is from another run"
		} else {
			c.Patch = string(data)
		}
	}
	c.GateLog, c.GateLogCut = readTail(filepath.Join(dir, file+".gate.log"), MaxLog)
	return c
}

var errTooLarge = errors.New("file too large")

// errNotPlain — файл прогона — ссылка, канал или устройство: такой не читается
// (в чужом репозитории report.json может указывать на /dev/zero или чужой файл).
var errNotPlain = errors.New("not a regular file")

// openPlain открывает обычный файл, не переходя по ссылке.
func openPlain(path string) (*os.File, error) {
	lst, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !lst.Mode().IsRegular() {
		return nil, errNotPlain
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	// Подменили между Lstat и Open — не тот файл.
	if st, err := f.Stat(); err != nil || !os.SameFile(lst, st) {
		f.Close()
		return nil, errNotPlain
	}
	return f, nil
}

func readLimited(path string, limit int) ([]byte, error) {
	f, err := openPlain(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, errTooLarge
	}
	return data, nil
}

// readCapped — начало файла не длиннее limit; нет файла — "".
func readCapped(path string, limit int) string {
	f, err := openPlain(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, _ := io.ReadAll(io.LimitReader(f, int64(limit)))
	return string(data)
}

// readTail — конец файла не длиннее limit, с начала целой строки, если она есть.
func readTail(path string, limit int) (string, bool) {
	f, err := openPlain(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() <= int64(limit) {
		data, _ := io.ReadAll(io.LimitReader(f, int64(limit)))
		return string(data), false
	}
	buf := make([]byte, limit)
	n, _ := f.ReadAt(buf, st.Size()-int64(limit))
	buf = buf[:n]
	if i := bytes.IndexByte(buf, '\n'); i >= 0 && i+1 < len(buf) {
		buf = buf[i+1:]
	}
	return string(buf), true
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	return s
}

func hexSum(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}
