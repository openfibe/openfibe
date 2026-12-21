package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native/tools"
	"github.com/openfibe/openfibe/internal/core/skills"
)

// maxRulesBytes — предел AGENTS.md в системном промпте.
const maxRulesBytes = 64 << 10

// Состояния AGENTS.md в снимке инструкций.
const (
	ruleOK         = "ok"
	ruleMissing    = "missing"
	ruleUnreadable = "unreadable"
	ruleTruncated  = "truncated"
)

// rulesInfo — метаданные AGENTS.md без его текста.
type rulesInfo struct {
	state string
	size  int64  // размер файла
	shown int    // сколько байт файла осталось в тексте (для truncated)
	err   string // причина для unreadable
}

// repoRules читает AGENTS.md из корня рабочей копии; ссылка наружу не читается.
// Ошибка чтения файла хода не роняет: она уходит в метаданные.
func repoRules(repo string) (string, rulesInfo, error) {
	root, err := os.OpenRoot(repo)
	if err != nil {
		return "", rulesInfo{}, fmt.Errorf("open the working copy: %w", err)
	}
	defer root.Close()
	fi, err := root.Stat("AGENTS.md")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", rulesInfo{state: ruleUnreadable, err: err.Error()}, nil
	}
	if err != nil || !fi.Mode().IsRegular() {
		return "", rulesInfo{state: ruleMissing}, nil
	}
	info := rulesInfo{state: ruleUnreadable, size: fi.Size()}
	f, err := root.Open("AGENTS.md")
	if err != nil {
		info.err = err.Error()
		return "", info, nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxRulesBytes+1))
	if err != nil {
		info.err = err.Error()
		return "", info, nil
	}
	if len(data) <= maxRulesBytes {
		info.state = ruleOK
		return strings.TrimSpace(string(data)), info, nil
	}
	cut := maxRulesBytes
	for cut > 0 && !utf8.RuneStart(data[cut]) {
		cut--
	}
	info.state, info.shown = ruleTruncated, cut
	return string(data[:cut]) + fmt.Sprintf("\n[AGENTS.md is cut: %d bytes shown of %d]", cut, fi.Size()), info, nil
}

// mentionRe — упоминание файла: @путь или @"путь" в начале, после пробела, скобки или кавычки.
var mentionRe = regexp.MustCompile(`(?:^|[\s(\[{«"'])@(?:"([^"\n]+)"|([^\s"]+))`)

// mentions возвращает упомянутые пути, которые есть в рабочей копии и не каталоги.
func mentions(repo, text string) []string {
	var out []string
	for _, m := range mentionRe.FindAllStringSubmatch(text, -1) {
		names := []string{m[1]}
		if m[1] == "" {
			// Знак в конце может быть и частью имени: сначала имя целиком.
			names = []string{m[2], strings.TrimRight(m[2], ".,;:!?)]}»'")}
		}
		for _, name := range names {
			name = filepath.Clean(name)
			if !filepath.IsLocal(name) {
				continue
			}
			fi, err := os.Stat(filepath.Join(repo, name))
			// Файл без доступа — тоже файл: причину назовёт чтение.
			if err != nil && errors.Is(err, fs.ErrNotExist) || err == nil && fi.IsDir() {
				continue
			}
			if !slices.Contains(out, name) {
				out = append(out, name)
			}
			break
		}
	}
	return out
}

// attached — упомянутые файлы: тексты блоками <file> и картинки (chat-images).
type attached struct {
	files  []string
	images []attachedImage
}

type attachedImage struct {
	name, mediaType string
	data            []byte
}

