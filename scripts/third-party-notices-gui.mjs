#!/usr/bin/env node
// Пересобирает gui/THIRD_PARTY_NOTICES.md и gui/third_party/licenses/ для
// настольного приложения (add-gui 5.3, решение 57): Go-модули, которые входят в
// бинарник на macOS и Linux, и npm-пакеты окна (не только для разработки).
// Лицензия Go-модуля определяется по тексту, npm-пакета — по полю license;
// лицензия не из списка разрешённых или неопознанная — ошибка.
//
//   node scripts/third-party-notices-gui.mjs [--out <каталог>]
//
// --out — куда писать вместо gui/ (для пробы). check-gui.sh пересобирает на месте
// и сверяет с закоммиченным, как привязки.
// Нужны кэш модулей Go и gui/frontend/node_modules (npm ci).
import { execFileSync } from "node:child_process";
import { cpSync, existsSync, mkdirSync, readdirSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";

const root = resolve(dirname(new URL(import.meta.url).pathname), "..");
const gui = join(root, "gui");
const outArg = process.argv.indexOf("--out");
const out = outArg > 0 ? resolve(process.argv[outArg + 1]) : gui;
const licDir = join(out, "third_party/licenses");

// ALLOWED — лицензии, с которыми приложение можно распространять под Apache-2.0:
// разрешительные и слабый копилефт по файлам (MPL-2.0, EPL-2.0 — исходники открыты у авторов).
const ALLOWED = new Set(["MIT", "ISC", "BSD-2-Clause", "BSD-3-Clause", "Apache-2.0", "0BSD", "MPL-2.0", "EPL-2.0", "CC0-1.0", "Unlicense", "BlueOak-1.0.0", "Zlib", "Python-2.0", "PSF-2.0"]);

const die = (msg) => {
  console.error(`third-party-notices-gui: ${msg}`);
  process.exit(1);
};

// allowed — выражение SPDX допустимо: в OR хватает одной ветви, в AND нужны все.
function allowed(expr) {
  const e = expr.replace(/[()]/g, " ").trim();
  return e.split(/\s+OR\s+/).some((alt) => alt.split(/\s+AND\s+/).every((id) => ALLOWED.has(id.trim())));
}

// SAME_PROJECT — npm-пакеты без файла лицензии, у которых тот же проект и та же
// лицензия, что у Go-модуля из списка: ссылка на его файлы.
const SAME_PROJECT = { "@wailsio/runtime": "github.com/wailsapp/wails/v3" };

// NOTICE_FILE — файлы лицензий и уведомлений в корне модуля или пакета.
const NOTICE_FILE = /^(LICEN[CS]E|COPYING|NOTICE|PATENTS|AUTHORS)([-._].*)?$/i;

function noticeFiles(dir) {
  return readdirSync(dir)
    .filter((f) => NOTICE_FILE.test(f) && statSync(join(dir, f)).isFile())
    .sort();
}

// licenseText — текст основной лицензии: LICENSE, LICENSE.txt, LICENSE.md или COPYING;
// дополнительные файлы (LICENSE-3RD-PARTY.md и подобные) копируются, но лицензию
// модуля не определяют. Нет основного файла — все файлы лицензий вместе.
function licenseText(dir, files) {
  const main = files.filter((f) => /^(LICEN[CS]E|COPYING)(\.(txt|md))?$/i.test(f));
  const use = main.length > 0 ? main : files.filter((f) => /^(LICEN[CS]E|COPYING)/i.test(f));
  return use.map((f) => readFileSync(join(dir, f), "utf8")).join("\n");
}

// classify — идентификаторы SPDX по тексту лицензии.
function classify(text) {
  // Строка SPDX в тексте точнее догадки по формулировкам.
  const spdx = text.match(/SPDX-License-Identifier:\s*([^\n]+)/);
  if (spdx) return [spdx[1].trim()];
  const t = text.replace(/\s+/g, " ");
  const ids = [];
  if (/Apache License,? Version 2\.0/i.test(t)) ids.push("Apache-2.0");
  if (/Mozilla Public License,? [Vv]ersion 2\.0/.test(t)) ids.push("MPL-2.0");
  if (/Eclipse Public License - v 2\.0/.test(t)) ids.push("EPL-2.0");
  if (/Permission is hereby granted, free of charge/.test(t)) ids.push("MIT");
  if (/Permission to use, copy, modify,? and(\/or)? distribute this software for any purpose with or without fee is hereby granted/.test(t))
    ids.push(/provided that the above copyright notice/.test(t) ? "ISC" : "0BSD");
  if (/Redistribution and use in source and binary forms/.test(t)) ids.push(/Neither the name|names of (its|the|any) contributors|name of the copyright holder/i.test(t) ? "BSD-3-Clause" : "BSD-2-Clause");
  if (/free and unencumbered software released into the public domain/.test(t)) ids.push("Unlicense");
  return ids;
}

// goModules — модули, которые входят в бинарник приложения на macOS и Linux.
function goModules() {
  const mods = new Map();
  for (const goos of ["darwin", "linux"]) {
    const list = execFileSync("go", ["list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}", "."], {
      cwd: gui,
      encoding: "utf8",
      env: { ...process.env, GOOS: goos, GOARCH: "arm64", CGO_ENABLED: "1" },
    });
    for (const line of list.split("\n")) {
      const [path, version, dir] = line.split(" ");
      // Корень OpenFibe подключён через replace: это свой код.
      if (!path || path === "github.com/openfibe/openfibe") continue;
      mods.set(`${path}@${version}`, { path, version, dir });
    }
  }
  return [...mods.values()].sort((a, b) => a.path.localeCompare(b.path));
}

// npmPackages — пакеты окна из package-lock.json без пакетов только для разработки.
function npmPackages() {
  const lock = JSON.parse(readFileSync(join(gui, "frontend/package-lock.json"), "utf8"));
  const pkgs = new Map();
  for (const [path, p] of Object.entries(lock.packages ?? {})) {
    if (!path || p.dev || p.devOptional) continue;
    const name = p.name ?? path.slice(path.lastIndexOf("node_modules/") + "node_modules/".length);
    const key = `${name}@${p.version}`;
    if (!pkgs.has(key)) pkgs.set(key, { name, version: p.version, license: p.license, dir: join(gui, "frontend", path) });
  }
  return [...pkgs.values()].sort((a, b) => a.name.localeCompare(b.name) || a.version.localeCompare(b.version));
}

rmSync(licDir, { recursive: true, force: true });
const rows = { go: [], npm: [] };
const problems = [];

// Стандартная библиотека Go.
const goroot = execFileSync("go", ["env", "GOROOT"], { encoding: "utf8" }).trim();
mkdirSync(join(licDir, "go/go"), { recursive: true });
for (const f of ["LICENSE", "PATENTS"]) {
  const src = [join(goroot, f), join(goroot, "..", f)].find((p) => existsSync(p));
  if (!src) die(`Go ${f} not found near GOROOT (${goroot})`);
  cpSync(src, join(licDir, "go/go", f));
}
rows.go.push("| Go standard library and runtime | toolchain used for the build | BSD-3-Clause | [LICENSE, PATENTS](third_party/licenses/go/go/) |");

for (const m of goModules()) {
  if (!m.dir || !existsSync(m.dir)) die(`module ${m.path}@${m.version} is not in the module cache; run go mod download in gui/`);
  const files = noticeFiles(m.dir);
  const ids = [...new Set(classify(licenseText(m.dir, files)))];
  const lic = ids.join(" AND ");
  if (files.length === 0 || ids.length === 0) problems.push(`go ${m.path}@${m.version}: license not recognized (${files.join(", ") || "no license file"})`);
  else if (!allowed(lic)) problems.push(`go ${m.path}@${m.version}: license ${lic} is not allowed`);
  const dst = join(licDir, "go", m.path);
  mkdirSync(dst, { recursive: true });
  for (const f of files) cpSync(join(m.dir, f), join(dst, f));
  rows.go.push(`| \`${m.path}\` | ${m.version} | ${lic || "?"} | [${files.join(", ")}](third_party/licenses/go/${m.path}/) |`);
}

for (const p of npmPackages()) {
  if (!existsSync(p.dir)) die(`npm package ${p.name}@${p.version} is not installed; run npm ci in gui/frontend`);
  const files = noticeFiles(p.dir);
  // Без поля license (khroma) лицензия определяется по тексту файла, как у Go-модуля.
  let lic = typeof p.license === "string" ? p.license : "";
  if (!lic) lic = [...new Set(classify(licenseText(p.dir, files)))].join(" AND ");
  if (!lic) problems.push(`npm ${p.name}@${p.version}: license not recognized (no license field, ${files.join(", ") || "no license file"})`);
  else if (!allowed(lic)) problems.push(`npm ${p.name}@${p.version}: license ${lic} is not allowed`);
  const dst = join(licDir, "npm", `${p.name}@${p.version}`);
  if (files.length > 0) {
    mkdirSync(dst, { recursive: true });
    for (const f of files) cpSync(join(p.dir, f), join(dst, f));
  }
  let link = files.length > 0 ? `[${files.join(", ")}](third_party/licenses/npm/${p.name}@${p.version}/)` : "";
  if (!link && SAME_PROJECT[p.name]) link = `same project as [\`${SAME_PROJECT[p.name]}\`](third_party/licenses/go/${SAME_PROJECT[p.name]}/)`;
  if (!link) problems.push(`npm ${p.name}@${p.version}: no license file in the package`);
  rows.npm.push(`| \`${p.name}\` | ${p.version} | ${lic || "?"} | ${link} |`);
}

if (problems.length > 0) die(`\n  ${problems.join("\n  ")}`);

writeFileSync(
  join(out, "THIRD_PARTY_NOTICES.md"),
  `# Third-party notices: OpenFibe desktop app

The desktop app (\`fibe-gui\`) is built from the OpenFibe sources (Apache-2.0, see
[LICENSE](../LICENSE) and [NOTICE](../NOTICE)) and includes the third-party components
listed below: the Go modules linked into the app on macOS and Linux and the npm packages
of its window. Their license texts and notices are reproduced verbatim in
\`third_party/licenses/\` next to this file.

Anyone who distributes the app must ship this file and that directory with it.
Components under MPL-2.0 and EPL-2.0 are used unmodified; their source code is
available from their authors at the versions listed.

## Go modules

| Component | Version | License | Files |
|---|---|---|---|
${rows.go.join("\n")}

## npm packages

| Package | Version | License | Files |
|---|---|---|---|
${rows.npm.join("\n")}

This file and \`third_party/licenses/\` are generated by
\`scripts/third-party-notices-gui.mjs\`; do not edit them by hand.
`,
);
console.log(`third-party-notices-gui: wrote ${rows.go.length - 1} Go modules and ${rows.npm.length} npm packages`);
