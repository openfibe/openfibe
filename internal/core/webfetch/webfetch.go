// Package webfetch читает страницу по адресу для диалога (change chat-web,
// design §7): только публичные адреса, с пределами времени, объёма и
// перенаправлений, HTML — читаемым текстом в UTF-8.
package webfetch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"

	"golang.org/x/net/html/charset"

	"github.com/openfibe/openfibe/internal/core/native/tools"
)

// Пределы по умолчанию (chat-web, решение 9).
const (
	DefaultTimeout  = 30 * time.Second
	DefaultMaxBytes = 5 << 20
	DefaultMaxText  = 30000
	maxRedirects    = 5
)

// Options — настройки чтения; нулевые значения — пределы по умолчанию.
type Options struct {
	Timeout  time.Duration
	MaxBytes int64
	MaxText  int // знаков текста за один вызов
	// Blocked — запрещён ли адрес соединения; nil — Local. Тесты разрешают свой сервер.
	Blocked func(netip.Addr) bool
}

// Fetcher читает страницы; состояние только для чтения.
type Fetcher struct {
	client   *http.Client
	timeout  time.Duration
	maxBytes int64
	maxText  int
}

// Page — прочитанная страница или её часть.
type Page struct {
	URL         string // адрес после перенаправлений
	ContentType string // тип без параметров
	Text        string // часть текста [Offset, Offset+MaxText)
	Offset      int
	Total       int          // знаков текста всего
	Image       *tools.Image // картинка вместо текста
}

// New создаёт Fetcher.
func New(opts Options) *Fetcher {
	f := &Fetcher{timeout: opts.Timeout, maxBytes: opts.MaxBytes, maxText: opts.MaxText}
	if f.timeout <= 0 {
		f.timeout = DefaultTimeout
	}
	if f.maxBytes <= 0 {
		f.maxBytes = DefaultMaxBytes
	}
	if f.maxText <= 0 {
		f.maxText = DefaultMaxText
	}
	blocked := opts.Blocked
	if blocked == nil {
		blocked = Local
	}
	// Проверка — по адресу, с которым соединяемся: так закрыты и перенаправления,
	// и смена ответа DNS. Прокси не используется: иначе проверялся бы адрес прокси.
	dialer := &net.Dialer{Timeout: f.timeout, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return fmt.Errorf("check address %s: %w", address, err)
		}
		if ip := ap.Addr().Unmap(); blocked(ip) {
			return fmt.Errorf("address %s is on this machine or the local network", ip)
		}
		return nil
	}}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   f.timeout,
		ResponseHeaderTimeout: f.timeout,
		MaxIdleConns:          4,
		IdleConnTimeout:       30 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	f.client = &http.Client{Transport: transport, Timeout: f.timeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > maxRedirects {
			return fmt.Errorf("more than %d redirects", maxRedirects)
		}
		if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
			return fmt.Errorf("redirect to %s: only http and https are read", req.URL.Scheme)
		}
		return nil
	}}
	return f
}

// CGNAT 100.64.0.0/10 и «этот хост» 0.0.0.0/8 — не публичные, но вне проверок netip.
var (
	cgnat    = netip.MustParsePrefix("100.64.0.0/10")
	thisHost = netip.MustParsePrefix("0.0.0.0/8")
)

// NAT64 (RFC 6052) и 6to4 (RFC 3056) несут адрес IPv4 внутри IPv6; NAT64
// локальной сети (RFC 8215) запрещён целиком: место IPv4 в нём задаёт сеть.
var (
	nat64      = netip.MustParsePrefix("64:ff9b::/96")
	nat64Local = netip.MustParsePrefix("64:ff9b:1::/48")
	sixToFour  = netip.MustParsePrefix("2002::/16")
)

// Local — адрес этой машины или локальной сети: loopback, частные (RFC 1918,
// ULA), link-local, unspecified, multicast, CGNAT, 0/8, IPv4-mapped их же и
// они же внутри NAT64 и 6to4.
func Local(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("") // с зоной Prefix.Contains всегда false
	if ip.Is6() {
		b := ip.As16()
		switch {
		case nat64Local.Contains(ip):
			return true
		case nat64.Contains(ip):
			return Local(netip.AddrFrom4([4]byte(b[12:16])))
		case sixToFour.Contains(ip):
			return Local(netip.AddrFrom4([4]byte(b[2:6])))
		}
	}
	return !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() || cgnat.Contains(ip) || thisHost.Contains(ip)
}

