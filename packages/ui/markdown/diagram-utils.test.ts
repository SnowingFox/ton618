import { describe, expect, test } from "bun:test"

import { getDiagramLabel, isFenceClosed, isMermaidLanguage } from "./diagram-utils"

describe("isMermaidLanguage", () => {
  test("matches mermaid fences case-insensitively", () => {
    expect(isMermaidLanguage("mermaid")).toBe(true)
    expect(isMermaidLanguage(" Mermaid ")).toBe(true)
    expect(isMermaidLanguage("mmd")).toBe(true)
    expect(isMermaidLanguage("ts")).toBe(false)
    expect(isMermaidLanguage(undefined)).toBe(false)
  })
})

describe("isFenceClosed", () => {
  test("closed backtick fence", () => {
    expect(isFenceClosed("```mermaid\ngraph TD\nA-->B\n```")).toBe(true)
    expect(isFenceClosed("```mermaid\ngraph TD\nA-->B\n```\n")).toBe(true)
  })

  test("open fence while streaming", () => {
    expect(isFenceClosed("```mermaid\ngraph TD\nA-->")).toBe(false)
    expect(isFenceClosed("```mermaid")).toBe(false)
    expect(isFenceClosed("```mermaid\n``")).toBe(false)
  })

  test("closing fence must match the opening character and length", () => {
    expect(isFenceClosed("````mermaid\ngraph TD\n```")).toBe(false)
    expect(isFenceClosed("````mermaid\ngraph TD\n````")).toBe(true)
    expect(isFenceClosed("~~~mermaid\ngraph TD\n```")).toBe(false)
    expect(isFenceClosed("~~~mermaid\ngraph TD\n~~~")).toBe(true)
  })

  test("fences inside blockquotes and lists", () => {
    expect(isFenceClosed("> ```mermaid\n> graph TD\n> ```")).toBe(true)
    expect(isFenceClosed("   ```mermaid\n   graph TD\n   ```")).toBe(true)
    expect(isFenceClosed("> ```mermaid\n> graph TD")).toBe(false)
  })
})

describe("getDiagramLabel", () => {
  test("uses the diagram type", () => {
    expect(getDiagramLabel("graph TD\nA-->B")).toBe("Flowchart")
    expect(getDiagramLabel("%% comment\nsequenceDiagram\nA->>B: hi")).toBe("Sequence diagram")
    expect(getDiagramLabel("stateDiagram-v2\n[*] --> A")).toBe("State diagram")
  })

  test("prefers a front-matter title", () => {
    expect(getDiagramLabel('---\ntitle: "Login flow"\n---\nflowchart LR\nA-->B')).toBe("Login flow")
  })

  test("falls back to a generic label", () => {
    expect(getDiagramLabel("somethingElse\nfoo")).toBe("Diagram")
    expect(getDiagramLabel("")).toBe("Diagram")
  })
})
