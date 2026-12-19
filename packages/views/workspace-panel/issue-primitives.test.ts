import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CollapsibleGroup,
  IssueStatusIcon,
  statusPiePath,
} from "./issue-primitives";

const renderIcon = (status: string, size?: number) =>
  renderToStaticMarkup(React.createElement(IssueStatusIcon, { status, size }));

describe("Multica-style IssueStatusIcon", () => {
  test("renders viewBox 0 0 14 14 with Multica outer ring geometry (CX=7, CY=7, R=6)", () => {
    const html = renderIcon("todo");
    expect(html).toContain('viewBox="0 0 14 14"');
    expect(html).toContain('data-status="todo"');
    expect(html).toContain("text-muted-foreground-2");
    expect(html).toContain('<circle cx="7" cy="7" r="6"');
    expect(html).not.toContain("<path");
  });

  test("in_progress draws half pie fill (0.5) in warning-fg", () => {
    const html = renderIcon("in_progress");
    expect(html).toContain('data-status="in_progress"');
    expect(html).toContain("text-warning-fg");
    expect(html).toContain(`d="${statusPiePath(7, 7, 3.5, 0.5)}"`);
  });

  test("in_review draws three-quarters pie fill (0.75) in success", () => {
    const html = renderIcon("in_review");
    expect(html).toContain('data-status="in_review"');
    expect(html).toContain("text-success");
    expect(html).toContain(`d="${statusPiePath(7, 7, 3.5, 0.75)}"`);
    expect(statusPiePath(7, 7, 3.5, 0.75)).toContain("A3.5,3.5 0 1,1");
  });

  test("done draws filled complete circle with white check path", () => {
    const html = renderIcon("done");
    expect(html).toContain('data-status="done"');
    expect(html).toContain("text-complete");
    expect(html).toContain('fill="white"');
  });

  test("needs_you draws Multica's blocked glyph: destructive ring with a slash", () => {
    const html = renderIcon("needs_you");
    expect(html).toContain('data-status="needs_you"');
    expect(html).toContain("text-destructive");
    expect(html).toContain('<circle cx="7" cy="7" r="6" fill="none"');
    expect(html).toContain("<line ");
    expect(html).not.toContain("<circle cx=\"7\" cy=\"9.9\"");
  });

  test("cancelled draws muted outer ring with crisp cross", () => {
    const html = renderIcon("cancelled");
    expect(html).toContain('data-status="cancelled"');
    expect(html).toContain("text-muted-foreground-3");
    expect(html).toContain('d="M5 5 L9 9 M9 5 L5 9"');
  });

  test("CollapsibleGroup wires .galaxia-collapse-grid and data-open attribute", () => {
    const openHtml = renderToStaticMarkup(
      React.createElement(CollapsibleGroup, { open: true, children: "Rows" }),
    );
    expect(openHtml).toContain("galaxia-collapse-grid");
    expect(openHtml).toContain('data-open="true"');

    const closedHtml = renderToStaticMarkup(
      React.createElement(CollapsibleGroup, { open: false, children: "Rows" }),
    );
    expect(closedHtml).toContain("galaxia-collapse-grid");
    expect(closedHtml).not.toContain('data-open="true"');
  });
});
