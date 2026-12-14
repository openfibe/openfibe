package webfetch

import (
	"fmt"
	"io"
	"net/url"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// HTML в читаемый текст (design §7): без скриптов, стилей и head кроме title,
// блочные элементы с новой строки, ссылки с абсолютным адресом.

// skipped — элементы, текст которых модели не нужен.
var skipped = map[atom.Atom]bool{
	atom.Script: true, atom.Style: true, atom.Noscript: true, atom.Template: true,
	atom.Svg: true, atom.Head: true, atom.Iframe: true, atom.Object: true, atom.Canvas: true,
}

// blocks — элементы, которые начинают строку.
var blocks = map[atom.Atom]bool{
	atom.Address: true, atom.Article: true, atom.Aside: true, atom.Blockquote: true, atom.Br: true,
	atom.Dd: true, atom.Details: true, atom.Div: true, atom.Dl: true, atom.Dt: true, atom.Fieldset: true,
	atom.Figcaption: true, atom.Figure: true, atom.Footer: true, atom.Form: true, atom.H1: true,
	atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true, atom.Header: true,
	atom.Hr: true, atom.Li: true, atom.Main: true, atom.Nav: true, atom.Ol: true, atom.P: true,
	atom.Pre: true, atom.Section: true, atom.Summary: true, atom.Table: true, atom.Tr: true,
	atom.Ul: true, atom.Caption: true, atom.Body: true,
}

type textWriter struct {
	base  *url.URL
	out   strings.Builder
	space bool // пробел отложен до следующего слова
	pre   int  // глубина <pre>
}

func htmlText(r io.Reader, base *url.URL) (string, error) {
	doc, err := html.Parse(r)
	if err != nil {
		return "", fmt.Errorf("parse HTML: %w", err)
	}
	w := &textWriter{base: base}
	if title := findTitle(doc); title != "" {
		w.text(title)
		w.out.WriteString("\n\n")
	}
	w.walk(doc)
	return tidy(w.out.String()), nil
}

func findTitle(n *html.Node) string {
	if n.Type == html.ElementNode && n.DataAtom == atom.Title {
		return strings.Join(strings.Fields(nodeText(n)), " ")
	}
	if n.Type == html.ElementNode && n.DataAtom == atom.Body {
		return ""
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if t := findTitle(c); t != "" {
			return t
		}
	}
	return ""
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	var rec func(*html.Node)
	rec = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			rec(c)
		}
	}
	rec(n)
	return b.String()
}

func (w *textWriter) walk(n *html.Node) {
	switch n.Type {
	case html.TextNode:
		w.text(n.Data)
		return
	case html.ElementNode:
		if skipped[n.DataAtom] {
			return
		}
	}
	block := n.Type == html.ElementNode && blocks[n.DataAtom]
	if block {
		w.newline()
		if n.DataAtom == atom.Li {
			w.out.WriteString("- ")
		}
	}
	if n.DataAtom == atom.Pre {
		w.pre++
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		w.walk(c)
	}
	if n.DataAtom == atom.Pre {
		w.pre--
	}
	if n.Type == html.ElementNode && n.DataAtom == atom.A {
		w.link(n)
	}
	if block {
		w.newline()
	}
}

// link дописывает абсолютный адрес ссылки, если он ведёт на другую страницу по http/https.
func (w *textWriter) link(n *html.Node) {
	var href string
	for _, a := range n.Attr {
		if a.Key == "href" {
			href = strings.TrimSpace(a.Val)
		}
	}
	if href == "" || strings.HasPrefix(href, "#") {
		return
	}
	ref, err := url.Parse(href)
	if err != nil {
		return
	}
	abs := ref
	if w.base != nil {
		abs = w.base.ResolveReference(ref)
	}
	if abs.Scheme != "http" && abs.Scheme != "https" {
		return
	}
	s := abs.String()
	if strings.TrimSpace(nodeText(n)) == s {
		return
	}
	w.text(" (" + s + ")")
}

func (w *textWriter) text(s string) {
	if w.pre > 0 {
		w.out.WriteString(s)
		return
	}
	for i, word := range strings.Fields(s) {
		if (i > 0 || w.space || startsWithSpace(s)) && w.out.Len() > 0 && !w.atLineStart() {
			w.out.WriteByte(' ')
		}
		w.out.WriteString(word)
		w.space = false
	}
	if strings.TrimSpace(s) == "" && s != "" {
		w.space = true
	} else if endsWithSpace(s) {
		w.space = true
	}
}

func (w *textWriter) atLineStart() bool {
	s := w.out.String()
	return s == "" || strings.HasSuffix(s, "\n") || strings.HasSuffix(s, "- ") && lastLine(s) == "- "
}

func (w *textWriter) newline() {
	w.space = false
	if !strings.HasSuffix(w.out.String(), "\n") && w.out.Len() > 0 {
		w.out.WriteByte('\n')
	}
}

func lastLine(s string) string {
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}

func startsWithSpace(s string) bool { return s != "" && strings.ContainsRune(" \t\n\r\f", rune(s[0])) }
func endsWithSpace(s string) bool {
	return s != "" && strings.ContainsRune(" \t\n\r\f", rune(s[len(s)-1]))
}

// tidy снимает пробелы по краям строк и оставляет не больше одной пустой строки подряд.
func tidy(s string) string {
	var out []string
	blank := 0
	for line := range strings.SplitSeq(s, "\n") {
		line = strings.TrimRight(line, " \t")
		if strings.TrimSpace(line) == "" {
			blank++
			if blank > 1 || len(out) == 0 {
				continue
			}
			out = append(out, "")
			continue
		}
		blank = 0
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}
