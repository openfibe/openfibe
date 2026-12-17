package webfetch

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Тесты чтения страницы (change chat-web, design §7). Сервер теста — на 127.0.0.1,
// поэтому проверка адресов в тестах разрешает только его.

func wfOnlyTestServer(ip netip.Addr) bool {
	return ip != netip.MustParseAddr("127.0.0.1") && Local(ip)
}

func wfNew(t *testing.T, opts Options, h http.HandlerFunc) (*Fetcher, string) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	if opts.Blocked == nil {
		opts.Blocked = wfOnlyTestServer
	}
	return New(opts), srv.URL
}

func wfServe(ct, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		_, _ = io.WriteString(w, body)
	}
}

func wfFetch(t *testing.T, f *Fetcher, url string, offset int) Page {
	t.Helper()
	p, err := f.Fetch(context.Background(), url, offset)
	if err != nil {
		t.Fatalf("fetch %s: %v", url, err)
	}
	return p
}

const wfHTML = `<!doctype html><html><head><title>Go 1.30</title><style>body{color:red}</style>
<script>alert("x")</script><meta name="x" content="head text"></head>
<body><nav><a href="/doc/">Docs</a></nav>
<h1>Release   notes</h1><p>Go 1.30 adds <b>generic</b> methods.<br>Second line.</p>
<noscript>enable js</noscript><template>tmpl</template><svg><text>svg text</text></svg>
<ul><li>one</li><li><a href="https://pkg.go.dev/std">std</a></li><li><a href="#top">top</a></li><li><a href="javascript:void(0)">js</a></li></ul>
</body></html>`

// «Страница HTML»: текст без скриптов, стилей и head, ссылки абсолютными.
func TestFetchHTML(t *testing.T) {
	f, url := wfNew(t, Options{}, wfServe("text/html; charset=utf-8", wfHTML))
	p := wfFetch(t, f, url+"/doc/go1.30", 0)
	for _, want := range []string{"Go 1.30", "Release notes", "Go 1.30 adds generic methods.\nSecond line.",
		"Docs (" + url + "/doc/)", "std (https://pkg.go.dev/std)", "one"} {
		if !strings.Contains(p.Text, want) {
			t.Errorf("no %q in:\n%s", want, p.Text)
		}
	}
	for _, bad := range []string{"alert", "color:red", "head text", "enable js", "tmpl", "svg text", "#top", "javascript"} {
		if strings.Contains(p.Text, bad) {
			t.Errorf("%q in:\n%s", bad, p.Text)
		}
	}
	if p.ContentType != "text/html" || p.Total != len([]rune(p.Text)) {
		t.Errorf("type %q total %d", p.ContentType, p.Total)
	}
	out := p.Render()
	first, _, _ := strings.Cut(out, "\n")
	if first != url+"/doc/go1.30 (text/html, "+strconv.Itoa(p.Total)+" characters)" {
		t.Errorf("first line %q", first)
	}
}

// «Длинная страница»: части по offset и подсказка в хвосте.
func TestFetchParts(t *testing.T) {
	text := strings.Repeat("я", 25) // руны, не байты
	f, url := wfNew(t, Options{MaxText: 10}, wfServe("text/plain; charset=utf-8", text))
	p := wfFetch(t, f, url, 0)
	if p.Text != strings.Repeat("я", 10) || p.Total != 25 {
		t.Fatalf("part %q total %d", p.Text, p.Total)
	}
	if !strings.HasSuffix(p.Render(), "[15 more characters; call web_fetch with offset 10]") {
		t.Errorf("hint:\n%s", p.Render())
	}
	p = wfFetch(t, f, url, 20)
	if p.Text != strings.Repeat("я", 5) || strings.Contains(p.Render(), "more characters") {
		t.Errorf("last part %q:\n%s", p.Text, p.Render())
	}
	if _, err := f.Fetch(context.Background(), url, 30); err == nil || !strings.Contains(err.Error(), "offset 30") {
		t.Errorf("past end: %v", err)
	}
}

// JSON и текст — как есть; PDF — ошибка с типом; пустой ответ — отметка.
func TestFetchTypes(t *testing.T) {
	f, url := wfNew(t, Options{}, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json":
			wfServe("application/json", `{"a": <1>}`)(w, r)
		case "/feed":
			wfServe("application/atom+xml", `<feed><title>x</title></feed>`)(w, r)
		case "/pdf":
			wfServe("application/pdf", "%PDF-1.7")(w, r)
		case "/empty":
			wfServe("text/html", "")(w, r)
		case "/sniff":
			wfServe("", "plain words")(w, r)
		}
	})
	if p := wfFetch(t, f, url+"/json", 0); p.Text != `{"a": <1>}` {
		t.Errorf("json %q", p.Text)
	}
	if p := wfFetch(t, f, url+"/feed", 0); p.Text != `<feed><title>x</title></feed>` {
		t.Errorf("xml %q", p.Text)
	}
	if p := wfFetch(t, f, url+"/sniff", 0); p.Text != "plain words" || p.ContentType != "text/plain" {
		t.Errorf("sniffed %q %q", p.ContentType, p.Text)
	}
	if _, err := f.Fetch(context.Background(), url+"/pdf", 0); err == nil || !strings.Contains(err.Error(), "unsupported content type application/pdf") {
		t.Errorf("pdf: %v", err)
	}
	p := wfFetch(t, f, url+"/empty", 0)
	if p.Render() != url+"/empty: the page is empty" {
		t.Errorf("empty %q", p.Render())
	}
}

