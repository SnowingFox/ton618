import { formatDuration } from "../../lib/duration"
/**
 * Pure transcript step-grouping projection.
 *
 * Consecutive intermediate steps (`thinking`, `read`, `directory`, `search`,
 * `web`, `mcp`, `shell`, `subagent`) fold cleanly into a single `tool_group`
 * projection with structured `detailParts` and live/completed summaries like:
 *   - "Exploring 3 files"
 *   - "Explored 6 files, 8 searches, 5 tools, ran 22 commands"
 *   - "Ran git status" / "Ran 3 commands"
 */

export type TranscriptStepKind =
  | "text"
  | "thinking"
  | "tool_call"
  | "diff"
  | "plan"
  | "approval"
  | "question"
  | "error"

export type StepStatus = "pending" | "running" | "completed" | "error" | "cancelled"

export type ExplorationCategory =
  | "directory"
  | "file"
  | "search"
  | "web"
  | "mcp"
  | "shell"
  | "subagent"
  | "edit"

export interface TranscriptStep {
  id: string
  kind: TranscriptStepKind
  /** Tool identifier when kind === "tool_call" (e.g. "Read", "Grep", "Glob", "Bash", "Edit"). */
  toolName?: string
  /** Optional explicit category override for tool calls. */
  toolCategory?: ExplorationCategory | "write" | "other"
  /** Optional primary label (e.g. file path, query, command). */
  title?: string
  /** Body text (thinking text, output snippet, etc.). */
  content?: string
  status?: StepStatus
  durationMs?: number
  /** Optional diff stats for edit tool calls. */
  additions?: number
  deletions?: number
}

export interface ExplorationCounts {
  directories: number
  files: number
  searches: number
  web: number
  mcpTools: number
  commands: number
  subagents: number
  edits: number
  additions: number
  deletions: number
  thinking: number
}

export type StepDetailPart =
  | {
      kind: "text"
      text: string
      count?: number
      unitPrefix?: string
      unitSuffix?: string
    }
  | {
      kind: "file"
      text: string
      compactText?: string
      count?: number
      unitPrefix?: string
      unitSuffix?: string
    }
  | {
      kind: "mcpTools"
      text: string
      toolCount: number
      count?: number
      unitPrefix?: string
      unitSuffix?: string
    }
  | {
      kind: "commands"
      text: string
      commandCount: number
      count?: number
      unitPrefix?: string
      unitSuffix?: string
    }

export interface StepGroupSummaryDisplay {
  action: string
  details?: string
  detailParts: StepDetailPart[]
  label: string
}

export interface ToolGroupProjection<T extends TranscriptStep = TranscriptStep> {
  kind: "tool_group"
  id: string
  items: T[]
  counts: ExplorationCounts
  isStreaming: boolean
  activeAction: string
  completedAction: string
  action: string
  activeDetailParts: StepDetailPart[]
  completedDetailParts: StepDetailPart[]
  detailParts: StepDetailPart[]
  activeLabel: string
  completedLabel: string
  /** Current label matching `isStreaming ? activeLabel : completedLabel`. */
  label: string
}

export interface StandaloneProjection<T extends TranscriptStep = TranscriptStep> {
  kind: "item"
  item: T
}

export type ProjectedTranscriptItem<T extends TranscriptStep = TranscriptStep> =
  | ToolGroupProjection<T>
  | StandaloneProjection<T>

const DIRECTORY_TOOLS = new Set([
  "ls",
  "list",
  "list_dir",
  "list_directory",
  "list_files",
  "listdir",
  "tree",
  "glob",
  "find",
  "find_files",
  "find_by_name",
  "file_search",
])

const FILE_TOOLS = new Set([
  "read",
  "read_file",
  "view",
  "view_file",
  "cat",
  "open_file",
  "inspect_file",
  "notebookread",
  "notebook_read",
])

const SEARCH_TOOLS = new Set([
  "grep",
  "grep_search",
  "ripgrep",
  "rg",
  "search",
  "search_files",
  "codebase_search",
  "semantic_search",
  "symbol_search",
  "text_search",
])

const WEB_TOOLS = new Set([
  "web_search",
  "websearch",
  "web_fetch",
  "webfetch",
  "fetch",
  "fetch_url",
  "browser_read",
])

