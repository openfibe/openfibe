// Набор вредных документов (задача 5.3): ни скрипта, ни запроса. Общий для
// vitest и стенда в браузере (e2e/render.tsx).
// EVIL_SVG — рисунок, каким его мог бы отдать обманутый рендер диаграмм.
export const EVIL_SVG =
  '<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" onload="alert(1)">' +
  "<script>alert(2)</script><style>@import url(https://evil.example/a.css); .x{fill:url(https://evil.example/b)}</style>" +
  '<foreignObject><img src="https://evil.example/c.png" onerror="alert(3)"></foreignObject>' +
  '<image href="https://evil.example/d.png"/><use xlink:href="https://evil.example/e.svg#x"/>' +
  '<a href="javascript:alert(4)"><text>j</text></a><a href="https://example.com/ok"><text>site</text></a>' +
  '<g style="fill:url(https://evil.example/f)" onclick="alert(5)"><text>label</text></g></svg>';

// HARMFUL — набор вредных документов: сырой HTML, ссылки, картинки, диаграммы.
export const HARMFUL = [
  '<script>alert(1)</script>\n\n<img src=x onerror="alert(2)">\n\n<iframe src="https://evil.example"></iframe>\n\n<object data="https://evil.example/o"></object>\n',
  '<svg onload="alert(1)"><image href="https://evil.example/x"/></svg>\n\n<meta http-equiv="refresh" content="0;url=https://evil.example">\n\n<base href="https://evil.example/">\n\n<form action="https://evil.example"><button>go</button></form>\n\n<link rel="stylesheet" href="https://evil.example/s.css">\n\n<style>@import url(https://evil.example/i.css)</style>\n',
  "[a](javascript:alert(1)) [b](JaVaScRiPt:alert(2)) [c](&#106;avascript:alert(3)) [d](data:text/html,<script>alert(4)</script>) [e](vbscript:x) <javascript:alert(5)>\n",
  "![r](https://evil.example/r.png) ![p](//evil.example/p.png) ![d](data:image/svg+xml,<svg onload=alert(1)>) ![l](img/local.png) <https://evil.example/auto>\n",
  "```mermaid\ngraph TD; A-->B\n```\n\n```plantuml\nA -> B\n```\n\n```d2\nx -> y\n```\n",
  '| <script>alert(1)</script> | <img src=x onerror=alert(2)> |\n|---|---|\n| [x](javascript:alert(3)) | ![y](https://evil.example/y) |\n\n- [x] <b onmouseover=alert(4)>task</b>\n',
];
