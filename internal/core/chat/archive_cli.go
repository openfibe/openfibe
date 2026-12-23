package chat

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/proc"
)

// Для npm учитываем весь пакет и реальный интерпретатор. Поиск через PATH
// при запуске не используется.
func inspectCLI(ctx context.Context, t history.Tree, bin, node string) (history.CLITrust, error) {
	var v history.CLITrust
	resolve := func(name string) (string, error) {
		if !filepath.IsAbs(name) {
			return "", errors.New("select an absolute executable path")
		}
		real, e := filepath.EvalSymlinks(name)
		if e != nil {
			return "", fmt.Errorf("resolve executable: %w", e)
		}
		for _, root := range []string{t.Path, t.Source, t.Project, t.Common} {
			if root == "" {
				continue
			}
			project, err := os.Stat(root)
			if err != nil {
				return "", fmt.Errorf("verify project boundary: %w", err)
			}
			for dir := filepath.Dir(real); ; dir = filepath.Dir(dir) {
				parent, err := os.Stat(dir)
				if err != nil {
					return "", fmt.Errorf("verify installation path: %w", err)
				}
				if os.SameFile(project, parent) {
					return "", errors.New("select an installation outside project folders")
				}
				if dir == filepath.Dir(dir) {
					break
				}
			}
		}
		st, e := os.Stat(real)
		if e != nil || !st.Mode().IsRegular() || st.Mode()&0111 == 0 {
			return "", errors.New("select an executable file")
		}
		return real, nil
	}
	var err error
	v.Path, err = resolve(bin)
	if err != nil {
		return v, err
	}
	sum := sha256.New()
	hashFile := func(name string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := os.Lstat(name)
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("cannot verify CLI dependency %q", name)
		}
		f, err := os.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		fmt.Fprintf(sum, "%d:%s:%o:%d:", len(name), name, info.Mode(), info.Size())
		_, err = io.Copy(sum, f)
		return err
	}
	file, e := os.Open(v.Path)
	if e != nil {
		return v, e
	}
	var magic [2]byte
	_, e = io.ReadFull(file, magic[:])
	file.Close()
	if e != nil {
		return v, e
	}
	if string(magic[:]) == "#!" || strings.HasSuffix(v.Path, ".js") {
		v.Interpreter, err = resolve(node)
		if err != nil {
			return v, err
		}
		if err = hashFile(v.Interpreter); err != nil {
			return v, err
		}
		base, version, e := npmInstallation(ctx, v.Path)
		if e != nil {
			return v, e
		}
		v.Version = version
		err = filepath.WalkDir(base, func(name string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if d.IsDir() {
				return nil
			}
			if d.Type()&fs.ModeSymlink != 0 {
				target, err := filepath.EvalSymlinks(name)
				if err != nil || !strings.HasPrefix(target, base+string(filepath.Separator)) {
					return fmt.Errorf("unverified CLI link %q", name)
				}
				fmt.Fprintf(sum, "%q->%q", name, target)
				return nil
			}
			return hashFile(name)
		})
	} else {
		err = hashFile(v.Path)
		v.Version = "standalone"
	}
	if err != nil {
		return v, fmt.Errorf("verify OpenSpec installation: %w", err)
	}
	v.Digest = fmt.Sprintf("%x", sum.Sum(nil))
	return v, nil
}

func (s *Service) ArchiveCLI(ctx context.Context, id, bin, node, confirm string) (history.CLITrust, error) {
	if id == "" {
		if bin == "" && confirm == "" {
			saved, err := s.opts.Store.TrustedCLI(ctx)
			if saved == nil || err != nil {
				return history.CLITrust{}, err
			}
			return *saved, nil
		}
		v, err := inspectCLI(ctx, history.Tree{}, bin, node)
		if err != nil || confirm == "" {
			return v, err
		}
		if confirm != v.Digest {
			return v, errors.New("refresh the installation preview before confirming")
		}
		return v, s.opts.Store.SaveCLITrust(ctx, v)
	}
	d, err := s.lock(ctx, id)
	if err != nil {
		return history.CLITrust{}, err
	}
	defer d.mu.Unlock()
	t, err := s.opts.Store.Tree(ctx, id)
	if err != nil {
		return history.CLITrust{}, err
	}
	v, err := inspectCLI(ctx, t, bin, node)
	if err != nil || confirm == "" {
		return v, err
	}
	if v.Digest != confirm || d.gateCancel != nil || !d.follow.Enabled() {
		return v, errors.New("refresh the installation preview before confirming")
	}
	if err := s.opts.Store.SaveCLITrust(ctx, v); err != nil {
		return v, err
	}
	f := d.follow
	f.CLI = &v
	return v, s.saveFollow(d, f)
}

type cliRunner func(...string) ([]byte, error)

