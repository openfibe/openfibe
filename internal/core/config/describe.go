package config

// Описание конфига для экрана настроек (add-gui 5.8, спека app-settings «Где живут
// настройки»): оба слоя как файлы, их ошибки, заданные ключи, действующий конфиг
// и файл, который задаёт каждое действующее значение.

import (
	"fmt"
	"slices"

	"gopkg.in/yaml.v3"
)

// LayerInfo — слой конфига: файл, его ошибка ("" — годен) и заданные в нём ключи.
type LayerInfo struct {
	File  File
	Error string
	// Set — заданные ключи: верхнего уровня, а у profiles, modes, skills и sandbox —
	// на уровень глубже (profiles.<имя>, modes.<режим>, sandbox.runtime).
	Set []string
	// Values — значения самого слоя; nil — файла нет или он с ошибкой.
	Values *Config
}

// Description — оба слоя, собранный конфиг и источники его значений.
type Description struct {
	Efforts map[string][]string `json:",omitempty"`
	Global  LayerInfo
	Repo    LayerInfo
	// Effective — собранный конфиг; nil, если его не собрать (Error — почему).
	Effective *Config
	Error     string
	// Modes — действующие параметры cheap, balanced и quality.
	Modes []Mode
	// Source — ключ из Set → путь файла, чьё значение действует.
	Source map[string]string
}

// sections — разделы, ключи которых описываются на уровень глубже.
var sections = []string{"profiles", "modes", "skills", "sandbox"}

// Describe описывает конфиг globalDir и repoDir (repoDir "" — без репозитория).
func Describe(globalDir, repoDir string) Description {
	d := Description{Source: map[string]string{}}
	d.Global = describeLayer(GlobalPath(globalDir), false)
	if repoDir != "" {
		d.Repo = describeLayer(RepoPath(repoDir), true)
	}
	for _, l := range []LayerInfo{d.Global, d.Repo} {
		for _, k := range l.Set {
			d.Source[k] = l.File.Path
		}
	}
	cfg, err := Load(globalDir, repoDir)
	if err != nil {
		d.Error = err.Error()
		return d
	}
	d.Effective = cfg
	d.Efforts = make(map[string][]string)
	for name, p := range cfg.Profiles {
		if levels := p.EffortLevels(); len(levels) > 0 {
			d.Efforts[name] = levels
		}
	}
	for _, name := range []string{ModeCheap, ModeBalanced, ModeQuality} {
		if m, err := cfg.Mode(name); err == nil {
			d.Modes = append(d.Modes, m)
		}
	}
	return d
}

func describeLayer(path string, repo bool) LayerInfo {
	f, err := ReadFile(path)
	l := LayerInfo{File: f}
	if err != nil {
		l.Error = err.Error()
		return l
	}
	if f.Version == "" {
		return l
	}
	l.Set = setKeys(f.Data)
	layer, err := readLayer(path, map[string][]byte{path: f.Data})
	if err == nil && repo {
		err = checkRepoLayer(layer)
	}
	if err != nil {
		l.Error = fmt.Sprintf("%s: %v", path, err)
		return l
	}
	l.Values = layer
	return l
}

// setKeys — заданные ключи документа; неразборный — те, что удалось прочесть (ни одного).
func setKeys(data []byte) []string {
	var doc map[string]any
	if yaml.Unmarshal(data, &doc) != nil {
		return nil
	}
	var out []string
	for k, v := range doc {
		sub, ok := v.(map[string]any)
		if !ok || !slices.Contains(sections, k) {
			out = append(out, k)
			continue
		}
		for name := range sub {
			out = append(out, k+"."+name)
		}
	}
	slices.Sort(out)
	return out
}

// Uses — где называют профиль name: собранный конфиг и слой, задающий профиль
// (DeleteProfile откажет ровно в этих случаях); nil — конфиг не собран.
func (d Description) Uses(name string) []string {
	if d.Effective == nil {
		return nil
	}
	layer := d.Global.Values
	if d.Repo.File.Path != "" && d.Source["profiles."+name] == d.Repo.File.Path {
		layer = d.Repo.Values
	}
	return usedBy(d.Effective, layer, name)
}

// usedBy — ключи собранного конфига cfg и самого слоя layer (nil — не прочитан),
// называющие профиль name: имя, перекрытое другим слоем, осталось бы в файле слоя
// без профиля.
func usedBy(cfg, layer *Config, name string) []string {
	uses := cfg.Uses(name)
	if layer != nil {
		for _, k := range layer.Uses(name) {
			if !slices.Contains(uses, k) {
				uses = append(uses, k)
			}
		}
	}
	return uses
}

// Uses — ключи, которые прямо называют профиль name: default_local, default_paid
// и параметры режимов. Такой профиль удалять нельзя.
func (c *Config) Uses(name string) []string {
	var out []string
	if c.DefaultLocal == name {
		out = append(out, "default_local")
	}
	if c.DefaultPaid == name {
		out = append(out, "default_paid")
	}
	for _, mode := range []string{ModeCheap, ModeBalanced, ModeQuality} {
		s := c.Modes.get(mode)
		if s == nil {
			continue
		}
		for _, f := range []struct{ key, val string }{{"local", s.Local}, {"paid", s.Paid}, {"orchestrator", s.Orchestrator}, {"judge", s.Judge}, {"planner", s.Planner}, {"test_author", s.TestAuthor}} {
			if f.val == name {
				out = append(out, "modes."+mode+"."+f.key)
			}
		}
		if slices.Contains(s.Reviewers, name) {
			out = append(out, "modes."+mode+".reviewers")
		}
	}
	return out
}
