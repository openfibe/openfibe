package config

import "testing"

// opencode-go, спека app-settings «Семейство по названию модели».
func TestFamilyOf(t *testing.T) {
	for model, want := range map[string]string{
		"qwen3.8-max": "qwen", "qwen/qwen4-35b-a3b": "qwen", "Swift-Qwen4-35B": "qwen", "qwq-32b": "qwen",
		"glm-5.3-flash": "glm", "z-ai/glm-5.3": "glm", "moonshotai/kimi-k2.7-code": "kimi", "kimi-k3.1-pro": "kimi",
		"claude-haiku-5-5": "claude", "gpt-6-luna": "gpt", "o3-mini": "gpt", "chatgpt-4o-latest": "gpt", "openai/gpt-oss-120b": "gpt",
		"deepseek-v4.1-flash": "deepseek", "google/gemma-4-26b-a4b-it:free": "gemini", "models/gemini-4-argon": "gemini",
		"mistralai/mixtral-8x22b": "mistral", "codestral-2": "mistral", "meta-llama/llama-4-maverick": "llama",
		"longcat-2.5": "longcat", "step-5": "step", "olmo3": "olmo",
		// Одна линейка — одно имя (ревью opencode-go).
		"codellama-34b": "llama", "codeqwen1.5-7b": "qwen", "qvq-72b": "qwen", "codegemma-7b": "gemini", "chatglm3-6b": "glm",
		"voxtral-small": "mistral", "mathstral-7b": "mistral", "moonshot-v1-128k": "kimi",
		"hunyuan-large": "hunyuan", "hy4-flash": "hunyuan", "hybrid-1": "hybrid",
		// Способ сжатия и окончание названия — не семейство.
		"Yi-34B-GPTQ": "yi", "phi-4-GPTQ": "phi", "marco-o1": "marco", "gpt4o": "gpt",
		// «o1» — имя модели, а не начало любого слова на «o».
		"opus-mini": "opus",
		"405":       "405", "": "", " ": "", "a/": "",
	} {
		if got := FamilyOf(model); got != want {
			t.Errorf("FamilyOf(%q) = %q, want %q", model, got, want)
		}
	}
}
