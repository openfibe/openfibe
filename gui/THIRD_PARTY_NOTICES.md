# Third-party notices: OpenFibe desktop app

The desktop app (`fibe-gui`) is built from the OpenFibe sources (Apache-2.0, see
[LICENSE](../LICENSE) and [NOTICE](../NOTICE)) and includes the third-party components
listed below: the Go modules linked into the app on macOS and Linux and the npm packages
of its window. Their license texts and notices are reproduced verbatim in
`third_party/licenses/` next to this file.

Anyone who distributes the app must ship this file and that directory with it.
Components under MPL-2.0 and EPL-2.0 are used unmodified; their source code is
available from their authors at the versions listed.

## Go modules

| Component | Version | License | Files |
|---|---|---|---|
| Go standard library and runtime | toolchain used for the build | BSD-3-Clause | [LICENSE, PATENTS](third_party/licenses/go/go/) |
| `github.com/alecthomas/chroma/v2` | v2.27.0 | MIT | [COPYING](third_party/licenses/go/github.com/alecthomas/chroma/v2/) |
| `github.com/d2lang/brotli` | v0.2.0 | MIT | [LICENSE](third_party/licenses/go/github.com/d2lang/brotli/) |
| `github.com/d2lang/d2` | v0.11.0 | MPL-2.0 | [LICENSE.txt](third_party/licenses/go/github.com/d2lang/d2/) |
| `github.com/d2lang/dagro` | v0.4.1 | MIT | [LICENSE, NOTICE](third_party/licenses/go/github.com/d2lang/dagro/) |
| `github.com/d2lang/elk-go` | v0.3.2 | EPL-2.0 | [LICENSE, LICENSE.apache-2.0, LICENSE.v8-bsd, NOTICE.eclipse-elk.md, NOTICE.md](third_party/licenses/go/github.com/d2lang/elk-go/) |
| `github.com/d2lang/mathjax-go` | v0.1.2 | Apache-2.0 | [LICENSE, NOTICE](third_party/licenses/go/github.com/d2lang/mathjax-go/) |
| `github.com/d2lang/rough-go` | v0.2.0 | MIT | [LICENSE, NOTICE](third_party/licenses/go/github.com/d2lang/rough-go/) |
| `github.com/d2lang/util-go` | v0.2.0 | ISC | [LICENSE](third_party/licenses/go/github.com/d2lang/util-go/) |
| `github.com/dlclark/regexp2/v2` | v2.13.2 | MIT | [LICENSE](third_party/licenses/go/github.com/dlclark/regexp2/v2/) |
| `github.com/dustin/go-humanize` | v1.1.0 | MIT | [LICENSE](third_party/licenses/go/github.com/dustin/go-humanize/) |
| `github.com/go-text/typesetting` | v0.3.4 | Unlicense OR BSD-3-Clause | [LICENSE](third_party/licenses/go/github.com/go-text/typesetting/) |
| `github.com/godbus/dbus/v5` | v5.2.2 | BSD-2-Clause | [LICENSE](third_party/licenses/go/github.com/godbus/dbus/v5/) |
| `github.com/google/uuid` | v1.6.0 | BSD-3-Clause | [LICENSE](third_party/licenses/go/github.com/google/uuid/) |
| `github.com/lucasb-eyer/go-colorful` | v1.4.1 | MIT | [LICENSE](third_party/licenses/go/github.com/lucasb-eyer/go-colorful/) |
| `github.com/mattn/go-isatty` | v0.0.24 | MIT | [LICENSE](third_party/licenses/go/github.com/mattn/go-isatty/) |
| `github.com/mazznoer/csscolorparser` | v0.2.0 | MIT | [LICENSE](third_party/licenses/go/github.com/mazznoer/csscolorparser/) |
| `github.com/ncruces/go-strftime` | v1.1.0 | MIT | [LICENSE](third_party/licenses/go/github.com/ncruces/go-strftime/) |
| `github.com/pelletier/go-toml/v2` | v2.2.4 | MIT | [LICENSE](third_party/licenses/go/github.com/pelletier/go-toml/v2/) |
| `github.com/remyoudompheng/bigfft` | v0.0.0-20230129092748-24d4a6f8daec | BSD-3-Clause | [LICENSE](third_party/licenses/go/github.com/remyoudompheng/bigfft/) |
| `github.com/rivo/uniseg` | v0.4.7 | MIT | [LICENSE.txt](third_party/licenses/go/github.com/rivo/uniseg/) |
| `github.com/wailsapp/wails/v3` | v3.1.0 | MIT | [LICENSE](third_party/licenses/go/github.com/wailsapp/wails/v3/) |
| `github.com/yuin/goldmark/v2` | v2.1.17 | MIT | [LICENSE](third_party/licenses/go/github.com/yuin/goldmark/v2/) |
| `golang.org/x/exp` | v0.0.0-20261120182113-8801fbdfac81 | BSD-3-Clause | [LICENSE, PATENTS](third_party/licenses/go/golang.org/x/exp/) |
| `golang.org/x/image` | v0.48.0 | BSD-3-Clause | [LICENSE, PATENTS](third_party/licenses/go/golang.org/x/image/) |
| `golang.org/x/net` | v0.65.0 | BSD-3-Clause | [LICENSE, PATENTS](third_party/licenses/go/golang.org/x/net/) |
| `golang.org/x/sys` | v0.51.0 | BSD-3-Clause | [LICENSE, PATENTS](third_party/licenses/go/golang.org/x/sys/) |
| `golang.org/x/term` | v0.49.0 | BSD-3-Clause | [LICENSE, PATENTS](third_party/licenses/go/golang.org/x/term/) |
| `golang.org/x/text` | v0.45.0 | BSD-3-Clause | [LICENSE, PATENTS](third_party/licenses/go/golang.org/x/text/) |
| `golang.org/x/xerrors` | v0.0.0-20240903120638-7835f813f4da | BSD-3-Clause | [LICENSE, PATENTS](third_party/licenses/go/golang.org/x/xerrors/) |
| `gopkg.in/yaml.v3` | v3.0.1 | Apache-2.0 AND MIT | [LICENSE, NOTICE](third_party/licenses/go/gopkg.in/yaml.v3/) |
| `modernc.org/libc` | v1.80.1 | BSD-3-Clause | [AUTHORS, LICENSE, LICENSE-3RD-PARTY.md](third_party/licenses/go/modernc.org/libc/) |
| `modernc.org/mathutil` | v1.7.1 | BSD-3-Clause | [AUTHORS, LICENSE](third_party/licenses/go/modernc.org/mathutil/) |
| `modernc.org/memory` | v1.12.1 | BSD-3-Clause | [AUTHORS, LICENSE, LICENSE-GO, LICENSE-LOGO, LICENSE-MMAP-GO](third_party/licenses/go/modernc.org/memory/) |
| `modernc.org/sqlite` | v1.62.0 | BSD-3-Clause | [AUTHORS, LICENSE, LICENSE-3RD-PARTY.md, LICENSE-SQLITE, LICENSE-SQLITE_VEC](third_party/licenses/go/modernc.org/sqlite/) |

