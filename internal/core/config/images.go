package config

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// checkProfileImages проверяет поля images и web_search до разбора в структуру: ошибка
// yaml.Unmarshal назвала бы только строку, а не профиль (chat-images).
func checkProfileImages(data []byte) error {
	var doc struct {
		Profiles map[string]struct {
			Images    yaml.Node `yaml:"images"`
			WebSearch yaml.Node `yaml:"web_search"`
		} `yaml:"profiles"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil // синтаксис разберёт и назовёт основной разбор
	}
	for name, p := range doc.Profiles {
		if n := p.Images; n.Kind != 0 && (n.Kind != yaml.ScalarNode || n.ShortTag() != "!!bool") {
			return fmt.Errorf("profile %s: images must be true or false, got %q", name, n.Value)
		}
		if n := p.WebSearch; n.Kind != 0 && (n.Kind != yaml.ScalarNode || n.ShortTag() != "!!bool") {
			return fmt.Errorf("profile %s: web_search must be true or false, got %q", name, n.Value)
		}
	}
	return nil
}