// Картинка — Image с данными.
func TestFetchImage(t *testing.T) {
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	f, url := wfNew(t, Options{}, wfServe("image/png", buf.String()))
	p := wfFetch(t, f, url+"/a.png", 0)
	if p.Image == nil || p.Image.MediaType != "image/png" || !bytes.Equal(p.Image.Data, buf.Bytes()) {
		t.Fatalf("image %+v", p.Image)
	}
}

// «Страница не найдена»: ошибка с кодом и началом текста.
func TestFetchNotFound(t *testing.T) {
	f, url := wfNew(t, Options{}, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "no such page")
	})
	_, err := f.Fetch(context.Background(), url+"/x", 0)
	if err == nil || !strings.Contains(err.Error(), "404") || !strings.Contains(err.Error(), "no such page") {
		t.Fatalf("error %v", err)
	}
}

// «Пределы»: объём больше 5 МБ, шесть перенаправлений.
func TestFetchLimits(t *testing.T) {
	big := strings.Repeat("a", 5<<20+1)
	f, url := wfNew(t, Options{}, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/big":
			wfServe("text/plain", big)(w, r)
		case strings.HasPrefix(r.URL.Path, "/r/"):
			n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/r/"))
			if n == 0 {
				wfServe("text/plain", "arrived")(w, r)
				return
			}
			http.Redirect(w, r, "/r/"+strconv.Itoa(n-1), http.StatusFound)
		}
	})
	if _, err := f.Fetch(context.Background(), url+"/big", 0); err == nil || !strings.Contains(err.Error(), "larger than 5 MB") {
		t.Errorf("big: %v", err)
	}
	if p := wfFetch(t, f, url+"/r/5", 0); p.Text != "arrived" || p.URL != url+"/r/0" {
		t.Errorf("5 redirects: %q %q", p.URL, p.Text)
	}
	if _, err := f.Fetch(context.Background(), url+"/r/6", 0); err == nil || !strings.Contains(err.Error(), "more than 5 redirects") {
		t.Errorf("6 redirects: %v", err)
	}
}

// Короткий срок нужен только для проверки таймаута.
func TestFetchTimeout(t *testing.T) {
	f, url := wfNew(t, Options{Timeout: 300 * time.Millisecond}, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})
	if _, err := f.Fetch(context.Background(), url+"/slow", 0); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("slow: %v", err)
	}
}

// «Страница не в UTF-8»: кодировка из заголовка и из <meta>.
func TestFetchCharset(t *testing.T) {
	cp1251 := "\xcf\xf0\xe8\xe2\xe5\xf2" // «Привет» в windows-1251
	f, url := wfNew(t, Options{}, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/header":
			wfServe("text/plain; charset=windows-1251", cp1251)(w, r)
		case "/meta":
			wfServe("text/html", `<html><head><meta charset="windows-1251"></head><body><p>`+cp1251+`</p></body></html>`)(w, r)
		}
	})
	for _, path := range []string{"/header", "/meta"} {
		if p := wfFetch(t, f, url+path, 0); !strings.Contains(p.Text, "Привет") {
			t.Errorf("%s: %q", path, p.Text)
		}
	}
}

// Проверка адресов: машина и локальная сеть — запрет, публичный адрес — да.
func TestLocal(t *testing.T) {
	for _, a := range []string{"127.0.0.1", "::1", "10.0.0.1", "172.16.0.1", "192.168.1.5", "169.254.1.1", "100.64.0.1",
		"0.0.0.0", "0.1.2.3", "::", "::ffff:127.0.0.1", "::ffff:10.0.0.1", "fd00::1", "fe80::1", "224.0.0.1", "ff02::1",
		"::ffff:100.64.0.1", "::ffff:0.1.2.3", "64:ff9b::7f00:1", "64:ff9b::a00:1", "64:ff9b:1:808:8:800::", "2002:7f00:1::1", "2002:c0a8:105::1", "64:ff9b::7f00:1%en0", "2002:7f00:1::1%en0"} {
		if !Local(netip.MustParseAddr(a)) {
			t.Errorf("%s must be local", a)
		}
	}
	for _, a := range []string{"8.8.8.8", "142.250.74.14", "2a00:1450:4001::200e", "100.128.0.1", "64:ff9b::808:808", "2002:808:808::1"} {
		if Local(netip.MustParseAddr(a)) {
			t.Errorf("%s must be public", a)
		}
	}
}

// «Адрес машины»: без подмены проверки сервер теста недоступен; перенаправление
// на запрещённый адрес не соединяется.
func TestFetchLocalRefused(t *testing.T) {
	hit := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hit <- struct{}{} }))
	t.Cleanup(srv.Close)
	_, err := New(Options{}).Fetch(context.Background(), srv.URL, 0)
	if err == nil || !strings.Contains(err.Error(), "address 127.0.0.1 is on this machine or the local network") {
		t.Fatalf("error %v", err)
	}
	select {
	case <-hit:
		t.Fatal("request reached the local server")
	default:
	}

	port := srv.Listener.Addr().(interface{ AddrPort() netip.AddrPort }).AddrPort().Port()
	f, url := wfNew(t, Options{}, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://[::1]:"+strconv.Itoa(int(port))+"/", http.StatusFound)
	})
	if _, err := f.Fetch(context.Background(), url, 0); err == nil || !strings.Contains(err.Error(), "address ::1 is on this machine or the local network") {
		t.Fatalf("redirect: %v", err)
	}
}

// Адрес не http/https — ошибка до соединения.
func TestFetchBadURL(t *testing.T) {
	for _, u := range []string{"file:///etc/passwd", "ftp://example.com/x", "example.com", "http://"} {
		if _, err := New(Options{}).Fetch(context.Background(), u, 0); err == nil || !strings.Contains(err.Error(), "http or https") {
			t.Errorf("%s: %v", u, err)
		}
	}
}