## npm packages

| Package | Version | License | Files |
|---|---|---|---|
| `@antfu/install-pkg` | 2.1.0 | MIT | [LICENSE](third_party/licenses/npm/@antfu/install-pkg@2.1.0/) |
| `@braintree/sanitize-url` | 7.1.2 | MIT | [LICENSE](third_party/licenses/npm/@braintree/sanitize-url@7.1.2/) |
| `@chevrotain/cst-dts-gen` | 13.2.0 | Apache-2.0 | [LICENSE.txt](third_party/licenses/npm/@chevrotain/cst-dts-gen@13.2.0/) |
| `@chevrotain/gast` | 13.2.0 | Apache-2.0 | [LICENSE.txt](third_party/licenses/npm/@chevrotain/gast@13.2.0/) |
| `@chevrotain/regexp-to-ast` | 13.2.0 | Apache-2.0 | [LICENSE.txt](third_party/licenses/npm/@chevrotain/regexp-to-ast@13.2.0/) |
| `@chevrotain/types` | 13.2.0 | Apache-2.0 | [LICENSE.txt](third_party/licenses/npm/@chevrotain/types@13.2.0/) |
| `@chevrotain/utils` | 13.2.0 | Apache-2.0 | [LICENSE.txt](third_party/licenses/npm/@chevrotain/utils@13.2.0/) |
| `@iconify/types` | 2.0.0 | MIT | [license.txt](third_party/licenses/npm/@iconify/types@2.0.0/) |
| `@iconify/utils` | 3.1.8 | MIT | [license.txt](third_party/licenses/npm/@iconify/utils@3.1.8/) |
| `@mermaid-js/parser` | 2.0.1 | MIT | [LICENSE](third_party/licenses/npm/@mermaid-js/parser@2.0.1/) |
| `@plantuml/core` | 1.2026.10 | MIT | [LICENSE](third_party/licenses/npm/@plantuml/core@1.2026.10/) |
| `@shikijs/core` | 4.6.1 | MIT | [LICENSE](third_party/licenses/npm/@shikijs/core@4.6.1/) |
| `@shikijs/engine-javascript` | 4.6.1 | MIT | [LICENSE](third_party/licenses/npm/@shikijs/engine-javascript@4.6.1/) |
| `@shikijs/engine-oniguruma` | 4.6.1 | MIT | [LICENSE](third_party/licenses/npm/@shikijs/engine-oniguruma@4.6.1/) |
| `@shikijs/langs` | 4.6.1 | MIT | [LICENSE](third_party/licenses/npm/@shikijs/langs@4.6.1/) |
| `@shikijs/primitive` | 4.6.1 | MIT | [LICENSE](third_party/licenses/npm/@shikijs/primitive@4.6.1/) |
| `@shikijs/themes` | 4.6.1 | MIT | [LICENSE](third_party/licenses/npm/@shikijs/themes@4.6.1/) |
| `@shikijs/types` | 4.6.1 | MIT | [LICENSE](third_party/licenses/npm/@shikijs/types@4.6.1/) |
| `@shikijs/vscode-textmate` | 10.1.0 | MIT | [LICENSE.md](third_party/licenses/npm/@shikijs/vscode-textmate@10.1.0/) |
| `@types/d3` | 7.4.3 | MIT | [LICENSE](third_party/licenses/npm/@types/d3@7.4.3/) |
| `@types/d3-array` | 3.2.2 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-array@3.2.2/) |
| `@types/d3-axis` | 3.0.6 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-axis@3.0.6/) |
| `@types/d3-brush` | 3.0.6 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-brush@3.0.6/) |
| `@types/d3-chord` | 3.0.6 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-chord@3.0.6/) |
| `@types/d3-color` | 3.1.3 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-color@3.1.3/) |
| `@types/d3-contour` | 3.0.6 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-contour@3.0.6/) |
| `@types/d3-delaunay` | 6.0.4 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-delaunay@6.0.4/) |
| `@types/d3-dispatch` | 3.0.7 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-dispatch@3.0.7/) |
| `@types/d3-drag` | 3.0.7 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-drag@3.0.7/) |
| `@types/d3-dsv` | 3.0.7 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-dsv@3.0.7/) |
| `@types/d3-ease` | 3.0.2 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-ease@3.0.2/) |
| `@types/d3-fetch` | 3.0.7 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-fetch@3.0.7/) |
| `@types/d3-force` | 3.0.10 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-force@3.0.10/) |
| `@types/d3-format` | 3.0.4 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-format@3.0.4/) |
| `@types/d3-geo` | 3.1.1 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-geo@3.1.1/) |
| `@types/d3-hierarchy` | 3.1.7 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-hierarchy@3.1.7/) |
| `@types/d3-interpolate` | 3.0.4 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-interpolate@3.0.4/) |
| `@types/d3-path` | 3.1.1 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-path@3.1.1/) |
| `@types/d3-polygon` | 3.0.2 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-polygon@3.0.2/) |
| `@types/d3-quadtree` | 3.0.6 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-quadtree@3.0.6/) |
| `@types/d3-random` | 3.0.4 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-random@3.0.4/) |
| `@types/d3-scale` | 4.0.9 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-scale@4.0.9/) |
| `@types/d3-scale-chromatic` | 3.1.0 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-scale-chromatic@3.1.0/) |
| `@types/d3-selection` | 3.0.14 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-selection@3.0.14/) |
| `@types/d3-shape` | 3.2.0 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-shape@3.2.0/) |
| `@types/d3-time` | 3.0.4 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-time@3.0.4/) |
| `@types/d3-time-format` | 4.0.3 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-time-format@4.0.3/) |
| `@types/d3-timer` | 3.0.2 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-timer@3.0.2/) |
| `@types/d3-transition` | 3.0.9 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-transition@3.0.9/) |
| `@types/d3-zoom` | 3.0.9 | MIT | [LICENSE](third_party/licenses/npm/@types/d3-zoom@3.0.9/) |
| `@types/geojson` | 7946.0.16 | MIT | [LICENSE](third_party/licenses/npm/@types/geojson@7946.0.16/) |
| `@types/hast` | 3.0.5 | MIT | [LICENSE](third_party/licenses/npm/@types/hast@3.0.5/) |
| `@types/mdast` | 4.0.4 | MIT | [LICENSE](third_party/licenses/npm/@types/mdast@4.0.4/) |
| `@types/trusted-types` | 2.0.7 | MIT | [LICENSE](third_party/licenses/npm/@types/trusted-types@2.0.7/) |
| `@types/unist` | 3.0.3 | MIT | [LICENSE](third_party/licenses/npm/@types/unist@3.0.3/) |
| `@ungap/structured-clone` | 1.4.0 | ISC | [LICENSE](third_party/licenses/npm/@ungap/structured-clone@1.4.0/) |
| `@upsetjs/venn.js` | 2.0.0 | MIT | [LICENSE](third_party/licenses/npm/@upsetjs/venn.js@2.0.0/) |
| `@wailsio/runtime` | 3.1.0 | MIT | same project as [`github.com/wailsapp/wails/v3`](third_party/licenses/go/github.com/wailsapp/wails/v3/) |
| `argparse` | 3.0.4 | PSF-2.0 | [LICENSE](third_party/licenses/npm/argparse@3.0.4/) |
| `ccount` | 2.0.1 | MIT | [license](third_party/licenses/npm/ccount@2.0.1/) |
| `character-entities-html4` | 2.1.0 | MIT | [license](third_party/licenses/npm/character-entities-html4@2.1.0/) |
| `character-entities-legacy` | 3.0.0 | MIT | [license](third_party/licenses/npm/character-entities-legacy@3.0.0/) |
| `chevrotain` | 13.2.0 | Apache-2.0 | [LICENSE.txt](third_party/licenses/npm/chevrotain@13.2.0/) |
| `comma-separated-tokens` | 2.0.3 | MIT | [license](third_party/licenses/npm/comma-separated-tokens@2.0.3/) |
| `commander` | 15.1.0 | MIT | [LICENSE](third_party/licenses/npm/commander@15.1.0/) |
| `commander` | 7.2.0 | MIT | [LICENSE](third_party/licenses/npm/commander@7.2.0/) |
| `cose-base` | 1.0.3 | MIT | [LICENSE](third_party/licenses/npm/cose-base@1.0.3/) |
| `cose-base` | 2.2.0 | MIT | [LICENSE](third_party/licenses/npm/cose-base@2.2.0/) |
| `cytoscape` | 3.35.1 | MIT | [LICENSE, license-update.mjs](third_party/licenses/npm/cytoscape@3.35.1/) |
| `cytoscape-cose-bilkent` | 4.1.0 | MIT | [LICENSE](third_party/licenses/npm/cytoscape-cose-bilkent@4.1.0/) |
| `cytoscape-fcose` | 2.2.0 | MIT | [LICENSE](third_party/licenses/npm/cytoscape-fcose@2.2.0/) |
| `d3` | 7.9.2 | ISC | [LICENSE](third_party/licenses/npm/d3@7.9.2/) |
| `d3-array` | 2.12.1 | BSD-3-Clause | [LICENSE](third_party/licenses/npm/d3-array@2.12.1/) |
| `d3-array` | 3.2.5 | ISC | [LICENSE](third_party/licenses/npm/d3-array@3.2.5/) |
| `d3-axis` | 3.0.1 | ISC | [LICENSE](third_party/licenses/npm/d3-axis@3.0.1/) |
| `d3-brush` | 3.0.1 | ISC | [LICENSE](third_party/licenses/npm/d3-brush@3.0.1/) |
| `d3-chord` | 3.0.2 | ISC | [LICENSE](third_party/licenses/npm/d3-chord@3.0.2/) |
| `d3-color` | 3.1.1 | ISC | [LICENSE](third_party/licenses/npm/d3-color@3.1.1/) |
| `d3-contour` | 4.0.3 | ISC | [LICENSE](third_party/licenses/npm/d3-contour@4.0.3/) |
| `d3-delaunay` | 6.0.6 | ISC | [LICENSE](third_party/licenses/npm/d3-delaunay@6.0.6/) |
| `d3-dispatch` | 3.0.2 | ISC | [LICENSE](third_party/licenses/npm/d3-dispatch@3.0.2/) |
| `d3-drag` | 3.0.1 | ISC | [LICENSE](third_party/licenses/npm/d3-drag@3.0.1/) |
| `d3-dsv` | 3.0.2 | ISC | [LICENSE](third_party/licenses/npm/d3-dsv@3.0.2/) |
| `d3-ease` | 3.0.2 | BSD-3-Clause | [LICENSE](third_party/licenses/npm/d3-ease@3.0.2/) |
| `d3-fetch` | 3.0.2 | ISC | [LICENSE](third_party/licenses/npm/d3-fetch@3.0.2/) |
| `d3-force` | 3.0.1 | ISC | [LICENSE](third_party/licenses/npm/d3-force@3.0.1/) |
| `d3-format` | 3.1.3 | ISC | [LICENSE](third_party/licenses/npm/d3-format@3.1.3/) |
| `d3-geo` | 3.1.2 | ISC | [LICENSE](third_party/licenses/npm/d3-geo@3.1.2/) |
| `d3-hierarchy` | 3.1.3 | ISC | [LICENSE](third_party/licenses/npm/d3-hierarchy@3.1.3/) |
| `d3-interpolate` | 3.0.2 | ISC | [LICENSE](third_party/licenses/npm/d3-interpolate@3.0.2/) |
| `d3-path` | 1.0.9 | BSD-3-Clause | [LICENSE](third_party/licenses/npm/d3-path@1.0.9/) |
| `d3-path` | 3.1.1 | ISC | [LICENSE](third_party/licenses/npm/d3-path@3.1.1/) |
| `d3-polygon` | 3.0.2 | ISC | [LICENSE](third_party/licenses/npm/d3-polygon@3.0.2/) |
| `d3-quadtree` | 3.0.2 | ISC | [LICENSE](third_party/licenses/npm/d3-quadtree@3.0.2/) |
| `d3-random` | 3.0.2 | ISC | [LICENSE](third_party/licenses/npm/d3-random@3.0.2/) |
| `d3-sankey` | 0.12.3 | BSD-3-Clause | [LICENSE](third_party/licenses/npm/d3-sankey@0.12.3/) |
| `d3-scale` | 4.0.3 | ISC | [LICENSE](third_party/licenses/npm/d3-scale@4.0.3/) |
| `d3-scale-chromatic` | 3.1.1 | ISC | [LICENSE](third_party/licenses/npm/d3-scale-chromatic@3.1.1/) |
| `d3-selection` | 3.0.1 | ISC | [LICENSE](third_party/licenses/npm/d3-selection@3.0.1/) |
| `d3-shape` | 1.3.7 | BSD-3-Clause | [LICENSE](third_party/licenses/npm/d3-shape@1.3.7/) |
| `d3-shape` | 3.2.1 | ISC | [LICENSE](third_party/licenses/npm/d3-shape@3.2.1/) |
| `d3-time` | 3.1.1 | ISC | [LICENSE](third_party/licenses/npm/d3-time@3.1.1/) |
| `d3-time-format` | 4.1.1 | ISC | [LICENSE](third_party/licenses/npm/d3-time-format@4.1.1/) |
| `d3-timer` | 3.0.2 | ISC | [LICENSE](third_party/licenses/npm/d3-timer@3.0.2/) |
| `d3-transition` | 3.0.2 | ISC | [LICENSE](third_party/licenses/npm/d3-transition@3.0.2/) |
| `d3-zoom` | 3.0.1 | ISC | [LICENSE](third_party/licenses/npm/d3-zoom@3.0.1/) |
| `dagre-d3-es` | 7.0.14 | MIT | [LICENSE.md](third_party/licenses/npm/dagre-d3-es@7.0.14/) |
| `dayjs` | 1.11.23 | MIT | [LICENSE](third_party/licenses/npm/dayjs@1.11.23/) |
| `delaunator` | 5.1.0 | ISC | [LICENSE](third_party/licenses/npm/delaunator@5.1.0/) |
| `dequal` | 2.0.3 | MIT | [license](third_party/licenses/npm/dequal@2.0.3/) |
| `devlop` | 1.1.0 | MIT | [license](third_party/licenses/npm/devlop@1.1.0/) |
| `dompurify` | 3.5.1 | (MPL-2.0 OR Apache-2.0) | [LICENSE, LICENSE-MPL](third_party/licenses/npm/dompurify@3.5.1/) |
| `elkjs` | 0.12.2 | EPL-2.0 OR GPL-3.0-or-later | [LICENSE.md](third_party/licenses/npm/elkjs@0.12.2/) |
| `entities` | 8.1.0 | BSD-2-Clause | [LICENSE](third_party/licenses/npm/entities@8.1.0/) |
| `es-toolkit` | 1.54.0 | MIT | [LICENSE, NOTICE](third_party/licenses/npm/es-toolkit@1.54.0/) |
| `hachure-fill` | 0.5.2 | MIT | [LICENSE](third_party/licenses/npm/hachure-fill@0.5.2/) |
| `hast-util-to-html` | 9.0.7 | MIT | [license](third_party/licenses/npm/hast-util-to-html@9.0.7/) |
| `hast-util-whitespace` | 3.0.0 | MIT | [license](third_party/licenses/npm/hast-util-whitespace@3.0.0/) |
| `html-void-elements` | 3.0.0 | MIT | [license](third_party/licenses/npm/html-void-elements@3.0.0/) |
| `iconv-lite` | 0.6.3 | MIT | [LICENSE](third_party/licenses/npm/iconv-lite@0.6.3/) |
| `import-meta-resolve` | 4.2.0 | MIT | [license](third_party/licenses/npm/import-meta-resolve@4.2.0/) |
| `internmap` | 1.0.1 | ISC | [LICENSE](third_party/licenses/npm/internmap@1.0.1/) |
| `internmap` | 2.0.3 | ISC | [LICENSE](third_party/licenses/npm/internmap@2.0.3/) |
| `katex` | 0.18.10 | MIT | [LICENSE](third_party/licenses/npm/katex@0.18.10/) |
| `khroma` | 2.1.0 | MIT | [license](third_party/licenses/npm/khroma@2.1.0/) |
| `layout-base` | 1.0.2 | MIT | [LICENSE](third_party/licenses/npm/layout-base@1.0.2/) |
| `layout-base` | 2.0.1 | MIT | [LICENSE](third_party/licenses/npm/layout-base@2.0.1/) |
| `linkify-it` | 6.1.0 | MIT | [LICENSE](third_party/licenses/npm/linkify-it@6.1.0/) |
| `lodash-es` | 4.18.1 | MIT | [LICENSE](third_party/licenses/npm/lodash-es@4.18.1/) |
| `markdown-it` | 15.0.3 | MIT | [LICENSE](third_party/licenses/npm/markdown-it@15.0.3/) |
| `marked` | 16.4.2 | MIT | [LICENSE.md](third_party/licenses/npm/marked@16.4.2/) |
| `mdast-util-to-hast` | 13.2.2 | MIT | [license](third_party/licenses/npm/mdast-util-to-hast@13.2.2/) |
| `mdurl` | 2.1.0 | MIT | [LICENSE](third_party/licenses/npm/mdurl@2.1.0/) |
| `mermaid` | 12.4.1 | MIT | [LICENSE](third_party/licenses/npm/mermaid@12.4.1/) |
| `micromark-util-character` | 2.1.1 | MIT | [license](third_party/licenses/npm/micromark-util-character@2.1.1/) |
| `micromark-util-encode` | 2.0.1 | MIT | [license](third_party/licenses/npm/micromark-util-encode@2.0.1/) |
| `micromark-util-sanitize-uri` | 2.0.1 | MIT | [license](third_party/licenses/npm/micromark-util-sanitize-uri@2.0.1/) |
| `micromark-util-symbol` | 2.0.1 | MIT | [license](third_party/licenses/npm/micromark-util-symbol@2.0.1/) |
| `micromark-util-types` | 2.0.3 | MIT | [license](third_party/licenses/npm/micromark-util-types@2.0.3/) |
| `oniguruma-parser` | 0.12.2 | MIT | [LICENSE](third_party/licenses/npm/oniguruma-parser@0.12.2/) |
| `oniguruma-to-es` | 4.3.6 | MIT | [LICENSE](third_party/licenses/npm/oniguruma-to-es@4.3.6/) |
| `package-manager-detector` | 1.10.0 | MIT | [LICENSE](third_party/licenses/npm/package-manager-detector@1.10.0/) |
| `path-data-parser` | 0.1.0 | MIT | [LICENSE](third_party/licenses/npm/path-data-parser@0.1.0/) |
| `points-on-curve` | 0.2.0 | MIT | [LICENSE](third_party/licenses/npm/points-on-curve@0.2.0/) |
| `points-on-path` | 0.2.1 | MIT | [LICENSE](third_party/licenses/npm/points-on-path@0.2.1/) |
| `property-information` | 7.2.0 | MIT | [license](third_party/licenses/npm/property-information@7.2.0/) |
| `punycode.js` | 2.3.1 | MIT | [LICENSE-MIT.txt](third_party/licenses/npm/punycode.js@2.3.1/) |
| `react` | 19.3.1 | MIT | [LICENSE](third_party/licenses/npm/react@19.3.1/) |
| `react-dom` | 19.3.1 | MIT | [LICENSE](third_party/licenses/npm/react-dom@19.3.1/) |
| `regex` | 6.1.0 | MIT | [LICENSE](third_party/licenses/npm/regex@6.1.0/) |
| `regex-recursion` | 6.0.2 | MIT | [LICENSE](third_party/licenses/npm/regex-recursion@6.0.2/) |
| `regex-utilities` | 2.3.0 | MIT | [LICENSE](third_party/licenses/npm/regex-utilities@2.3.0/) |
| `robust-predicates` | 3.0.3 | Unlicense | [LICENSE](third_party/licenses/npm/robust-predicates@3.0.3/) |
| `roughjs` | 4.6.6 | MIT | [LICENSE](third_party/licenses/npm/roughjs@4.6.6/) |
| `rw` | 1.3.3 | BSD-3-Clause | [LICENSE](third_party/licenses/npm/rw@1.3.3/) |
| `safer-buffer` | 2.1.2 | MIT | [LICENSE](third_party/licenses/npm/safer-buffer@2.1.2/) |
| `scheduler` | 0.28.0 | MIT | [LICENSE](third_party/licenses/npm/scheduler@0.28.0/) |
| `shiki` | 4.6.1 | MIT | [LICENSE](third_party/licenses/npm/shiki@4.6.1/) |
| `space-separated-tokens` | 2.0.2 | MIT | [license](third_party/licenses/npm/space-separated-tokens@2.0.2/) |
| `stringify-entities` | 4.0.5 | MIT | [license](third_party/licenses/npm/stringify-entities@4.0.5/) |
| `stylis` | 4.4.0 | MIT | [LICENSE](third_party/licenses/npm/stylis@4.4.0/) |
| `tinyexec` | 1.5.1 | MIT | [LICENSE](third_party/licenses/npm/tinyexec@1.5.1/) |
| `trim-lines` | 3.0.1 | MIT | [license](third_party/licenses/npm/trim-lines@3.0.1/) |
| `ts-dedent` | 2.3.0 | MIT | [LICENSE](third_party/licenses/npm/ts-dedent@2.3.0/) |
| `uc.micro` | 3.0.0 | MIT | [LICENSE.txt](third_party/licenses/npm/uc.micro@3.0.0/) |
| `unist-util-is` | 6.0.1 | MIT | [license](third_party/licenses/npm/unist-util-is@6.0.1/) |
| `unist-util-position` | 5.0.0 | MIT | [license](third_party/licenses/npm/unist-util-position@5.0.0/) |
| `unist-util-stringify-position` | 4.0.0 | MIT | [license](third_party/licenses/npm/unist-util-stringify-position@4.0.0/) |
| `unist-util-visit` | 5.2.0 | MIT | [license](third_party/licenses/npm/unist-util-visit@5.2.0/) |
| `unist-util-visit-parents` | 6.1.0 | MIT | [license](third_party/licenses/npm/unist-util-visit-parents@6.1.0/) |
| `vfile` | 6.0.3 | MIT | [license](third_party/licenses/npm/vfile@6.0.3/) |
| `vfile-message` | 4.0.4 | MIT | [license](third_party/licenses/npm/vfile-message@4.0.4/) |
| `zwitch` | 2.0.4 | MIT | [license](third_party/licenses/npm/zwitch@2.0.4/) |

This file and `third_party/licenses/` are generated by
`scripts/third-party-notices-gui.mjs`; do not edit them by hand.
