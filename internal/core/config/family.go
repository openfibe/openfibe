package config

import (
	"strings"
	"unicode"
)

// familyNames — части слов в названиях моделей и их семейства: codellama и llama —
// одна линейка. На семействах держится правило Cross-Family, поэтому родственные
// линейки сведены в одно имя.
var familyNames = []struct{ part, family string }{
	{"claude", "claude"}, {"chatgpt", "gpt"}, {"codex", "gpt"},
	{"gemini", "gemini"}, {"gemma", "gemini"},
	{"qwen", "qwen"}, {"qwq", "qwen"}, {"qvq", "qwen"},
	{"glm", "glm"}, {"kimi", "kimi"}, {"moonshot", "kimi"}, {"deepseek", "deepseek"}, {"minimax", "minimax"},
	{"grok", "grok"}, {"llama", "llama"}, {"hunyuan", "hunyuan"},
	{"mistral", "mistral"}, {"mixtral", "mistral"}, {"ministral", "mistral"}, {"codestral", "mistral"}, {"devstral", "mistral"},
	{"magistral", "mistral"}, {"pixtral", "mistral"}, {"voxtral", "mistral"}, {"mathstral", "mistral"},
}

// familyWords — короткие имена: совпадать должно всё слово без номера версии, иначе
// gptq (способ сжатия) стал бы gpt.
var familyWords = map[string]string{"gpt": "gpt", "hy": "hunyuan"}

// FamilyOf определяет семейство по идентификатору модели (opencode-go, design §6):
// поставщик, версия и вариант в имя не входят; "" — названия нет.
func FamilyOf(model string) string {
	s := strings.ToLower(strings.TrimSpace(model))
	s = s[strings.LastIndex(s, "/")+1:]
	words := strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if len(words) == 0 {
		return ""
	}
	switch words[0] {
	case "o1", "o3", "o4":
		return "gpt"
	}
	for _, w := range words {
		for _, f := range familyNames {
			if strings.Contains(w, f.part) {
				return f.family
			}
		}
		// gpt4o — gpt: имя кончается на первой цифре.
		if i := strings.IndexFunc(w, unicode.IsDigit); i > 0 {
			w = w[:i]
		}
		if family, ok := familyWords[w]; ok {
			return family
		}
	}
	if name := strings.TrimRightFunc(words[0], unicode.IsDigit); name != "" {
		return name
	}
	return words[0]
}
