import { plantumlError } from "./diagrams";

const svg = (...lines: string[]) => `<svg xmlns="http://www.w3.org/2000/svg">${lines.map((l) => `<text>${l}</text>`).join("")}</svg>`;

test("a PlantUML error picture becomes an error with its line", () => {
  expect(
    plantumlError(svg("PlantUML version $version$ / x", "[Unknown compile time]", "[From textarea (line 2) ]", "@startuml", "!include &lt;C4/C4_Context&gt;", "cannot include &lt;C4/C4_Context&gt;")),
  ).toBe("line 2: cannot include <C4/C4_Context>");
  expect(plantumlError(svg("PlantUML version 1.2026", "[From string (line 5) ]", "Alice -&gt;", "Syntax Error?"))).toBe("line 5: Syntax Error?");
  // Строка @startuml, дописанная окном, не считается.
  expect(plantumlError(svg("PlantUML version 1.2026", "[From string (line 3) ]", "Syntax Error?"), 1)).toBe("line 2: Syntax Error?");
});

test("a drawing that only mentions PlantUML is not an error", () => {
  expect(plantumlError(svg("Alice", "Bob", "hello"))).toBeNull();
  expect(plantumlError(svg("PlantUML version is great", "Bob"))).toBeNull();
  expect(plantumlError(svg("Label", "[From a note (line 1) ]", "x"))).toBeNull();
});
