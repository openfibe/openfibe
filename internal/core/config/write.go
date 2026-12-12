package config

// Запись конфига (add-gui 5.7, спека app-settings «Запись конфига не портит его»).
// Дерево yaml.Node только находит место правки, а меняется сам текст: полная
// перезапись дерева теряет пустые строки и меняет оформление. Результат каждой
// правки сверяется по смыслу с ожидаемым (прежний документ плюс правка), весь
// файл — теми же правилами, что Load; пишется через временный файл и rename.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// File — файл конфига: путь, содержимое и версия (SHA-256 содержимого; "" — файла нет).
type File struct {
	Path    string
	Data    []byte
	Version string
}

// ErrChanged — файл на диске уже не тот, что видел пользователь.
var ErrChanged = errors.New("the config file changed on disk")

// ChangedError — файл изменили снаружи; Now — его новое содержимое.
type ChangedError struct{ Now File }

func (e *ChangedError) Error() string {
	return fmt.Sprintf("%s: %s, review the new content and try again", e.Now.Path, ErrChanged)
}

func (e *ChangedError) Is(target error) bool { return target == ErrChanged }

// Edit — правка одного ключа: Key — путь от корня, Value — новое значение
// (строка, число, bool, список, map), Delete — убрать ключ. Раздел, оставшийся
// пустым после удаления, убирается вместе с ним.
type Edit struct {
	Key    []string
	Value  any
	Delete bool
}

// GlobalPath — общий конфиг в globalDir.
func GlobalPath(globalDir string) string { return filepath.Join(globalDir, "profiles.yaml") }

// RepoPath — конфиг репозитория.
func RepoPath(repoDir string) string { return filepath.Join(repoDir, ".fibe", "profiles.yaml") }

func versionOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ReadFile читает файл конфига; отсутствующий файл — пустой File без ошибки.
func ReadFile(path string) (File, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return File{Path: path}, nil
	}
	if err != nil {
		return File{}, fmt.Errorf("read config %s: %w", path, err)
	}
	return File{Path: path, Data: data, Version: versionOf(data)}, nil
}

// Save применяет правки к слою конфига (repo — слой репозитория repoDir, иначе
// общий в globalDir), если его версия на диске — base. Результат проверяется
// вместе с другим слоем теми же правилами, что Load; неверный не записывается.
func Save(globalDir, repoDir string, repo bool, base string, edits []Edit) (File, error) {
	var path string
	switch {
	case repo && repoDir == "":
		return File{}, errors.New("save config: no repository")
	case repo:
		path = RepoPath(repoDir)
		if err := refuseRepoLink(repoDir); err != nil {
			return File{}, err
		}
	case globalDir == "":
		return File{}, errors.New("save config: no shared config directory")
	default:
		path = GlobalPath(globalDir)
	}
	return SaveYAML(path, base, edits, func(data []byte) error {
		_, err := load(globalDir, repoDir, map[string][]byte{path: data})
		return err
	})
}

// refuseRepoLink отказывает в записи слоя репозитория, если .fibe или
// .fibe/profiles.yaml — ссылка: её может закоммитить чужой репозиторий, и правка
// ушла бы в файл вне проекта (design untrusted-repo-edges §1). По ссылкам пишутся
// только общий конфиг и app.yaml (dotfiles пользователя).
func refuseRepoLink(repoDir string) error {
	for _, p := range []string{filepath.Join(repoDir, ".fibe"), RepoPath(repoDir)} {
		st, err := os.Lstat(p)
		if err == nil && st.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("save config: %s is a link; edit the file it points to by hand", p)
		}
	}
	return nil
}

// SaveYAML применяет правки к YAML-файлу path, если его версия — base; check
// проверяет новое содержимое до записи.
func SaveYAML(path, base string, edits []Edit, check func(data []byte) error) (File, error) {
	cur, err := ReadFile(path)
	if err != nil {
		return File{}, err
	}
	if cur.Version != base {
		return File{}, &ChangedError{Now: cur}
	}
	data, err := applyEdits(cur.Data, edits)
	if err != nil {
		return File{}, fmt.Errorf("edit config %s: %w", path, err)
	}
	if err := check(data); err != nil {
		return File{}, err
	}
	if err := writeAtomic(path, data, cur.Version); err != nil {
		return File{}, err
	}
	return File{Path: path, Data: data, Version: versionOf(data)}, nil
}

