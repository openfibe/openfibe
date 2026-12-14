package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/native/tools"
	"github.com/openfibe/openfibe/internal/core/webfetch"
)

// Чтение страницы web_fetch и согласие по происхождению адреса (chat-web, design §7–8).

// WebFetcher — чтение страницы для web_fetch.
type WebFetcher interface {
	Fetch(ctx context.Context, rawURL string, offset int) (webfetch.Page, error)
}

// FetchCard — содержимое карточки history.PendingFetch.
type FetchCard struct {
	ToolUseID string `json:"tool_use_id"`
	URL       string `json:"url"`
	Site      string `json:"site"` // схема, хост и порт: на него действует «всегда»
}

var webFetchSpec = tools.Spec{
	Name: "web_fetch",
	Description: "Read a web page by its http or https address. HTML comes back as plain text with link addresses, text and JSON as they are, an image as an image. " +
		"A long page comes in parts: call again with the offset from the hint at the end of the result. " +
		"Addresses of this machine and the local network are refused. An address that did not come from the user, a web search or a page already read with web_fetch waits for the user's approval.",
	InputSchema: json.RawMessage(`{"type":"object","properties":{"url":{"type":"string","description":"the http or https address"},` +
		`"offset":{"type":"integer","description":"the character to start from; 0 by default"}},"required":["url"]}`),
}

// webFetch исполняет вызов web_fetch: согласие, затем чтение.
func (r *turnRun) webFetch(input json.RawMessage) tools.Result {
	var in struct {
		URL    string `json:"url"`
		Offset int    `json:"offset"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return tools.Result{Content: "web_fetch: invalid input: " + err.Error(), IsError: true}
	}
	in.URL = strings.TrimSpace(in.URL)
	if normalizeURL(in.URL) == "" {
		return tools.Result{Content: "web_fetch: the url is not an http or https address", IsError: true}
	}
	if refused, ok := r.fetchAllowed(in.URL); !ok {
		return refused
	}
	page, err := r.s.opts.Fetcher.Fetch(r.ctx, in.URL, in.Offset)
	if err != nil {
		return tools.Result{Content: err.Error(), IsError: true}
	}
	return tools.Result{Content: page.Render(), Image: page.Image}
}

// fetchAllowed решает, можно ли читать адрес: он был в диалоге, сайт разрешён
// «всегда» или пользователь разрешил в карточке. Отказ — результат для модели.
func (r *turnRun) fetchAllowed(raw string) (tools.Result, bool) {
	msgs, err := r.s.opts.Store.Messages(context.Background(), r.d.id)
	if err != nil {
		return tools.Result{Content: "web_fetch: " + err.Error(), IsError: true}, false
	}
	if webSources(live(msgs))[normalizeURL(raw)] {
		return tools.Result{}, true
	}
	site := siteOf(raw)
	d := r.d
	d.mu.Lock()
	if d.sites[site] {
		d.mu.Unlock()
		return tools.Result{}, true
	}
	p, err := r.card(history.PendingFetch, FetchCard{ToolUseID: r.call, URL: raw, Site: site})
	if err != nil {
		d.mu.Unlock()
		return tools.Result{Content: "web_fetch: " + err.Error(), IsError: true}, false
	}
	answer := make(chan Decision, 1)
	d.decisions[p.ID] = answer
	d.mu.Unlock()
	select {
	case got := <-answer:
		if got.Allow {
			return tools.Result{}, true
		}
		text := "the user rejected reading " + raw
		if c := strings.TrimSpace(got.Comment); c != "" {
			text += ": " + c
		}
		return tools.Result{Content: text, IsError: true}, false
	case <-r.ctx.Done():
		return tools.Result{Content: "wait for the user's decision: " + context.Cause(r.ctx).Error(), IsError: true}, false
	}
}

// urlPattern — адрес в тексте; края уточняет trimURL.
var urlPattern = regexp.MustCompile("(?i)https?://[^\\s<>\"'`]+")

// webSources — нормализованные адреса, которые модель не могла подложить: из
// текста пользователя, найденного поиском, ссылок на источники и страниц,
// прочитанных web_fetch. Остальные результаты инструментов и ошибки — не
// источник: модель кладёт туда что хочет (эхо входа, файл, команда).
func webSources(msgs []history.Message) map[string]bool {
	out := map[string]bool{}
	add := func(raw string) {
		if k := normalizeURL(raw); k != "" {
			out[k] = true
		}
	}
	addText := func(text string) {
		for _, u := range urlPattern.FindAllString(text, -1) {
			add(trimURL(u))
		}
	}
	type block struct {
		Type      string          `json:"type"`
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		ToolUseID string          `json:"tool_use_id"`
		IsError   bool            `json:"is_error"`
		Text      string          `json:"text"`
		Content   json.RawMessage `json:"content"`
		Citations []struct {
			URL string `json:"url"`
		} `json:"citations"`
	}
	var all [][]block
	names := map[string]string{} // id вызова → имя инструмента
	for _, m := range msgs {
		raw, err := blocksOf(m.Content)
		if err != nil {
			all = append(all, nil)
			continue
		}
		var bs []block
		for _, b := range raw {
			var x block
			if json.Unmarshal(b, &x) != nil {
				continue
			}
			if m.Role == "assistant" && x.Type == "tool_use" {
				names[x.ID] = x.Name
			}
			bs = append(bs, x)
		}
		all = append(all, bs)
	}
	for i, m := range msgs {
		for _, x := range all[i] {
			switch {
			case m.Role == "user" && x.Type == "text":
				addText(x.Text)
			case m.Role == "user" && x.Type == "tool_result" && !x.IsError:
				text := toolResultText(x.Content)
				switch names[x.ToolUseID] {
				case webFetchSpec.Name:
					addText(text)
				case "WebSearch":
					for _, u := range searchLinks(text) {
						add(u)
					}
				}
			case m.Role == "assistant" && x.Type == "web_search_tool_result":
				var found []struct {
					URL string `json:"url"`
				}
				if json.Unmarshal(x.Content, &found) == nil {
					for _, f := range found {
						add(f.URL)
					}
				}
			case m.Role == "assistant" && x.Type == "text":
				for _, c := range x.Citations {
					add(c.URL)
				}
			}
		}
	}
	return out
}

// toolResultText — текст результата инструмента: строка или текстовые блоки.
func toolResultText(content json.RawMessage) string {
	var s string
	if json.Unmarshal(content, &s) == nil {
		return s
	}
	return strings.Join(contentTexts(content), "\n")
}

// searchLinks — адреса из списка «Links: [...]» результата WebSearch Claude.
// Строка запроса и пересказ рядом — текст, на который влияет модель, они не в счёт.
func searchLinks(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "Links:")
		if !ok {
			continue
		}
		var links []struct {
			URL string `json:"url"`
		}
		if json.NewDecoder(strings.NewReader(rest)).Decode(&links) != nil {
			continue
		}
		for _, l := range links {
			out = append(out, l.URL)
		}
	}
	return out
}

