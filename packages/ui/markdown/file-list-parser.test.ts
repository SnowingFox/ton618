import { describe, expect, test } from "bun:test"

import { buildFileTree, parseFileList } from "./file-list-parser"

describe("parseFileList", () => {
  test("parses JSON object spec with title, root, and item metadata", () => {
    const raw = JSON.stringify({
      title: "Changed files",
      root: "packages/ui",
      items: [
        { path: "lib/chart-geometry.ts", kind: "file", status: "A", lines: "+120" },
        { path: "markdown/", description: "Markdown renderers" },
        {
          path: "markdown/ChartBlock.tsx",
          kind: "file",
          description: "Interactive chart card",
          status: "M",
        },
      ],
    })
    const spec = parseFileList(raw)
    expect(spec).not.toBeNull()
    expect(spec?.title).toBe("Changed files")
    expect(spec?.root).toBe("packages/ui")
    expect(spec?.items).toEqual([
      { path: "lib/chart-geometry.ts", kind: "file", status: "A", lines: "+120" },
      { path: "markdown", kind: "dir", description: "Markdown renderers" },
      {
        path: "markdown/ChartBlock.tsx",
        kind: "file",
        description: "Interactive chart card",
        status: "M",
      },
    ])
  })

  test("parses bare JSON array of items or strings", () => {
    const spec = parseFileList(JSON.stringify(["src/a.ts", "src/components/"]))
    expect(spec?.items).toEqual([
      { path: "src/a.ts", kind: "file" },
      { path: "src/components", kind: "dir" },
    ])
  })

  test("parses plain text paths, trailing-slash dirs, and em-dash descriptions", () => {
    const raw = `
      packages/ui/markdown/
      packages/ui/markdown/SvgBlock.tsx — Sanitized inline SVG card
      packages/ui/markdown/ChartBlock.tsx - Interactive charts
      [M] packages/ui/index.ts — Public exports
    `
    const spec = parseFileList(raw)
    expect(spec?.items).toEqual([
      { path: "packages/ui/markdown", kind: "dir" },
      {
        path: "packages/ui/markdown/SvgBlock.tsx",
        kind: "file",
        description: "Sanitized inline SVG card",
      },
      {
        path: "packages/ui/markdown/ChartBlock.tsx",
        kind: "file",
        description: "Interactive charts",
      },
      {
        path: "packages/ui/index.ts",
        kind: "file",
        status: "M",
        description: "Public exports",
      },
    ])
  })

  test("parses nested ASCII directory trees with ├──, └──, and │   prefixes", () => {
    const raw = `
packages/ui/
├── lib/
│   ├── chart-geometry.ts — SVG path math
│   └── chart-geometry.test.ts
└── markdown/
    ├── SvgBlock.tsx
    └── ChartBlock.tsx — Interactive chart
`
    const spec = parseFileList(raw)
    expect(spec?.items).toEqual([
      { path: "packages/ui", kind: "dir" },
      { path: "packages/ui/lib", kind: "dir" },
      {
        path: "packages/ui/lib/chart-geometry.ts",
        kind: "file",
        description: "SVG path math",
      },
      { path: "packages/ui/lib/chart-geometry.test.ts", kind: "file" },
      { path: "packages/ui/markdown", kind: "dir" },
      { path: "packages/ui/markdown/SvgBlock.tsx", kind: "file" },
      {
        path: "packages/ui/markdown/ChartBlock.tsx",
        kind: "file",
        description: "Interactive chart",
      },
    ])
  })

  test("returns null for empty or comment-only input", () => {
    expect(parseFileList("")).toBeNull()
    expect(parseFileList("   \n  ")).toBeNull()
    expect(parseFileList("# just a comment")).toBeNull()
  })
})

describe("buildFileTree", () => {
  test("groups nested paths into a hierarchical tree with dirs before files", () => {
    const spec = parseFileList(`
      README.md — Overview
      packages/ui/markdown/
      packages/ui/markdown/ChartBlock.tsx — Chart widget
      packages/ui/lib/chart-geometry.ts — Geometry helpers
    `)
    expect(spec).not.toBeNull()
    const tree = buildFileTree(spec!.items)
    expect(tree).toHaveLength(2)
    expect(tree[0]).toMatchObject({ name: "packages", path: "packages", kind: "dir", depth: 0 })
    expect(tree[1]).toMatchObject({
      name: "README.md",
      path: "README.md",
      kind: "file",
      depth: 0,
      description: "Overview",
    })
    const uiNode = tree[0]!.children[0]!
    expect(uiNode).toMatchObject({ name: "ui", path: "packages/ui", kind: "dir", depth: 1 })
    expect(uiNode.children.map((n) => n.name)).toEqual(["markdown", "lib"])
    expect(uiNode.children[0]!.children[0]).toMatchObject({
      name: "ChartBlock.tsx",
      path: "packages/ui/markdown/ChartBlock.tsx",
      depth: 3,
      description: "Chart widget",
    })
  })
})