// writeAtomic пишет файл через временный рядом и rename; права прежнего файла
// сохраняются. Перед rename версия сверяется ещё раз.
func writeAtomic(path string, data []byte, base string) (err error) {
	// Конфиг-ссылка (dotfiles) остаётся ссылкой: пишем в её цель.
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("save config %s: %w", path, err)
	}
	mode := fs.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, ".profiles-*.yaml")
	if err != nil {
		return fmt.Errorf("save config %s: %w", path, err)
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Chmod(mode)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("save config %s: %w", path, err)
	}
	now, err := ReadFile(path)
	if err != nil {
		return err
	}
	if now.Version != base {
		return &ChangedError{Now: now}
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("save config %s: %w", path, err)
	}
	return nil
}

// applyEdits применяет правки по очереди.
func applyEdits(src []byte, edits []Edit) ([]byte, error) {
	for _, e := range edits {
		next, err := applyEdit(src, e)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", strings.Join(e.Key, "."), err)
		}
		src = next
	}
	return src, nil
}

// applyEdit пробует точную правку текста, затем — перезапись раздела верхнего
// уровня, который её содержит; годится первый вариант, совпавший по смыслу с ожидаемым.
func applyEdit(src []byte, e Edit) ([]byte, error) {
	if len(e.Key) == 0 {
		return nil, errors.New("empty key")
	}
	e.Value = jsonInts(e.Value)
	doc, err := parseDoc(src)
	if err != nil {
		return nil, err
	}
	var old any
	if err := yaml.Unmarshal(src, &old); err != nil {
		return nil, err
	}
	want, err := applyPlain(old, e)
	if err != nil {
		return nil, err
	}
	for _, try := range []func([]byte, *yaml.Node, Edit) ([]byte, error){precise, reencodeTop} {
		out, err := try(src, doc, e)
		if err != nil {
			continue
		}
		var got any
		if yaml.Unmarshal(out, &got) == nil && reflect.DeepEqual(asRoot(got), want) {
			return out, nil
		}
		// Дерево могло измениться неудачной попыткой: следующей — свежее.
		if doc, err = parseDoc(src); err != nil {
			return nil, err
		}
	}
	return nil, errors.New("cannot change this value without touching others; edit the file by hand")
}

// parseDoc разбирает документ; корень — mapping или пусто.
func parseDoc(src []byte) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(src, &doc); err != nil {
		return nil, err
	}
	if doc.Kind == 0 {
		return &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}, nil
	}
	root := doc.Content[0]
	if root.Kind == yaml.ScalarNode && root.Tag == "!!null" {
		doc.Content[0] = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		return &doc, nil
	}
	if root.Kind != yaml.MappingNode {
		return nil, errors.New("the config must be a mapping of keys")
	}
	return &doc, nil
}

// asRoot — разобранный документ как корень: файл без ключей (пустой или только
// комментарии) — пустой mapping, как у applyPlain.
func asRoot(doc any) any {
	if doc == nil {
		return normalize(map[string]any{})
	}
	return normalize(doc)
}

// normalize приводит значение к виду yaml.Unmarshal в any.
func normalize(v any) any {
	b, err := yaml.Marshal(v)
	if err != nil {
		return v
	}
	var out any
	if err := yaml.Unmarshal(b, &out); err != nil {
		return v
	}
	return out
}

// applyPlain — ожидаемый документ: правка на разобранном значении.
func applyPlain(doc any, e Edit) (any, error) {
	root, _ := normalize(doc).(map[string]any)
	if root == nil {
		root = map[string]any{}
	}
	if e.Delete {
		deletePlain(root, e.Key)
		return normalize(root), nil
	}
	m := root
	for i, k := range e.Key[:len(e.Key)-1] {
		next, ok := m[k]
		if !ok || next == nil {
			nm := map[string]any{}
			m[k] = nm
			m = nm
			continue
		}
		nm, ok := next.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s is not a mapping", strings.Join(e.Key[:i+1], "."))
		}
		m = nm
	}
	m[e.Key[len(e.Key)-1]] = normalize(e.Value)
	return normalize(root), nil
}

// deletePlain убирает ключ и опустевшие из-за этого разделы.
func deletePlain(m map[string]any, key []string) bool {
	k := key[0]
	if len(key) == 1 {
		_, ok := m[k]
		delete(m, k)
		return ok
	}
	sub, ok := m[k].(map[string]any)
	if !ok {
		return false
	}
	if deletePlain(sub, key[1:]) && len(sub) == 0 {
		delete(m, k)
	}
	return true
}

