package chat

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type followTasks struct {
	Open, Checked []string
}

func (l followTasks) total() int { return len(l.Open) + len(l.Checked) }

func (l followTasks) first() string {
	if len(l.Open) == 0 {
		return ""
	}
	return l.Open[0]
}

func taskFile(change string) string { return "openspec/changes/" + change + "/tasks.md" }

func readFollowTasks(root, change string) (followTasks, error) {
	var list followTasks
	if !filepath.IsLocal(change) || change == "." || strings.ContainsAny(change, "/\\") || strings.Contains(change, "..") {
		return list, fmt.Errorf("invalid change name %q", change)
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return list, fmt.Errorf("open chat copy: %w", err)
	}
	defer dir.Close()
	info, err := dir.Stat(taskFile(change))
	if err != nil {
		return list, fmt.Errorf("inspect task list: %w", err)
	}
	if !info.Mode().IsRegular() {
		return list, errors.New("expected a regular task list")
	}
	data, err := dir.ReadFile(taskFile(change))
	if err != nil {
		return list, fmt.Errorf("read change tasks: %w", err)
	}
	re := regexp.MustCompile(`^[ \t]*[-*+][ \t]+\[([^\]\r\n])\][ \t]+(.+)$`)
	for _, line := range strings.Split(string(data), "\n") {
		m := re.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		text := strings.TrimSpace(m[2])
		if text == "" {
			continue
		}
		if strings.EqualFold(m[1], "x") {
			list.Checked = append(list.Checked, text)
		} else {
			list.Open = append(list.Open, text)
		}
	}
	if list.total() == 0 {
		return list, fmt.Errorf("no tasks in %s", taskFile(change))
	}
	return list, nil
}

func followChanges(root string) ([]string, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.Open("openspec/changes")
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer entries.Close()
	names, err := entries.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	var changes []string
	for _, entry := range names {
		if !entry.IsDir() || entry.Name() == "archive" {
			continue
		}
		if tasks, err := readFollowTasks(root, entry.Name()); err == nil && len(tasks.Open) > 0 {
			changes = append(changes, entry.Name())
		}
	}
	return changes, nil
}