const SHELL_TOOLS = new Set([
  "bash",
  "shell",
  "exec",
  "execute",
  "terminal",
  "run_command",
  "run_terminal_cmd",
  "command",
  "sh",
  "zsh",
])

const EDIT_TOOLS = new Set([
  "edit",
  "edit_file",
  "write",
  "write_file",
  "apply_patch",
  "multi_edit",
  "notebook_edit",
  "str_replace",
  "search_replace",
  "create_file",
  "delete_file",
])

const SUBAGENT_TOOLS = new Set([
  "agent",
  "task",
  "subagent",
  "dispatch",
])

/**
 * Normalize a tool name (including CamelCase or hyphenated names) to snake_case lowercase.
 */
function normalizeToolName(name: string): string {
  const trimmed = name.trim()
  const segment = trimmed.split(/::|__/).pop() ?? trimmed
  return segment
    .replace(/([a-z0-9])([A-Z])/g, "$1_$2")
    .replace(/[\s-]+/g, "_")
    .toLowerCase()
}

function isMcpToolName(name: string): boolean {
  const lower = name.trim().toLowerCase()
  return lower.startsWith("mcp__") || lower.startsWith("mcp_") || lower.startsWith("mcp::")
}

/**
 * Produce a concise single-line summary of a shell command suitable for inline step titles.
 */