// trimURL снимает пунктуацию, окружающую адрес в тексте: точку и запятую в конце
// предложения, закрывающую скобку без пары внутри адреса.
func trimURL(u string) string {
	for u != "" {
		last := u[len(u)-1]
		switch last {
		case '.', ',', ';', ':', '!', '?':
			u = u[:len(u)-1]
			continue
		case ')', ']', '}':
			open := map[byte]byte{')': '(', ']': '[', '}': '{'}[last]
			if strings.Count(u, string(open)) < strings.Count(u, string(last)) {
				u = u[:len(u)-1]
				continue
			}
		}
		return u
	}
	return u
}

// normalizeURL — ключ сравнения адресов: без якоря и порта по умолчанию, хост в
// нижнем регистре, пустой путь — «/»; "" — не адрес http/https.
func normalizeURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	u.Host = hostKey(u)
	u.Fragment, u.RawFragment = "", ""
	if u.Path == "" && u.RawPath == "" {
		u.Path = "/"
	}
	return u.String()
}

// siteOf — сайт адреса для «всегда»: схема, хост и порт без порта по умолчанию.
func siteOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Scheme) + "://" + hostKey(u)
}

func hostKey(u *url.URL) string {
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		return host + ":" + port
	}
	return host
}

// decideFetch отвечает на карточку чтения; d.mu взят.
func (s *Service) decideFetch(d *dialog, p history.Pending, dec Decision) error {
	var c FetchCard
	if err := json.Unmarshal(p.Payload, &c); err != nil {
		return fmt.Errorf("read fetch card: %w", err)
	}
	if err := s.resolve(d, p.ID, dec); err != nil {
		return err
	}
	if dec.Allow && dec.Always && c.Site != "" {
		d.sites[c.Site] = true
	}
	return nil
}
