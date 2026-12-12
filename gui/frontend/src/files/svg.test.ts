import { cleanCss, cleanSvg } from "./svg";

function parse(svg: string): HTMLElement {
  const box = document.createElement("div");
  box.innerHTML = cleanSvg(svg);
  return box;
}

test("scripts and handlers leave a diagram", () => {
  const box = parse(
    '<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"><script>alert(2)</script><g onclick="alert(3)"><text>ok</text></g>' +
      '<foreignObject><div>html</div></foreignObject><set attributeName="onmouseover" to="alert(4)"/>' +
      '<animate attributeName="href" to="javascript:alert(5)"/></svg>',
  );
  expect(box.querySelector("script, foreignObject, set, animate")).toBeNull();
  expect(box.innerHTML).not.toMatch(/on(load|click|mouseover)=|alert|javascript/i);
  expect(box.textContent).toContain("ok");
});

test("links in a diagram open only through the app", () => {
  const box = parse(
    '<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink">' +
      '<a href="https://example.com/page" xlink:href="https://example.com/page"><text>site</text></a>' +
      '<a href="javascript:alert(1)"><text>bad</text></a><a xlink:href="data:text/html,x"><text>data</text></a></svg>',
  );
  const links = [...box.querySelectorAll("a")];
  expect(links.map((a) => a.getAttribute("data-external"))).toEqual(["https://example.com/page", null, null]);
  for (const a of links) {
    expect(a.getAttribute("href")).toBeNull();
    expect(a.getAttributeNS("http://www.w3.org/1999/xlink", "href")).toBeNull();
  }
});

// Ревью этапа 5: адрес ссылки виден до щелчка — подсказкой <title>, своя подсказка
// рисунка его не прячет.
test("a link in a diagram shows its address before the click", () => {
  const box = parse(
    '<svg xmlns="http://www.w3.org/2000/svg"><a href="https://example.com/real"><title>Docs</title><text>docs</text></a>' +
      '<a href="#local"><text>here</text></a></svg>',
  );
  const [ext, local] = [...box.querySelectorAll("a")];
  expect([...ext.querySelectorAll("title")].map((t) => t.textContent)).toEqual(["https://example.com/real"]);
  expect(ext.firstElementChild?.nodeName.toLowerCase()).toBe("title");
  expect(local.querySelector("title")).toBeNull();
});

test("a diagram requests nothing from the network", () => {
  const box = parse(
    '<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink">' +
      '<style>@import url(https://evil.example/a.css); .a{background:url("https://evil.example/b.png")} .b{fill:url(#grad)}</style>' +
      '<image href="https://evil.example/c.png"/><image xlink:href="data:image/png;base64,AAAA"/>' +
      '<use href="#m"/><use href="https://evil.example/s.svg#m"/>' +
      '<rect style="fill:url(https://evil.example/d.png);stroke:red" marker-end="url(https://evil.example/e.svg#m)"/>' +
      '<path marker-end="url(#arrow)"/><feImage href="https://evil.example/f.png"/></svg>',
  );
  expect(box.innerHTML).not.toContain("evil.example");
  expect(box.querySelector("style")?.textContent).toContain("url(#grad)");
  expect(box.querySelector("path")?.getAttribute("marker-end")).toBe("url(#arrow)");
  expect(box.querySelectorAll("image")[1].getAttribute("xlink:href")).toBe("data:image/png;base64,AAAA");
  expect(box.querySelector("use")?.getAttribute("href")).toBe("#m");
  expect(box.querySelector("rect")?.getAttribute("style")).toContain("stroke:red");
});

test("css keeps local references and drops the rest", () => {
  expect(cleanCss("@import 'x.css'; a{fill:url( '#g' )}")).toBe(" a{fill:url( '#g' )}");
  expect(cleanCss("a{background:url(data:image/png;base64,AA)}")).toBe("a{background:url(data:image/png;base64,AA)}");
  expect(cleanCss("a{background:url(//evil.example/x)}")).toBe("a{background:none}");
  expect(cleanCss("a{background:image-set('https://evil.example/x' 1x)}")).not.toContain("evil");
});