func archiveRunner(ctx context.Context, t history.Tree, dir string, want history.CLITrust) cliRunner {
	return func(args ...string) ([]byte, error) {
		v, err := inspectCLI(ctx, t, want.Path, want.Interpreter)
		if err != nil || v != want {
			return nil, errors.Join(errors.New("confirm the current OpenSpec installation again"), err)
		}
		validation := len(args) > 0 && args[0] == "validate"
		bin := v.Path
		if v.Interpreter != "" {
			args = append([]string{bin}, args...)
			bin = v.Interpreter
		}
		run, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		out, e := proc.RunNoLinger(run, dir, []string{"PATH=/usr/bin:/bin", "HOME=" + filepath.Dir(dir), "OPENSPEC_TELEMETRY=0", "CI=1"}, nil, time.Second, bin, args...)
		if run.Err() != nil || out.Lingered {
			return nil, errors.Join(run.Err(), errors.New("OpenSpec cancelled or left child processes"))
		}
		if e != nil && (!validation || out.ExitCode != 1 || !json.Valid(out.Stdout)) {
			diagnostic := strings.TrimSpace(string(out.Stderr))
			if diagnostic == "" {
				diagnostic = string(out.Stdout)
			}
			return nil, fmt.Errorf("run OpenSpec: %w (%s)", e, safeDiagnostic(diagnostic, 1000))
		}
		return out.Stdout, nil
	}
}

func strictIssues(run cliRunner, id, kind, body string) (map[string]int, error) {
	data, err := run("validate", id, "--type", kind, "--strict", "--json")
	if err != nil {
		return nil, err
	}
	var result struct {
		Items []struct {
			ID, Type string
			Valid    bool
			Issues   []struct{ Level, Path, Message string }
		}
	}
	if json.Unmarshal(data, &result) != nil || len(result.Items) != 1 || result.Items[0].ID != id || result.Items[0].Type != kind {
		return nil, errors.New("verify OpenSpec validation output")
	}
	item := result.Items[0]
	if !item.Valid && len(item.Issues) == 0 {
		return nil, fmt.Errorf("strict validation failed for %s", id)
	}
	titles := regexp.MustCompile("(?m)^### Requirement: (.+)$").FindAllStringSubmatch(strings.ReplaceAll(body, "\r\n", "\n"), -1)
	issues := map[string]int{}
	reqPath := regexp.MustCompile(`^requirements\[([0-9]+)\](.*)$`)
	for _, issue := range item.Issues {
		if kind != "spec" || issue.Level != "WARNING" {
			return nil, fmt.Errorf("validate %s: %s", id, issue.Message)
		}
		index := reqPath.FindStringSubmatch(issue.Path)
		if index == nil {
			return nil, fmt.Errorf("cannot match warning in %s at %s: %s", id, issue.Path, issue.Message)
		}
		n, err := strconv.Atoi(index[1])
		if err != nil || n >= len(titles) {
			return nil, fmt.Errorf("unknown requirement in %s", id)
		}
		title := titles[n][1]
		for i, t := range titles {
			if i != n && t[1] == title {
				return nil, fmt.Errorf("ambiguous requirement in %s", id)
			}
		}
		issues[specHash([]string{id, title, index[2], issue.Message})]++
	}
	return issues, nil
}

type npmManifest struct {
	Name, Version                      string
	Dependencies, OptionalDependencies map[string]string
}

func readManifest(dir string) (npmManifest, error) {
	var p npmManifest
	raw, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err == nil {
		err = json.Unmarshal(raw, &p)
	}
	return p, err
}

func npmInstallation(ctx context.Context, entry string) (string, string, error) {
	base := filepath.Dir(entry)
	var version string
	for ; ; base = filepath.Dir(base) {
		p, err := readManifest(base)
		if err == nil && p.Name == "@fission-ai/openspec" && p.Version != "" {
			version = p.Version
			break
		}
		if base == filepath.Dir(base) || filepath.Base(base) == "node_modules" {
			return "", "", errors.New("choose an identifiable OpenSpec npm installation")
		}
	}
	// Учитываем поднятые npm зависимости внутри пакета, запрещаем выход
	// к внешнему node_modules даже для установленных необязательных модулей.
	seen := map[string]bool{}
	pending := []string{base}
	for len(pending) > 0 {
		if err := ctx.Err(); err != nil {
			return "", "", err
		}
		dir := pending[0]
		pending = pending[1:]
		if seen[dir] {
			continue
		}
		seen[dir] = true
		p, e := readManifest(dir)
		if e != nil {
			return "", "", fmt.Errorf("read bundled dependency %s: %w", dir, e)
		}
		for dep := range p.OptionalDependencies {
			if p.Dependencies == nil {
				p.Dependencies = map[string]string{}
			}
			p.Dependencies[dep] = p.OptionalDependencies[dep]
		}
		for dep := range p.Dependencies {
			if !filepath.IsLocal(dep) || dep == "." || filepath.Clean(dep) != dep {
				return "", "", errors.New("invalid dependency name")
			}
			_, optional := p.OptionalDependencies[dep]
			for parent := dir; ; parent = filepath.Dir(parent) {
				if filepath.Base(parent) != "node_modules" {
					candidate := filepath.Join(parent, "node_modules", dep)
					real, e := filepath.EvalSymlinks(candidate)
					if e == nil {
						if !strings.HasPrefix(real, base+string(filepath.Separator)) {
							return "", "", fmt.Errorf("dependency %s resolves outside OpenSpec", dep)
						}
						pending = append(pending, real)
						break
					}
					if !errors.Is(e, os.ErrNotExist) {
						return "", "", fmt.Errorf("resolve dependency %s: %w", dep, e)
					}
				}
				if parent == base && !optional {
					return "", "", fmt.Errorf("missing bundled dependency %s", dep)
				}
				if parent == filepath.Dir(parent) {
					break
				}
			}
		}
	}
	return base, version, nil
}
