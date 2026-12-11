import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, it } from "node:test";
import { buildSnapshot, cleanText, normalizeRef, type AXNode } from "./snapshot";

function fixture(name: string): AXNode[] {
  const raw = JSON.parse(readFileSync(join(__dirname, "fixtures", `${name}.ax.json`), "utf8")) as {
    nodes: AXNode[];
  };
  return raw.nodes;
}

describe("buildSnapshot", () => {
  it("renders example.com (recorded AX tree) with one link ref", () => {
    const result = buildSnapshot(fixture("example-com"));
    const lines = result.text.split("\n");
    assert.equal(lines.at(-1), '- link "Learn more" [ref=e1]');
    assert.ok(lines[0]?.startsWith("- text: This domain is for use in documentation examples"));
    // Root web area (page title) is not repeated; inline text boxes never show.
    assert.ok(!result.text.includes("RootWebArea"));
    assert.ok(!result.text.includes("InlineTextBox"));
    assert.equal(result.refs.size, 1);
    assert.deepEqual(result.refs.get("e1"), { backendNodeId: 23, role: "link", name: "Learn more" });
    assert.equal(result.truncatedLines, 0);
  });

  it("renders a form page with landmarks, values, states and stable ref order", () => {
    const result = buildSnapshot(fixture("form-page"));
    assert.equal(
      result.text,
      [
        "- banner",
        '  - navigation "Primary"',
        '    - link "Home" [ref=e1]',
        '    - link "Docs" [ref=e2]',
        "- main",
        '  - heading "Sign in" [level=1]',
        "  - text: Welcome back. Please enter your details.",
        '  - textbox "Email" [ref=e3]: "ada@example.com"',
        '  - textbox "Password" [ref=e4]',
        '  - checkbox "Remember me" [ref=e5] [checked]',
        '  - combobox "Region" [ref=e6]: "US"',
        '  - textbox "Notes" [ref=e7]',
        '  - button "Continue" [ref=e8]',
        '  - button "Disabled action" [ref=e9] [disabled]',
        '  - img "Acme logo"',
        "  - list",
        "    - listitem: First item",
        "    - listitem: Second item",
        "  - text: Nested text inside presentation",
        '  - link "Read more" [ref=e10]',
        '  - link "Read more" [ref=e11]',
        "- contentinfo: © 2026 Acme",
      ].join("\n"),
    );
    // Label text is folded into the control's name, not repeated as text lines.
    assert.ok(!result.text.includes("- text: Email"));
    // Option children of the combobox are not listed (the value says which is selected).
    assert.ok(!result.text.includes('option "EU"'));
    assert.equal(result.refs.get("e3")?.backendNodeId, 15);
    assert.equal(result.refs.get("e11")?.backendNodeId, 41);
  });

  it("caps long output and says how much was dropped", () => {
    const result = buildSnapshot(fixture("form-page"), { maxLines: 5 });
    const lines = result.text.split("\n");
    assert.equal(lines.length, 6);
    assert.match(lines[5]!, /^- … 17 more lines/);
    assert.equal(result.truncatedLines, 17);
    // Refs past the cap still resolve.
    assert.ok(result.refs.has("e11"));
  });

  it("clips long text and survives empty or cyclic trees", () => {
    const long = "x".repeat(500);
    const nodes: AXNode[] = [
      { nodeId: "1", role: { value: "RootWebArea" }, childIds: ["2", "3"] },
      { nodeId: "2", parentId: "1", role: { value: "StaticText" }, name: { value: long } },
      { nodeId: "3", parentId: "1", role: { value: "generic" }, childIds: ["1"] },
    ];
    const result = buildSnapshot(nodes, { maxTextLength: 20 });
    assert.equal(result.text, `- text: ${"x".repeat(19)}…`);
    assert.equal(buildSnapshot([]).text, "");
  });

  it("skips interactive nodes without a DOM node and quotes names safely", () => {
    const nodes: AXNode[] = [
      { nodeId: "1", role: { value: "RootWebArea" }, childIds: ["2", "3"] },
      { nodeId: "2", parentId: "1", role: { value: "button" }, name: { value: 'Say "hi"' }, backendDOMNodeId: 7 },
      { nodeId: "3", parentId: "1", role: { value: "button" }, name: { value: "virtual" } },
    ];
    const result = buildSnapshot(nodes);
    assert.equal(result.text, '- button "Say \\"hi\\"" [ref=e1]');
    assert.equal(result.refs.size, 1);
  });
});

describe("normalizeRef / cleanText", () => {
  it("accepts the ref spellings agents use", () => {
    for (const input of ["e3", "@e3", "[ref=e3]", "ref=e3", "E3", " e3 "]) {
      assert.equal(normalizeRef(input), "e3", input);
    }
    for (const input of ["", "3", "e", "button", undefined, null, "e3x"]) {
      assert.equal(normalizeRef(input), undefined, String(input));
    }
  });

  it("collapses whitespace", () => {
    assert.equal(cleanText("  a \n\t b  "), "a b");
    assert.equal(cleanText(undefined), "");
    assert.equal(cleanText(12), "12");
  });
});
