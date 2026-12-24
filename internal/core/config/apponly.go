package config

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// checkAppOnlyKeys запрещает ключи настроек приложения в profiles.yaml:
// instructions и stage_profiles живут только в app.yaml, и проект не должен
// их задавать. Разбираются только ключи верхнего уровня; ошибка синтаксиса —
// не дело этой проверки, её назовёт основной разбор.
func checkAppOnlyKeys(data []byte) error {
	var top map[string]yaml.Node
	if err := yaml.Unmarshal(data, &top); err != nil {
		return nil
	}
	for _, key := range []string{"instructions", "stage_profiles", "spec_review"} {
		if _, ok := top[key]; ok {
			return fmt.Errorf("%s can be set only in the app settings (~/.config/fibe/app.yaml)", key)
		}
	}
	return nil
}
