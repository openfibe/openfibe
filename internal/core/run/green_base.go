package run

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/openfibe/openfibe/internal/core/gate"
)

// Храним только последнее успешное измерение, без вывода и значений окружения.
type greenBase struct {
	mu       sync.Mutex
	key      [32]byte
	duration time.Duration
	valid    bool
}

func baseKey(s RunSpec, dir, sha string) ([32]byte, bool) {
	var zero [32]byte
	tc := s.Toolchain
	if tc == nil || tc.Name != "go" || tc.Setup != "" || len(tc.Deps) != 0 || s.Sandbox != nil || len(s.FrozenTests) != 0 || s.GateMode != gate.ModeRedGreen || sha == "" {
		return zero, false
	}
	env := os.Environ()
	sort.Strings(env)
	fields := strings.Fields(s.GateCmd)
	if len(fields) == 0 {
		return zero, false
	}
	var tools []string
	for _, name := range []string{"go", "sh", fields[0]} {
		path := name
		if !strings.Contains(name, "/") {
			var err error
			path, err = exec.LookPath(name)
			if err != nil {
				return zero, false
			}
		}
		id := path
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		st, err := os.Stat(path)
		if err != nil || !st.Mode().IsRegular() || st.Mode()&0111 == 0 {
			return zero, false
		}
		if filepath.IsAbs(id) {
			tools = append(tools, fmt.Sprintf("%s:%d:%d:%d", id, st.Size(), st.Mode(), st.ModTime().UnixNano()))
		} else {
			data, err := os.ReadFile(path)
			if err != nil {
				return zero, false
			}
			tools = append(tools, fmt.Sprintf("%s:%x", id, sha256.Sum256(data)))
		}
	}
	data, err := json.Marshal([]any{s.RepoRoot, sha, s.GateCmd, s.GateTimeout, tc, env, tools})
	if err != nil {
		return zero, false
	}
	return sha256.Sum256(data), true
}

func (c *greenBase) check(ctx context.Context, s RunSpec, dir, sha string) (gate.Result, error) {
	if err := ctx.Err(); err != nil {
		return gate.Result{}, fmt.Errorf("preflight cancelled: %w", err)
	}
	key, ok := baseKey(s, dir, sha)
	if ok {
		c.mu.Lock()
		hit, d := c.valid && c.key == key, c.duration
		c.mu.Unlock()
		if hit && ctx.Err() == nil {
			return gate.Result{Passed: true, Duration: d}, gate.ErrBaseGreen
		}
	}
	res, err := gate.PreflightIn(ctx, s.Sandbox, dir, s.GateMode, s.GateCmd, s.GateTimeout)
	if ok {
		c.mu.Lock()
		defer c.mu.Unlock()
		if res.Passed && !res.TimedOut && res.ExitCode == 0 && errors.Is(err, gate.ErrBaseGreen) && ctx.Err() == nil {
			c.valid, c.key, c.duration = true, key, res.Duration
		} else if c.key == key {
			c.valid = false
		}
	}
	return res, err
}