// attachments читает упомянутые файлы по правилам read_file; картинка — картинкой.
func attachments(ctx context.Context, repo, text string) (attached, error) {
	var out attached
	names := mentions(repo, text)
	if len(names) == 0 {
		return out, nil
	}
	set, err := tools.New(tools.Options{Root: repo, Mode: executor.ModeReadOnly, Images: true})
	if err != nil {
		return out, err
	}
	for _, name := range names {
		res := set.Exec(ctx, "read_file", mustJSON(map[string]string{"path": name}))
		if res.IsError {
			return attached{}, fmt.Errorf("attach @%s: %s", name, res.Content)
		}
		if res.Image != nil {
			out.images = append(out.images, attachedImage{name: name, mediaType: res.Image.MediaType, data: res.Image.Data})
			continue
		}
		if strings.ContainsRune(res.Content, 0) {
			return attached{}, fmt.Errorf("attach @%s: the file is binary", name)
		}
		out.files = append(out.files, fmt.Sprintf("<file path=%q>\n%s\n</file>", name, strings.TrimSuffix(res.Content, "\n")))
	}
	return out, nil
}

// compose собирает содержимое сообщений: слова пользователя, файлы и скиллы — отдельными блоками.
func (s *Service) compose(ctx context.Context, id string, model turnModel, items []Queued) (msgs []history.Message, notices []string, err error) {
	used, err := s.injectedSkills(ctx, id, model)
	if err != nil {
		return nil, nil, err
	}
	for _, item := range items {
		text := item.Text
		var out []json.RawMessage
		if strings.TrimSpace(text) != "" {
			out = append(out, textContentBlock(text))
		}
		for _, ref := range item.Images {
			out = append(out, imageBlock(ref))
		}
		att, err := attachments(ctx, model.repo, text)
		if err != nil {
			// Файл стал негодным, пока сообщение ждало: слова пользователя важнее вложения.
			notices = append(notices, err.Error())
		}
		for _, im := range att.images {
			ref := ImageRef{Name: im.name, MediaType: im.mediaType}
			if ref.ID, err = s.opts.Store.PutImage(ctx, id, im.mediaType, im.data); err != nil {
				return nil, nil, err
			}
			out = append(out, imageBlock(ref))
		}
		msg := history.Message{Role: "user", Selection: item.selection}
		blocks := att.files
		if model.catalog != nil {
			explicit := explicitSkill(model.catalog, text)
			catalog := *model.catalog
			catalog.Skills = slices.DeleteFunc(slices.Clone(catalog.Skills), func(x skills.Skill) bool {
				return used[x.Name] && !slices.Contains(explicit, x.Name)
			})
			res, err := skills.Prepare(ctx, skills.Request{Catalog: &catalog, Explicit: explicit, Task: text, RepoRoot: model.repo})
			if err != nil {
				return nil, nil, err
			}
			if res.Block != "" {
				blocks = append(blocks, strings.TrimSpace(res.Block))
			}
			for _, a := range res.Applied {
				used[a.Name] = true
				msg.Injected = append(msg.Injected, history.InjectedSkill{Name: a.Name, Dir: a.Dir})
			}
			notices = append(notices, res.Warnings...)
		}
		for _, b := range blocks {
			out = append(out, textContentBlock(b))
		}
		msg.Content = mustJSON(out)
		msgs = append(msgs, msg)
	}
	return msgs, notices, nil
}

// explicitSkill — скилл, названный первым словом «/имя».
func explicitSkill(c *skills.Catalog, text string) []string {
	first, _, _ := strings.Cut(strings.TrimSpace(strings.ReplaceAll(text, "\n", " ")), " ")
	name, ok := strings.CutPrefix(first, "/")
	if !ok || !slices.ContainsFunc(c.Skills, func(x skills.Skill) bool { return x.Name == name }) {
		return nil
	}
	return []string{name}
}

// injectedSkills — скиллы, чьи тела уже есть в сообщениях диалога.
func (s *Service) injectedSkills(ctx context.Context, id string, model turnModel) (map[string]bool, error) {
	used := map[string]bool{}
	if model.catalog == nil {
		return used, nil
	}
	msgs, err := s.opts.Store.Messages(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, m := range live(msgs) {
		if m.Role != "user" {
			continue
		}
		for _, sk := range m.Injected {
			if slices.ContainsFunc(model.catalog.Skills, func(x skills.Skill) bool { return x.Name == sk.Name && x.Dir == sk.Dir }) {
				used[sk.Name] = true
			}
		}
	}
	return used, nil
}