// Fetch читает страницу rawURL и отдаёт часть текста с offset (в знаках).
func (f *Fetcher) Fetch(ctx context.Context, rawURL string, offset int) (Page, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Page{}, fmt.Errorf("read %s: the address is not an http or https URL", rawURL)
	}
	if offset < 0 {
		return Page{}, fmt.Errorf("read %s: offset must not be negative", rawURL)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Page{}, fmt.Errorf("read %s: %w", rawURL, err)
	}
	req.Header.Set("User-Agent", "OpenFibe web_fetch")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain;q=0.9,*/*;q=0.8")
	resp, err := f.client.Do(req)
	if err != nil {
		return Page{}, f.requestError(ctx, rawURL, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, f.maxBytes+1))
	if err != nil {
		return Page{}, f.requestError(ctx, rawURL, err)
	}
	if int64(len(data)) > f.maxBytes {
		return Page{}, fmt.Errorf("read %s: the page is larger than %s", rawURL, sizeText(f.maxBytes))
	}
	final := *resp.Request.URL
	final.Fragment, final.RawFragment = "", "" // якорь на сервер не уходит
	page := Page{URL: final.String(), Offset: offset}
	if resp.StatusCode >= 400 {
		return Page{}, fmt.Errorf("read %s: the server returned %s: %s", rawURL, resp.Status, preview(data))
	}
	header := resp.Header.Get("Content-Type")
	mt, _, _ := mime.ParseMediaType(header)
	if header == "" || mt == "" {
		header = http.DetectContentType(data)
		mt, _, _ = mime.ParseMediaType(header)
	}
	page.ContentType = mt
	if len(data) == 0 {
		return page, nil
	}
	var text string
	switch {
	case mt == "text/html" || mt == "application/xhtml+xml":
		r, err := charset.NewReader(bytes.NewReader(data), header)
		if err != nil {
			r = bytes.NewReader(data)
		}
		if text, err = htmlText(r, resp.Request.URL); err != nil {
			return Page{}, fmt.Errorf("read %s: %w", rawURL, err)
		}
	case isText(mt):
		r, err := charset.NewReader(bytes.NewReader(data), header)
		if err != nil {
			r = bytes.NewReader(data)
		}
		raw, err := io.ReadAll(r)
		if err != nil {
			return Page{}, fmt.Errorf("read %s: decode text: %w", rawURL, err)
		}
		text = string(raw)
	case strings.HasPrefix(mt, "image/"):
		sniffed, ok := tools.SniffImage(data)
		if !ok {
			return Page{}, fmt.Errorf("read %s: unsupported content type %s", rawURL, mt)
		}
		if len(data) > tools.MaxImageBytes {
			return Page{}, fmt.Errorf("read %s: the image is larger than 3.75 MB (%d bytes)", rawURL, len(data))
		}
		if err := tools.CheckImageSide(page.URL, data); err != nil {
			return Page{}, fmt.Errorf("read %s: %w", rawURL, err)
		}
		page.ContentType, page.Image = sniffed, &tools.Image{MediaType: sniffed, Data: data}
		return page, nil
	default:
		return Page{}, fmt.Errorf("read %s: unsupported content type %s", rawURL, mt)
	}
	runes := []rune(text)
	page.Total = len(runes)
	if page.Total == 0 {
		return page, nil
	}
	if offset >= page.Total {
		return Page{}, fmt.Errorf("read %s: offset %d is past the end of the page (%d characters)", rawURL, offset, page.Total)
	}
	page.Text = string(runes[offset:min(offset+f.maxText, page.Total)])
	return page, nil
}

// Render — результат для модели: строка с адресом, типом и длиной, затем текст
// и подсказка о следующей части.
func (p Page) Render() string {
	if p.Image != nil {
		return fmt.Sprintf("%s: %s image", p.URL, p.ContentType) // до ": " — имя картинки в истории
	}
	if p.Total == 0 {
		return p.URL + ": the page is empty"
	}
	out := fmt.Sprintf("%s (%s, %d characters)\n%s", p.URL, p.ContentType, p.Total, p.Text)
	if end := p.Offset + len([]rune(p.Text)); end < p.Total {
		out += fmt.Sprintf("\n[%d more characters; call web_fetch with offset %d]", p.Total-end, end)
	}
	return out
}

// isText — тип, который отдаётся текстом как есть.
func isText(mt string) bool {
	return strings.HasPrefix(mt, "text/") || mt == "application/json" || mt == "application/xml" ||
		strings.HasSuffix(mt, "+json") || strings.HasSuffix(mt, "+xml") || mt == "application/javascript"
}

// requestError называет причину сбоя: таймаут, отмена или ошибка соединения.
func (f *Fetcher) requestError(ctx context.Context, rawURL string, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("read %s: interrupted: %w", rawURL, ctx.Err())
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return fmt.Errorf("read %s: timed out after %s", rawURL, f.timeout)
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return fmt.Errorf("read %s: %w", rawURL, err)
}

// preview — начало тела ответа об ошибке одной строкой.
func preview(data []byte) string {
	s := strings.Join(strings.Fields(string(bytes.ToValidUTF8(data, nil))), " ")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	if s == "" {
		return "empty body"
	}
	return s
}

func sizeText(n int64) string {
	if n%(1<<20) == 0 {
		return fmt.Sprintf("%d MB", n>>20)
	}
	return fmt.Sprintf("%d bytes", n)
}