// step — шаг отступа файла: разница колонок вложенного блочного mapping; 2 по умолчанию.
func step(n *yaml.Node) int {
	if n.Kind == yaml.MappingNode && n.Style&yaml.FlowStyle == 0 {
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if v.Kind == yaml.MappingNode && v.Style&yaml.FlowStyle == 0 && len(v.Content) > 0 && v.Content[0].Column > k.Column {
				return v.Content[0].Column - k.Column
			}
			if s := step(v); s > 0 {
				return s
			}
		}
	}
	return 0
}

func docStep(doc *yaml.Node) int {
	if s := step(doc.Content[0]); s > 0 {
		return s
	}
	return 2
}

// find — номер пары ключа k в mapping m; -1 — нет.
func find(m *yaml.Node, k string) int {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == k {
			return i
		}
	}
	return -1
}

// lines — строки текста с концами.
func lines(src []byte) []string {
	if len(src) == 0 {
		return nil
	}
	out := strings.SplitAfter(string(src), "\n")
	if out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

func indentOf(l string) int { return len(l) - len(strings.TrimLeft(l, " ")) }

func blank(l string) bool { return strings.TrimSpace(l) == "" }

func commentLine(l string) bool { return strings.HasPrefix(strings.TrimSpace(l), "#") }

// entryEnd — последняя строка записи блочного mapping с ключом в строке at
// (с 0) и отступом ind: дальше идут строки глубже, а у списка — и на том же
// отступе с «- ». Пустые строки и комментарии в конце записи ей не принадлежат.
func entryEnd(ls []string, at, ind int, seq bool) int {
	last := at
	for j := at + 1; j < len(ls); j++ {
		l := ls[j]
		if blank(l) || commentLine(l) {
			continue
		}
		t := strings.TrimSpace(l)
		if d := indentOf(l); d > ind || (d == ind && seq && (t == "-" || strings.HasPrefix(t, "- "))) {
			last = j
			continue
		}
		break
	}
	return last
}

// encodeEntry — «key: value» блоком с отступом ind и шагом st, каждая строка с концом.
func encodeEntry(key string, val *yaml.Node, ind, st int) (string, error) {
	m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, val}}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(st)
	if err := enc.Encode(m); err != nil {
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	pad := strings.Repeat(" ", ind)
	var out strings.Builder
	for _, l := range lines(b.Bytes()) {
		if blank(l) {
			out.WriteString(l)
			continue
		}
		out.WriteString(pad + l)
	}
	return out.String(), nil
}

// jsonInts — целые float64 (числа из JSON окна) как int64, вглубь карт и списков:
// yaml.v3 пишет float64 через 'g', и 1048576 стало бы 1.048576e+06.
func jsonInts(v any) any {
	switch x := v.(type) {
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1<<53 {
			return int64(x)
		}
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = jsonInts(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = jsonInts(e)
		}
		return out
	}
	return v
}

// valueNode — узел значения правки; оставшиеся ключи пути вкладываются в него.
func valueNode(rest []string, v any) (*yaml.Node, error) {
	var n yaml.Node
	if err := n.Encode(v); err != nil {
		return nil, err
	}
	node := &n
	for i := len(rest) - 1; i >= 0; i-- {
		node = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{{Kind: yaml.ScalarNode, Tag: "!!str", Value: rest[i]}, node}}
	}
	return node, nil
}

func splice(ls []string, from, to int, text string) []byte {
	var b strings.Builder
	for _, l := range ls[:from] {
		b.WriteString(l)
	}
	b.WriteString(text)
	for _, l := range ls[to:] {
		b.WriteString(l)
	}
	return []byte(b.String())
}

// precise правит только строки самой записи.
func precise(src []byte, doc *yaml.Node, e Edit) ([]byte, error) {
	ls := lines(src)
	st := docStep(doc)
	m := doc.Content[0]
	var holders []*yaml.Node // mapping каждого уровня пути
	// Flow-раздел точной правкой не распознаётся: сверка по смыслу отправит его в reencodeTop.
	for i, k := range e.Key {
		holders = append(holders, m)
		p := find(m, k)
		if p < 0 {
			if e.Delete {
				return src, nil
			}
			val, err := valueNode(e.Key[i+1:], e.Value)
			if err != nil {
				return nil, err
			}
			return insert(ls, m, k, val, i == 0, st)
		}
		key, val := m.Content[p], m.Content[p+1]
		if i == len(e.Key)-1 {
			if e.Delete {
				return deleteEntry(ls, holders, e.Key)
			}
			return setEntry(ls, key, val, e.Value, st)
		}
		if val.Kind != yaml.MappingNode {
			if val.Kind == yaml.ScalarNode && val.Tag == "!!null" {
				nv, err := valueNode(e.Key[i+1:], e.Value)
				if err != nil {
					return nil, err
				}
				return replaceEntry(ls, key, val, nv, st)
			}
			return nil, fmt.Errorf("%s is not a mapping", strings.Join(e.Key[:i+1], "."))
		}
		m = val
	}
	return nil, errors.New("unreachable")
}

