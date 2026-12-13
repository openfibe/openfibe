package config

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// checkProfileImages проверяет поле images до разбора в структуру: ошибка
// yaml.Unmarshal назвала бы только строку, а не профиль (chat-images).
func checkProfileImages(data []byte) error {
	var doc struct {
		Profiles map[string]struct {
			Images yaml.Node `yaml:"images"`
		} `yaml:"profiles"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil // синтаксис разберёт и назовёт основной разбор
	}
	for name, p := range doc.Profiles {
		if n := p.Images; n.Kind != 0 && (n.Kind != yaml.ScalarNode || n.ShortTag() != "!!bool") {
			return fmt.Errorf("profile %s: images must be true or false, got %q", name, n.Value)
		}
	}
	return nil
}