export function formatShortShellCommand(
  command: string | undefined,
  maxLength: number = 48
): string | undefined {
  if (!command) return undefined
  // Join shell line continuations (`\` + newline) before picking the first real command line
  const joined = command.replace(/\\[ \t]*\r?\n[ \t]*/g, " ")
  const firstLine = joined
    .split(/\r?\n/)
    .map((line) => line.trim())
    .find((line) => line.length > 0 && !line.startsWith("#") && !/^\\+$/.test(line))
  if (!firstLine) return undefined

  // Strip common leading `cd <dir> && ` boilerplate so the meaningful command stands out
  const stripped = firstLine
    .replace(/^(?:cd\s+(?:"[^"]+"|'[^']+'|\S+)\s*&&\s*)+/i, "")
    .replace(/^\s*\\+\s*/, "")
    .replace(/\s+/g, " ")
    .trim()

  if (!stripped) return undefined
  if (stripped.length <= maxLength) return stripped
  return `${stripped.slice(0, Math.max(1, maxLength - 1)).trimEnd()}…`
}

/**
 * Classify a `tool_call` step into a normalized step category, or `null` if unknown
 * or not a `tool_call` block.
 */
export function classifyExplorationTool(step: TranscriptStep): ExplorationCategory | null {
  if (step.kind !== "tool_call") return null

  if (step.toolCategory) {
    if (step.toolCategory === "write") return "edit"
    if (step.toolCategory === "other") return null
    return step.toolCategory
  }

  if (!step.toolName) return null
  if (isMcpToolName(step.toolName)) return "mcp"

  const normalized = normalizeToolName(step.toolName)

  if (DIRECTORY_TOOLS.has(normalized)) return "directory"
  if (FILE_TOOLS.has(normalized)) return "file"
  if (SEARCH_TOOLS.has(normalized)) return "search"
  if (WEB_TOOLS.has(normalized)) return "web"
  if (SHELL_TOOLS.has(normalized)) return "shell"
  if (EDIT_TOOLS.has(normalized)) return "edit"
  if (SUBAGENT_TOOLS.has(normalized)) return "subagent"

  return null
}

/**
 * Consecutive intermediate steps (`thinking`, `read`, `directory`, `search`, `web`,
 * `mcp`, `shell`, `subagent`) fold into a single `tool_group` projection.
 * Interactive blocks (`approval`, `question`, `plan`, `error`), `text`, `diff`,
 * and `edit` steps stay outside groups so they remain in chronological order.
 */
export function isGroupableStep(step: TranscriptStep): boolean {
  if (step.kind === "thinking") return true
  const category = classifyExplorationTool(step)
  return category !== null && category !== "edit"
}

function pluralize(count: number, singular: string, plural: string): string {
  return `${count} ${count === 1 ? singular : plural}`
}

function formatDurationCompact(ms: number): string {
  return formatDuration(ms)
}

export function buildStepGroupSummary(
  countsInput: Partial<ExplorationCounts>,
  isStreaming: boolean,
  items?: readonly TranscriptStep[]
): StepGroupSummaryDisplay {
  const directories = countsInput.directories ?? 0
  const files = countsInput.files ?? 0
  const searches = countsInput.searches ?? 0
  const web = countsInput.web ?? 0
  const mcpTools = countsInput.mcpTools ?? 0
  const commands = countsInput.commands ?? 0
  const subagents = countsInput.subagents ?? 0
  const edits = countsInput.edits ?? 0

  const totalTools =
    directories + files + searches + web + mcpTools + commands + subagents + edits

  // 1. Thinking-only
  if (totalTools === 0) {
    if (isStreaming) {
      return { action: "Thinking", detailParts: [], label: "Thinking" }
    }
    const thinkingItems = items?.filter((i) => i.kind === "thinking") ?? []
    const totalMs = thinkingItems.reduce((sum, i) => sum + (i.durationMs ?? 0), 0)
    if (totalMs > 0) {
      const label = `Thought ${formatDurationCompact(totalMs)}`
      return { action: label, detailParts: [], label }
    }
    const title = thinkingItems[0]?.title?.trim()
    if (title) {
      return { action: title, detailParts: [], label: title }
    }
    return { action: "Thought", detailParts: [], label: "Thought" }
  }

  // 2. Shell-only
  if (commands > 0 && totalTools === commands) {
    const action = isStreaming ? "Running" : "Ran"
    if (commands === 1 && items) {
      const shellStep = items.find((item) => classifyExplorationTool(item) === "shell")
      const shortCmd = formatShortShellCommand(shellStep?.title, 48)
      if (shortCmd) {
        return {
          action,
          details: shortCmd,
          detailParts: [{ kind: "commands", text: shortCmd, commandCount: 1 }],
          label: `${action} ${shortCmd}`,
        }
      }
    }
    const text = pluralize(commands, "command", "commands")
    return {
      action,
      details: text,
      detailParts: [
        {
          kind: "commands",
          text,
          commandCount: commands,
          count: commands,
          unitSuffix: commands === 1 ? " command" : " commands",
        },
      ],
      label: `${action} ${text}`,
    }
  }

  // 3. Search-only
  if (searches > 0 && totalTools === searches) {
    const action = isStreaming ? "Searching" : "Searched"
    const text = pluralize(searches, "query", "queries")
    return {
      action,
      details: text,
      detailParts: [
        {
          kind: "text",
          text,
          count: searches,
          unitSuffix: searches === 1 ? " query" : " queries",
        },
      ],
      label: `${action} ${text}`,
    }
  }

  // 4. MCP-only
  if (mcpTools > 0 && totalTools === mcpTools) {
    const action = isStreaming ? "Using" : "Used"
    const text = pluralize(mcpTools, "tool", "tools")
    return {
      action,
      details: text,
      detailParts: [
        {
          kind: "mcpTools",
          text,
          toolCount: mcpTools,
          count: mcpTools,
          unitSuffix: mcpTools === 1 ? " tool" : " tools",
        },
      ],
      label: `${action} ${text}`,
    }
  }

  // 5. Subagent-only
  if (subagents > 0 && totalTools === subagents) {
    const action = isStreaming ? "Running" : "Ran"
    const text = pluralize(subagents, "subagent", "subagents")
    return {
      action,
      details: text,
      detailParts: [
        {
          kind: "text",
          text,
          count: subagents,
          unitSuffix: subagents === 1 ? " subagent" : " subagents",
        },
      ],
      label: `${action} ${text}`,
    }
  }

  // 6. Edit-only
  if (edits > 0 && totalTools === edits) {
    const action = isStreaming ? "Editing" : "Edited"
    const text = pluralize(edits, "file", "files")
    return {
      action,
      details: text,
      detailParts: [
        {
          kind: "file",
          text,
          count: edits,
          unitSuffix: edits === 1 ? " file" : " files",
        },
      ],
      label: `${action} ${text}`,
    }
  }

  // 7. Mixed exploration + MCP + subagent + shell + edit
  const action = isStreaming ? "Exploring" : "Explored"
  const detailParts: StepDetailPart[] = []

  if (directories > 0) {
    detailParts.push({
      kind: "text",
      text: pluralize(directories, "directory", "directories"),
      count: directories,
      unitSuffix: directories === 1 ? " directory" : " directories",
    })
  }
  if (files > 0) {
    detailParts.push({
      kind: "file",
      text: pluralize(files, "file", "files"),
      count: files,
      unitSuffix: files === 1 ? " file" : " files",
    })
  }
  if (searches > 0) {
    detailParts.push({
      kind: "text",
      text: pluralize(searches, "search", "searches"),
      count: searches,
      unitSuffix: searches === 1 ? " search" : " searches",
    })
  }
  if (web > 0) {
    detailParts.push({
      kind: "text",
      text: pluralize(web, "page", "pages"),
      count: web,
      unitSuffix: web === 1 ? " page" : " pages",
    })
  }
  if (mcpTools > 0) {
    detailParts.push({
      kind: "mcpTools",
      text: pluralize(mcpTools, "tool", "tools"),
      toolCount: mcpTools,
      count: mcpTools,
      unitSuffix: mcpTools === 1 ? " tool" : " tools",
    })
  }
  if (subagents > 0) {
    detailParts.push({
      kind: "text",
      text: pluralize(subagents, "subagent", "subagents"),
      count: subagents,
      unitSuffix: subagents === 1 ? " subagent" : " subagents",
    })
  }
  if (commands > 0) {
    const unitPrefix = isStreaming ? "running " : "ran "
    detailParts.push({
      kind: "commands",
      text: `${unitPrefix}${pluralize(commands, "command", "commands")}`,
      commandCount: commands,
      count: commands,
      unitPrefix,
      unitSuffix: commands === 1 ? " command" : " commands",
    })
  }
  if (edits > 0) {
    const unitPrefix = isStreaming ? "editing " : "edited "
    detailParts.push({
      kind: "text",
      text: `${unitPrefix}${pluralize(edits, "file", "files")}`,
      count: edits,
      unitPrefix,
      unitSuffix: edits === 1 ? " file" : " files",
    })
  }

  const details = detailParts.map((part) => part.text).join(", ")
  return {
    action,
    details,
    detailParts,
    label: details ? `${action} ${details}` : action,
  }
}

function countGroupedTools(counts: ExplorationCounts): number {
  return (
    counts.directories +
    counts.files +
    counts.searches +
    counts.web +
    counts.mcpTools +
    counts.commands +
    counts.subagents
  )
}

/**
 * A run of steps that renders as its own rows, with no group header: thinking
 * only, or one shell command. When the run grows into a real group (a tool joins
 * the thinking, a second step joins the command) the same element gains its
 * header, so rows already on screen stay put instead of remounting.
 */
export function isBareStepRun<T extends TranscriptStep>(group: ToolGroupProjection<T>): boolean {
  if (countGroupedTools(group.counts) === 0) return true
  const only = group.items.length === 1 ? group.items[0] : undefined
  return only !== undefined && classifyExplorationTool(only) === "shell"
}

/**
 * Id of the step group that is the newest work of a live turn, if any: the last
 * projected item when it is a group. Its step rows stay listed between steps; it
 * stops being live (and folds) once text, an edit, or the turn's end follows it.
 */
export function findLiveStepGroupId<T extends TranscriptStep>(
  projected: readonly ProjectedTranscriptItem<T>[],
  turnActive: boolean
): string | undefined {
  if (!turnActive) return undefined
  const last = projected[projected.length - 1]
  return last?.kind === "tool_group" ? last.id : undefined
}

/**
 * Whether a step group lists its step rows under the header while collapsed. The
 * newest group of a live turn keeps the list open between steps, so it doesn't
 * fold and re-open around every command; an older group lists them only while one
 * of its own steps still runs. An expanded group shows its full panel instead.
 */
export function shouldShowGroupPreview(opts: {
  isStreaming: boolean
  /** The group is the newest work of a live turn. */
  live: boolean
  /** The user expanded the group (its full step list shows instead). */
  expanded: boolean
  itemCount: number
}): boolean {
  if (opts.expanded || opts.itemCount === 0) return false
  return opts.isStreaming || opts.live
}

/**
 * Header text for a step group.
 * - Tense: present ("Exploring", "running 3 commands") for as long as the group is
 *   the newest work of a live turn, not only while a step runs, so the header
 *   doesn't flip between "Exploring" and "Explored" around every tool call.
 * - While the step rows are listed right under the header, a one-command group
 *   reads "Running 1 command" instead of naming the command the row below shows.
 */
export function resolveGroupHeader<T extends TranscriptStep>(
  group: ToolGroupProjection<T>,
  opts: { live: boolean; previewShowing: boolean }
): StepGroupSummaryDisplay {
  return buildStepGroupSummary(
    group.counts,
    group.isStreaming || opts.live,
    opts.previewShowing ? undefined : group.items
  )
}

export function summarizeExplorationCounts(
  counts: Partial<ExplorationCounts>,
  isStreaming: boolean,
  items?: readonly TranscriptStep[]
): string {
  return buildStepGroupSummary(counts, isStreaming, items).label
}

export function computeExplorationCounts(
  items: readonly TranscriptStep[]
): ExplorationCounts {
  const counts: ExplorationCounts = {
    directories: 0,
    files: 0,
    searches: 0,
    web: 0,
    mcpTools: 0,
    commands: 0,
    subagents: 0,
    edits: 0,
    additions: 0,
    deletions: 0,
    thinking: 0,
  }

  for (const item of items) {
    if (item.kind === "thinking") {
      counts.thinking += 1
      continue
    }
    const category = classifyExplorationTool(item)
    if (category === "directory") counts.directories += 1
    else if (category === "file") counts.files += 1
    else if (category === "search") counts.searches += 1
    else if (category === "web") counts.web += 1
    else if (category === "mcp") counts.mcpTools += 1
    else if (category === "shell") counts.commands += 1
    else if (category === "subagent") counts.subagents += 1
    else if (category === "edit") {
      counts.edits += 1
      counts.additions += item.additions ?? 0
      counts.deletions += item.deletions ?? 0
    }
  }

  return counts
}

/**
 * Group consecutive intermediate steps (`thinking`, `read`, `directory`, `search`,
 * `web`, `mcp`, `shell`, `subagent`) into `tool_group` projections while keeping
 * pure thinking lines standalone for `<ThinkingLine />` and keeping interactive
 * blocks (`approval`, `question`, `plan`, `error`), `text`, `diff`, and `edit`
 * steps in chronological order outside groups.
 */
export function groupTranscriptSteps<T extends TranscriptStep>(
  steps: readonly T[],
  options: {
    /**
     * Emit a run of thinking steps as a `tool_group` too (keyed by its first step),
     * so when a tool call joins the run the same group grows a header instead of
     * the thinking rows remounting inside a new group. Render such a run without a
     * header (`isBareStepRun`).
     */
    thinkingRuns?: boolean
  } = {}
): ProjectedTranscriptItem<T>[] {
  const result: ProjectedTranscriptItem<T>[] = []
  let buffer: T[] = []

  const flush = () => {
    if (buffer.length === 0) return

    const counts = computeExplorationCounts(buffer)
    const groupedToolCount = countGroupedTools(counts)

    // Pure thinking blocks (zero tool calls) stay standalone so <ThinkingLine />
    // renders its dedicated streaming/auto-collapse UX directly.
    if (groupedToolCount === 0 && !options.thinkingRuns) {
      for (const item of buffer) {
        result.push({ kind: "item", item })
      }
      buffer = []
      return
    }

    const isStreaming = buffer.some(
      (item) => item.status === "running" || item.status === "pending"
    )
    const activeSummary = buildStepGroupSummary(counts, true, buffer)
    const completedSummary = buildStepGroupSummary(counts, false, buffer)
    const current = isStreaming ? activeSummary : completedSummary

    result.push({
      kind: "tool_group",
      id: `group:${buffer[0]?.id ?? "empty"}`,
      items: buffer,
      counts,
      isStreaming,
      activeAction: activeSummary.action,
      completedAction: completedSummary.action,
      action: current.action,
      activeDetailParts: activeSummary.detailParts,
      completedDetailParts: completedSummary.detailParts,
      detailParts: current.detailParts,
      activeLabel: activeSummary.label,
      completedLabel: completedSummary.label,
      label: current.label,
    })

    buffer = []
  }

  for (const step of steps) {
    if (isGroupableStep(step)) {
      buffer.push(step)
    } else {
      flush()
      result.push({ kind: "item", item: step })
    }
  }

  flush()
  return result
}