// insert добавляет «k: val» в конец блочного mapping m.
func insert(ls []string, m *yaml.Node, k string, val *yaml.Node, root bool, st int) ([]byte, error) {
	if len(m.Content) == 0 {
		if !root {
			return nil, errors.New("empty mapping")
		}
		text, err := encodeEntry(k, val, 0, st)
		if err != nil {
			return nil, err
		}
		if n := len(ls); n > 0 && !strings.HasSuffix(ls[n-1], "\n") {
			ls[n-1] += "\n"
		}
		return splice(ls, len(ls), len(ls), text), nil
	}
	lastKey, lastVal := m.Content[len(m.Content)-2], m.Content[len(m.Content)-1]
	ind := lastKey.Column - 1
	end := entryEnd(ls, lastKey.Line-1, ind, lastVal.Kind == yaml.SequenceNode)
	text, err := encodeEntry(k, val, ind, st)
	if err != nil {
		return nil, err
	}
	if !strings.HasSuffix(ls[end], "\n") {
		ls[end] += "\n"
	}
	return splice(ls, end+1, end+1, text), nil
}

// setEntry меняет значение ключа: скаляр — на месте, с комментарием строки; прочее — записью целиком.
func setEntry(ls []string, key, val *yaml.Node, v any, st int) ([]byte, error) {
	nv, err := valueNode(nil, v)
	if err != nil {
		return nil, err
	}
	if val.Kind == yaml.ScalarNode && nv.Kind == yaml.ScalarNode && val.Tag != "!!null" && val.Style&(yaml.LiteralStyle|yaml.FoldedStyle) == 0 {
		if out, ok := scalarInPlace(ls, val, nv); ok {
			return out, nil
		}
	}
	return replaceEntry(ls, key, val, nv, st)
}

// scalarInPlace заменяет текст однострочного скаляра val текстом nv.
func scalarInPlace(ls []string, val, nv *yaml.Node) ([]byte, bool) {
	text, err := yaml.Marshal(nv)
	if err != nil {
		return nil, false
	}
	t := strings.TrimSuffix(string(text), "\n")
	if strings.Contains(t, "\n") {
		return nil, false
	}
	at := val.Line - 1
	if at < 0 || at >= len(ls) {
		return nil, false
	}
	l := ls[at]
	start := byteCol(l, val.Column-1)
	if start < 0 {
		return nil, false
	}
	n := tokenLen(l[start:], val)
	if n <= 0 {
		return nil, false
	}
	ls2 := append([]string(nil), ls...)
	ls2[at] = l[:start] + t + l[start+n:]
	return splice(ls2, 0, 0, ""), true
}

// byteCol — байтовое смещение колонки col (в символах) строки l; -1 — нет такой.
func byteCol(l string, col int) int {
	i := 0
	for c := 0; c < col; c++ {
		if i >= len(l) {
			return -1
		}
		_, w := utf8.DecodeRuneInString(l[i:])
		i += w
	}
	return i
}

// tokenLen — длина текста скаляра в начале s: простой — его значение, в кавычках —
// до закрывающей кавычки этой строки; 0 — не распознан.
func tokenLen(s string, val *yaml.Node) int {
	switch {
	case val.Style&yaml.DoubleQuotedStyle != 0:
		for i := 1; i < len(s); i++ {
			switch s[i] {
			case '\\':
				i++
			case '"':
				return i + 1
			case '\n':
				return 0
			}
		}
	case val.Style&yaml.SingleQuotedStyle != 0:
		for i := 1; i < len(s); i++ {
			if s[i] == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					i++
					continue
				}
				return i + 1
			}
			if s[i] == '\n' {
				return 0
			}
		}
	default:
		if strings.HasPrefix(s, val.Value) {
			return len(val.Value)
		}
	}
	return 0
}

