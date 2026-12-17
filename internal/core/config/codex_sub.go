package config

import "fmt"

// Профиль подписки ChatGPT (change codex-subscription): программу codex ведёт
// программа codex. Своего адреса, формата и исполнителя у него нет, поиска
// сервис не выдаёт; семейство по умолчанию gpt.

// checkCodexSubProfile проверяет поля профиля codex_sub и ставит семейство по
// умолчанию.
func checkCodexSubProfile(name string, p *Profile) error {
	if p.CodexSandbox != "" && p.CodexSandbox != "read-only" {
		return fmt.Errorf("profile %s: codex_sandbox must be read-only", name)
	}
	if v := p.CodexApprovalPolicy; v != "" && v != "never" && v != "on-request" {
		return fmt.Errorf("profile %s: codex_approval_policy must be never or on-request", name)
	}
	if p.Kind != KindCodexSub {
		if p.CodexSandbox != "" || p.CodexApprovalPolicy != "" {
			return fmt.Errorf("profile %s: codex permissions require codex_sub", name)
		}
		return nil
	}
	if p.Family == "" {
		p.Family = "gpt"
	}
	if p.BaseURL != "" {
		return fmt.Errorf("profile %s: kind codex_sub runs the codex program, base_url must not be set", name)
	}
	if p.Executor != "" {
		return fmt.Errorf("profile %s: kind codex_sub has a single executor, executor must not be set", name)
	}
	if p.WebSearch != nil && *p.WebSearch {
		return fmt.Errorf("profile %s: codex_sub models do not get web search, web_search must not be true", name)
	}
	return nil
}
