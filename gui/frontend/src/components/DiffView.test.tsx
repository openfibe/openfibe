import { render, screen } from "@testing-library/react";
import { DiffView } from "./DiffView";

test("lines inside a hunk that look like headers stay in the diff", () => {
  const Patch = "diff --git a/q.sql b/q.sql\nindex 1..2 100644\n--- a/q.sql\n+++ b/q.sql\n@@ -1,2 +1,2 @@\n--- old comment\n+++ new heading\n same\n";
  render(<DiffView file={{ Path: "q.sql", Added: 1, Removed: 1, Binary: false, Large: false, Patch }} />);
  expect(screen.getByText("--- old comment")).toBeTruthy();
  expect(screen.getByText("+++ new heading")).toBeTruthy();
  expect(screen.queryByText("--- a/q.sql")).toBeNull();
  expect(screen.queryByText(/^index /)).toBeNull();
});