// replaceEntry заменяет строки записи key целиком на «key: nv».
func replaceEntry(ls []string, key, val, nv *yaml.Node, st int) ([]byte, error) {
	ind := key.Column - 1
	end := entryEnd(ls, key.Line-1, ind, val.Kind == yaml.SequenceNode)
	text, err := encodeEntry(key.Value, nv, ind, st)
	if err != nil {
		return nil, err
	}
	return splice(ls, key.Line-1, end+1, text), nil
}

// deleteEntry убирает запись (и раздел, который из-за этого опустеет) вместе с
// комментарием над ключом; двойная пустая строка на месте записи схлопывается.
func deleteEntry(ls []string, holders []*yaml.Node, path []string) ([]byte, error) {
	lvl := len(path) - 1
	for lvl > 0 && len(holders[lvl].Content) == 2 {
		lvl--
	}
	m := holders[lvl]
	p := find(m, path[lvl])
	key, val := m.Content[p], m.Content[p+1]
	start := key.Line - 1
	if key.HeadComment != "" {
		n := strings.Count(key.HeadComment, "\n") + 1
		ok := start-n >= 0
		for j := start - n; ok && j < start; j++ {
			ok = commentLine(ls[j])
		}
		if ok {
			start -= n
		}
	}
	end := entryEnd(ls, key.Line-1, key.Column-1, val.Kind == yaml.SequenceNode)
	out := append(append([]string(nil), ls[:start]...), ls[end+1:]...)
	if start > 0 && blank(out[start-1]) && (start >= len(out) || blank(out[start])) {
		out = append(out[:start-1], out[start:]...)
	}
	return splice(out, 0, 0, ""), nil
}

// reencodeTop правит дерево и перезаписывает раздел верхнего уровня, содержащий
// правку (или весь документ, если корень — flow).
func reencodeTop(src []byte, doc *yaml.Node, e Edit) ([]byte, error) {
	root := doc.Content[0]
	if err := editNode(root, e.Key, e); err != nil {
		return nil, err
	}
	st := docStep(doc)
	ls := lines(src)
	if root.Style&yaml.FlowStyle != 0 || len(ls) == 0 {
		var b bytes.Buffer
		enc := yaml.NewEncoder(&b)
		enc.SetIndent(st)
		if err := enc.Encode(doc); err != nil {
			return nil, err
		}
		return b.Bytes(), enc.Close()
	}
	// Исходные строки записи — по исходному дереву.
	orig, err := parseDoc(src)
	if err != nil {
		return nil, err
	}
	op := find(orig.Content[0], e.Key[0])
	np := find(root, e.Key[0])
	if op < 0 {
		return nil, errors.New("new top-level key")
	}
	okey, oval := orig.Content[0].Content[op], orig.Content[0].Content[op+1]
	end := entryEnd(ls, okey.Line-1, okey.Column-1, oval.Kind == yaml.SequenceNode)
	text := ""
	if np >= 0 {
		if text, err = encodeEntry(okey.Value, root.Content[np+1], okey.Column-1, st); err != nil {
			return nil, err
		}
	}
	return splice(ls, okey.Line-1, end+1, text), nil
}

// editNode применяет правку к дереву.
func editNode(m *yaml.Node, key []string, e Edit) error {
	p := find(m, key[0])
	if len(key) == 1 {
		if e.Delete {
			if p >= 0 {
				m.Content = append(m.Content[:p], m.Content[p+2:]...)
			}
			return nil
		}
		nv, err := valueNode(nil, e.Value)
		if err != nil {
			return err
		}
		if p >= 0 {
			m.Content[p+1] = nv
			return nil
		}
		m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key[0]}, nv)
		return nil
	}
	if p < 0 {
		if e.Delete {
			return nil
		}
		nv, err := valueNode(key[1:], e.Value)
		if err != nil {
			return err
		}
		m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key[0]}, nv)
		return nil
	}
	sub := m.Content[p+1]
	if sub.Kind == yaml.ScalarNode && sub.Tag == "!!null" && !e.Delete {
		nv, err := valueNode(key[1:], e.Value)
		if err != nil {
			return err
		}
		m.Content[p+1] = nv
		return nil
	}
	if sub.Kind != yaml.MappingNode {
		return fmt.Errorf("%s is not a mapping", key[0])
	}
	if err := editNode(sub, key[1:], e); err != nil {
		return err
	}
	if e.Delete && len(sub.Content) == 0 {
		m.Content = append(m.Content[:p], m.Content[p+2:]...)
	}
	return nil
}
