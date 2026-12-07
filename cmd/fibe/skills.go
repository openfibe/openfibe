// Package main — подкоманда fibe skills: перечисление найденных SKILL.md
// (design add-skills-loader §4).
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/skills"
)

// skillRoots возвращает корни поиска скиллов для репозитория repo.
// Без домашнего каталога глобальный корень отпадает.
func skillRoots(repo string) []skills.Root {
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	return skills.DefaultRoots(home, repo)
}

// skillNotes возвращает строки сводки прогона о скиллах и их предупреждениях
// (nil, если скиллов и предупреждений нет).
func skillNotes(rep *run.RunReport) []string {
	if rep == nil || (len(rep.Skills) == 0 && len(rep.SkillWarnings) == 0) {
		return nil
	}
	var notes []string
	if len(rep.Skills) > 0 {
		parts := make([]string, 0, len(rep.Skills))
		for _, s := range rep.Skills {
			parts = append(parts, fmt.Sprintf("%s (%s)", s.Name, s.Reason))
		}
		notes = append(notes, "Скиллы: "+strings.Join(parts, ", "))
	}
	for _, w := range rep.SkillWarnings {
		notes = append(notes, "Предупреждение скилла: "+w)
	}
	return notes
}

// shellStatus — колонка SHELL: число вставок и их статус по skills.allow_shell.
func shellStatus(s skills.Skill) string {
	if s.ShellCmds == 0 {
		return "-"
	}
	if s.ShellAllowed {
		return fmt.Sprintf("разрешён (%d)", s.ShellCmds)
	}
	return fmt.Sprintf("заглушка (%d)", s.ShellCmds)
}

// cmdSkills реализует fibe skills [флаги]: перечисляет найденные скиллы,
// отдельно — перекрытые копии, проблемы разбора и имена из allow_shell без глобального скилла.
// Коды выхода: 0 — корни и конфиг прочитаны (проблемы разбора код не меняют);
// 2 — ошибки использования, в том числе позиционный аргумент (команда их не принимает);
// 1 — ошибка чтения корня скиллов или конфига.
func cmdSkills(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("skills", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		repoDir = fs.String("repo", ".", "корень git-репозитория")
		jsonOut = fs.Bool("json", false, "вывести каталог скиллов в формате JSON")
	)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "fibe skills: лишние аргументы: %s\n", strings.Join(fs.Args(), " "))
		return 2
	}
	absRepo, err := filepath.Abs(*repoDir)
	if err != nil {
		fmt.Fprintf(stderr, "fibe skills: %v\n", err)
		return 1
	}
	globalDir, _ := config.GlobalDir()
	cfg, err := config.Load(globalDir, absRepo)
	if err != nil {
		fmt.Fprintf(stderr, "fibe skills: %v\n", err)
		return 1
	}
	roots := skillRoots(absRepo)
	cat, err := skills.Discover(roots, cfg.Skills.AllowShell)
	if err != nil {
		fmt.Fprintf(stderr, "fibe skills: %v\n", err)
		return 1
	}
	if *jsonOut {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(cat); err != nil {
			fmt.Fprintf(stderr, "fibe skills: сборка JSON: %v\n", err)
			return 1
		}
		return 0
	}
	printSkillsTable(stdout, cat, roots)
	return 0
}

// printSkillsTable печатает таблицу выбираемых скиллов и блоки перекрытых копий,
// проблем разбора и allow_shell без скилла; каждый блок — только если непуст.
func printSkillsTable(w io.Writer, cat *skills.Catalog, roots []skills.Root) {
	if len(cat.Skills) == 0 {
		dirs := make([]string, 0, len(roots))
		for _, r := range roots {
			dirs = append(dirs, r.Dir)
		}
		fmt.Fprintf(w, "Скиллы не найдены. Корни: %s\n", strings.Join(dirs, ", "))
	} else {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "ИМЯ\tКОРЕНЬ\tТРИГГЕРЫ\tPATHS\tSHELL\tПУТЬ")
		for _, s := range cat.Skills {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
				s.Name, s.Root, strings.Join(s.Triggers, ", "), strings.Join(s.Paths, ", "),
				shellStatus(s), s.Dir)
		}
		_ = tw.Flush()
	}
	if len(cat.Shadowed) > 0 {
		fmt.Fprintln(w, "Перекрыты:")
		for _, sh := range cat.Shadowed {
			fmt.Fprintf(w, "  %s: %s (выигрывает %s)\n", sh.Name, sh.Dir, sh.By)
		}
	}
	if len(cat.Problems) > 0 {
		fmt.Fprintln(w, "Проблемы:")
		for _, p := range cat.Problems {
			fmt.Fprintf(w, "  %s: %s\n", p.Dir, p.Error)
		}
	}
	if len(cat.UnknownAllowShell) > 0 {
		fmt.Fprintf(w, "allow_shell без скилла в ~/.claude/skills: %s\n", strings.Join(cat.UnknownAllowShell, ", "))
	}
}
