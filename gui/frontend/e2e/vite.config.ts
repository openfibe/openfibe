// Сборка стенда проверки отрисовки (scripts/check-render.mjs): та же CSP, что у окна.
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

const here = import.meta.dirname;
const csp = /<meta http-equiv="Content-Security-Policy"[^>]*>/.exec(readFileSync(resolve(here, "../index.html"), "utf8"))?.[0];
if (!csp) throw new Error("no CSP in index.html");

export default defineConfig({
  root: here,
  base: "./",
  logLevel: "warn",
  build: { outDir: resolve(here, "dist"), emptyOutDir: true, rolldownOptions: { input: resolve(here, "render.html") } },
  plugins: [react(), { name: "csp", transformIndexHtml: (html) => html.replace("<head>", `<head>\n    ${csp}`) }],
});
