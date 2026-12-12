package app

import (
	"context"
	"fmt"
	"time"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
	"github.com/d2lang/d2/d2layouts/d2elklayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2themes/d2themescatalog"
)

// d2Timeout — срок отрисовки одной схемы D2: огромная схема не держит окно.
const d2Timeout = 20 * time.Second

// DiagramAPI — диаграммы, которые рисует Go (привязка Wails): D2 (design §10).
type DiagramAPI struct{}

// D2 — SVG схемы D2 из блока Markdown; dark — тёмная тема окна.
func (*DiagramAPI) D2(ctx context.Context, source string, dark bool) (string, error) {
	return RenderD2(ctx, source, dark)
}

// RenderD2 рисует схему D2 в SVG без обращений наружу: импорты выключены
// (FS не задан), картинки по адресу не скачиваются — их адрес остаётся в SVG,
// а окно его вычищает.
func RenderD2(ctx context.Context, source string, dark bool) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, d2Timeout)
	defer cancel()
	theme := d2themescatalog.NeutralDefault.ID
	if dark {
		theme = d2themescatalog.DarkMauve.ID
	}
	diagram, _, err := d2lib.Compile(ctx, source, &d2lib.CompileOptions{
		LayoutResolver: func(engine string) (d2graph.LayoutGraph, error) {
			switch engine {
			case "", "dagre":
				return d2dagrelayout.DefaultLayout, nil
			case "elk":
				return d2elklayout.DefaultLayout, nil
			}
			return nil, fmt.Errorf("layout %q is not available", engine)
		},
		ThemeID: &theme,
	})
	if err != nil {
		return "", fmt.Errorf("render d2: %w", err)
	}
	pad := int64(d2svg.DEFAULT_PADDING)
	out, err := d2svg.RenderContext(ctx, diagram, &d2svg.RenderOpts{Pad: &pad, ThemeID: &theme})
	if err != nil {
		return "", fmt.Errorf("render d2: %w", err)
	}
	return string(out), nil
}
