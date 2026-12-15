package config

import (
	"strings"
	"unicode"
)

// familyNames — начала слов в названиях моделей и их семейства. На семействах
// держится правило Cross-Family, поэтому родственные линейки сведены в одно имя.
var familyNames = []struct{ prefix, family string }{
	{"claude", "claude"},
	{"gpt", "gpt"}, {"chatgpt", "gpt"}, {"codex", "gpt"},
	{"gemini", "gemini"}, {"gemma", "gemini"},
	{"qwen", "qwen"}, {"qwq", "qwen"},
	{"glm", "glm"}, {"kimi", "kimi"}, {"deepseek", "deepseek"}, {"minimax", "minimax"}, {"grok", "grok"}, {"llama", "llama"},
	{"mistral", "mistral"}, {"mixtral", "mistral"}, {"ministral", "mistral"}, {"codestral", "mistral"},
	{"devstral", "mistral"}, {"magistral", "mistral"}, {"pixtral", "mistral"},
}

// FamilyOf определяет семейство по идентификатору модели (opencode-go, design §6):
// поставщик, версия и вариант в имя не входят; "" — названия нет.
func FamilyOf(model string) string {
	s := strings.ToLower(strings.TrimSpace(model))
	s = s[strings.LastIndex(s, "/")+1:]
	words := strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if len(words) == 0 {
		return ""
	}
	for _, w := range words {
		switch w {
		case "o1", "o3", "o4":
			return "gpt"
		}
		for _, f := range familyNames {
			if strings.HasPrefix(w, f.prefix) {
				return f.family
			}
		}
	}
	if name := strings.TrimRightFunc(words[0], unicode.IsDigit); name != "" {
		return name
	}
	return words[0]
}
