// Стенд проверки отрисовки в настоящем браузере (scripts/check-render.mjs):
// документы с диаграммами всех видов, сломанные диаграммы и вредные документы.
// Итог — window.__report: что отрисовалось, что сломалось, что могло исполниться
// или обратиться к сети, нарушения CSP.
import { createRoot } from "react-dom/client";
import { BackendContext, type Backend } from "../src/api/backend";
import { MarkdownDoc } from "../src/files/MarkdownDoc";
import { HARMFUL } from "../src/test/harmful";
import { requests } from "../src/test/requests";
import d2svg from "./out/d2.svg?raw";

const GOOD = [
  "# Mermaid\n\n```mermaid\ngraph TD\n  A[Start] --> B{Ok?}\n  B -->|yes| C[Done]\n  click C \"https://evil.example\"\n```\n\n```mermaid\nsequenceDiagram\n  Alice->>Bob: Hi\n  Bob-->>Alice: Hello\n```\n",
  "# PlantUML\n\n```plantuml\n@startuml\nclass Car\nclass Wheel\nCar *-- Wheel\n@enduml\n```\n\n```puml\nAlice -> Bob : hello\n```\n\n```plantuml\n@startuml\n!theme cerulean\nA -> B\n@enduml\n```\n",
  "# D2\n\n```d2\nx -> y\n```\n",
];
const BROKEN = ["```mermaid\ngraph TD; A-->\n```\n", "```plantuml\n!include <C4/C4_Context>\nPerson(a, \"A\")\n```\n", "```plantuml\n!include https://evil.example/x.puml\n```\n", "```plantuml\nAlice -> \nclass {{{\n```\n", "```d2\nbroken {{\n```\n"];

const violations: string[] = [];
document.addEventListener("securitypolicyviolation", (e) => violations.push(`${e.violatedDirective} ${e.blockedURI}`));

const backend = {
  files: { Image: async () => ({ Mime: "image/png", Data: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==" }) },
  diagrams: { D2: async (src: string) => (src.includes("{{") ? Promise.reject(new Error("render d2: 1:8: unexpected text")) : d2svg) },
  dialogs: { OpenURL: async () => {} },
} as unknown as Backend;

const docs = [...GOOD.map((t) => ["good", t]), ...BROKEN.map((t) => ["broken", t]), ...HARMFUL.map((t) => ["harmful", t])];

createRoot(document.getElementById("root")!).render(
  <BackendContext.Provider value={backend}>
    {docs.map(([kind, text], i) => (
      <section key={i} data-doc={kind} data-index={i}>
        <MarkdownDoc repo="/p" path="docs/a.md" text={text} />
      </section>
    ))}
  </BackendContext.Provider>,
);

// Готово, когда у каждой диаграммы есть рисунок или причина ошибки.
(window as unknown as Record<string, unknown>).__report = () => {
  const pending = [...document.querySelectorAll("pre[data-diagram]")].filter((p) => !p.nextElementSibling?.classList.contains("diagram-error"));
  return {
    done: pending.length === 0,
    sections: [...document.querySelectorAll<HTMLElement>("section")].map((s) => ({
      kind: s.dataset.doc,
      index: Number(s.dataset.index),
      drawn: [...s.querySelectorAll<HTMLElement>(".diagram")].map((d) => ({ kind: d.dataset.diagram, svg: !!d.querySelector("svg"), text: (d.textContent ?? "").slice(0, 60) })),
      errors: [...s.querySelectorAll(".diagram-error")].map((e) => e.textContent),
      requests: requests(s),
    })),
    violations,
  };
};
