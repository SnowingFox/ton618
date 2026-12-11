/** Fence languages rendered as Mermaid diagrams. */
const MERMAID_LANGUAGES = new Set(["mermaid", "mmd"])

export function isMermaidLanguage(language: string | undefined | null): boolean {
  return MERMAID_LANGUAGES.has((language ?? "").trim().toLowerCase())
}

/**
 * Whether the raw markdown of a fenced code block (opening fence through the
 * end of the node) contains its closing fence. While a message streams, the
 * last fence is usually still open and its content is incomplete.
 */
export function isFenceClosed(raw: string): boolean {
  const lines = raw.replace(/\s+$/, "").split("\n")
  if (lines.length < 2) return false
  // Strip container prefixes (blockquote markers, list indentation).
  const strip = (line: string) => line.replace(/^[\s>]*/, "")
  const open = /^(`{3,}|~{3,})/.exec(strip(lines[0] ?? ""))
  if (!open) return true // indented code block: no fence to wait for
  const fence = open[1] ?? "```"
  const last = strip(lines[lines.length - 1] ?? "").trimEnd()
  return (
    last.length >= fence.length &&
    last.startsWith(fence) &&
    new RegExp(`^\\${fence[0]}+$`).test(last)
  )
}

const DIAGRAM_LABELS: Record<string, string> = {
  flowchart: "Flowchart",
  "flowchart-elk": "Flowchart",
  graph: "Flowchart",
  sequenceDiagram: "Sequence diagram",
  classDiagram: "Class diagram",
  "classDiagram-v2": "Class diagram",
  stateDiagram: "State diagram",
  "stateDiagram-v2": "State diagram",
  erDiagram: "ER diagram",
  gantt: "Gantt chart",
  pie: "Pie chart",
  mindmap: "Mindmap",
  journey: "User journey",
  timeline: "Timeline",
  gitGraph: "Git graph",
  quadrantChart: "Quadrant chart",
  requirementDiagram: "Requirement diagram",
  "xychart-beta": "XY chart",
  "sankey-beta": "Sankey diagram",
  "block-beta": "Block diagram",
  "architecture-beta": "Architecture diagram",
  kanban: "Kanban",
  C4Context: "C4 diagram",
}

/** Human label for a Mermaid source: front-matter `title`, else diagram type. */
export function getDiagramLabel(code: string): string {
  const frontMatter = /^---\s*\n([\s\S]*?)\n---\s*\n?/.exec(code)
  const title = frontMatter?.[1]?.match(/^\s*title:\s*(.+)$/m)?.[1]?.trim()
  if (title) return title.replace(/^["']|["']$/g, "")
  const body = frontMatter ? code.slice(frontMatter[0].length) : code
  const firstLine = body
    .split("\n")
    .map((line) => line.trim())
    .find((line) => line && !line.startsWith("%%"))
  const keyword = firstLine?.match(/^[\w-]+/)?.[0]
  return (keyword && DIAGRAM_LABELS[keyword]) || "Diagram"
}
