#!/usr/bin/env node
// Проверка отрисовки документов в настоящем браузере (add-gui 5.3): Mermaid,
// PlantUML и D2 рисуются без сети и без нарушений CSP окна, сломанная диаграмма
// показывает причину, вредные документы ничего не исполняют и не запрашивают.
// Нужен Google Chrome (или CHROME=<путь>); запускается вручную, без него — выход 2.
//
//   node scripts/check-render.mjs
//
// Chrome запускается без окна, с временным профилем; любой запрос не к своему
// серверу обрывается и попадает в отчёт.
import { spawn, spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, existsSync } from "node:fs";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { dirname, extname, join, normalize, resolve } from "node:path";

const root = resolve(dirname(new URL(import.meta.url).pathname), "..");
const front = join(root, "gui/frontend");
const fail = (msg) => {
  console.error(`check-render: ${msg}`);
  process.exitCode = 1;
};

function chromePath() {
  if (process.env.CHROME) return process.env.CHROME;
  for (const p of ["/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/usr/bin/google-chrome", "/usr/bin/chromium", "/usr/bin/chromium-browser"]) {
    if (existsSync(p)) return p;
  }
  return null;
}

function run(cmd, args, opts) {
  const r = spawnSync(cmd, args, { stdio: "inherit", ...opts });
  if (r.status !== 0) throw new Error(`${cmd} ${args.join(" ")} exited with ${r.status}`);
}

const chrome = chromePath();
if (!chrome) {
  console.error("check-render: Chrome not found; set CHROME to its path");
  process.exit(2);
}

// 1. Образец D2 из Go и сборка стенда.
run("go", ["test", "-count=1", "-run", "TestD2Sample", "./internal/app/"], {
  cwd: join(root, "gui"),
  env: { ...process.env, FIBE_D2_SAMPLE: join(front, "e2e/out/d2.svg") },
});
run("npx", ["vite", "build", "--config", "e2e/vite.config.ts"], { cwd: front });

// 2. Свой сервер стенда.
const dist = join(front, "e2e/dist");
const types = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".wasm": "application/wasm" };
const server = createServer((req, res) => {
  const path = normalize(decodeURIComponent(new URL(req.url, "http://x").pathname)).replace(/^\/+/, "");
  const file = join(dist, path || "render.html");
  if (!file.startsWith(dist) || !existsSync(file)) {
    res.writeHead(404).end();
    return;
  }
  res.writeHead(200, { "content-type": types[extname(file)] ?? "application/octet-stream" }).end(readFileSync(file));
});
await new Promise((r) => server.listen(0, "127.0.0.1", r));
const origin = `http://127.0.0.1:${server.address().port}`;

// 3. Chrome без окна с временным профилем.
const profile = mkdtempSync(join(tmpdir(), "fibe-render-"));
const proc = spawn(chrome, ["--headless=new", "--remote-debugging-port=0", `--user-data-dir=${profile}`, "--no-first-run", "--no-default-browser-check", "about:blank"], {
  stdio: ["ignore", "ignore", "pipe"],
});
const wsURL = await new Promise((resolveURL, reject) => {
  let buf = "";
  proc.stderr.on("data", (d) => {
    buf += d;
    const m = /DevTools listening on (ws:\/\/\S+)/.exec(buf);
    if (m) resolveURL(m[1]);
  });
  proc.on("exit", (c) => reject(new Error(`chrome exited with ${c}`)));
  setTimeout(() => reject(new Error("chrome did not start")), 20000);
});

const ws = new WebSocket(wsURL);
await new Promise((r) => ws.addEventListener("open", r, { once: true }));
let id = 0;
const waits = new Map();
const handlers = [];
ws.addEventListener("message", (e) => {
  const msg = JSON.parse(e.data);
  if (msg.id && waits.has(msg.id)) {
    const { ok, no } = waits.get(msg.id);
    waits.delete(msg.id);
    if (msg.error) no(new Error(msg.error.message));
    else ok(msg.result);
  } else if (msg.method) handlers.forEach((h) => h(msg));
});
const send = (method, params = {}, sessionId) =>
  new Promise((ok, no) => {
    const n = ++id;
    waits.set(n, { ok, no });
    ws.send(JSON.stringify({ id: n, method, params, sessionId }));
  });

const outside = [];
const consoleErrors = [];
try {
  const { targetId } = await send("Target.createTarget", { url: "about:blank" });
  const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true });
  handlers.push((m) => {
    if (m.sessionId !== sessionId) return;
    if (m.method === "Fetch.requestPaused") {
      const { requestId, request } = m.params;
      if (request.url.startsWith(origin + "/") || /^(data|blob):/.test(request.url)) {
        void send("Fetch.continueRequest", { requestId }, sessionId);
      } else {
        outside.push(request.url);
        void send("Fetch.failRequest", { requestId, errorReason: "InternetDisconnected" }, sessionId);
      }
    }
    if (m.method === "Runtime.consoleAPICalled" && m.params.type === "error") consoleErrors.push(m.params.args.map((a) => a.value ?? a.description).join(" ").slice(0, 200));
  });
  await send("Fetch.enable", { patterns: [{ urlPattern: "*" }] }, sessionId);
  await send("Runtime.enable", {}, sessionId);
  await send("Page.enable", {}, sessionId);
  await send("Page.navigate", { url: `${origin}/render.html` }, sessionId);

  let report;
  const deadline = Date.now() + 120000;
  while (Date.now() < deadline) {
    await new Promise((r) => setTimeout(r, 500));
    const r = await send("Runtime.evaluate", { expression: "window.__report ? JSON.stringify(window.__report()) : null", returnByValue: true }, sessionId);
    if (r.result.value) report = JSON.parse(r.result.value);
    if (report?.done) break;
  }
  if (!report?.done) throw new Error("diagrams did not finish in 120 s");

  // 4. Проверки.
  const want = { 0: ["mermaid", "mermaid"], 1: ["plantuml", "plantuml", "plantuml"], 2: ["d2"] };
  for (const s of report.sections) {
    const label = `${s.kind} document ${s.index}`;
    if (s.requests.length) fail(`${label}: could run or request: ${s.requests.join("; ")}`);
    if (s.kind === "good") {
      const drawn = s.drawn.filter((d) => d.svg).map((d) => d.kind);
      if (JSON.stringify(drawn) !== JSON.stringify(want[s.index])) fail(`${label}: drawn ${JSON.stringify(drawn)}, want ${JSON.stringify(want[s.index])}`);
      if (s.errors.length) fail(`${label}: errors ${JSON.stringify(s.errors)}`);
    }
    if (s.kind === "broken" && s.errors.length !== 1) fail(`${label}: want one error with a reason, got ${JSON.stringify(s.errors)} and drawn ${JSON.stringify(s.drawn)}`);
  }
  if (outside.length) fail(`requests outside the app: ${outside.join(", ")}`);
  if (report.violations.length) fail(`CSP violations: ${report.violations.join("; ")}`);
  console.log(JSON.stringify({ sections: report.sections.map((s) => ({ kind: s.kind, drawn: s.drawn, errors: s.errors })), outside, consoleErrors }, null, 1));
  if (!process.exitCode) console.log("check-render: ok");
} catch (err) {
  fail(String(err));
} finally {
  ws.close();
  proc.kill("SIGTERM");
  server.close();
  await new Promise((r) => setTimeout(r, 300));
  rmSync(profile, { recursive: true, force: true });
}
