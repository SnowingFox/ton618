import { describe, expect, test } from "bun:test"
import {
  buildStepGroupSummary,
  classifyExplorationTool,
  findLiveStepGroupId,
  formatShortShellCommand,
  groupTranscriptSteps,
  isBareStepRun,
  resolveGroupHeader,
  shouldShowGroupPreview,
  summarizeExplorationCounts,
  type TranscriptStep,
} from "./step-grouping"

describe("classifyExplorationTool", () => {
  test("classifies read, search, directory, web, mcp, shell, subagent, and edit tools", () => {
    expect(classifyExplorationTool({ id: "1", kind: "tool_call", toolName: "Read" })).toBe("file")
    expect(classifyExplorationTool({ id: "2", kind: "tool_call", toolName: "read_file" })).toBe("file")
    expect(classifyExplorationTool({ id: "3", kind: "tool_call", toolName: "viewFile" })).toBe("file")

    expect(classifyExplorationTool({ id: "4", kind: "tool_call", toolName: "LS" })).toBe("directory")
    expect(classifyExplorationTool({ id: "5", kind: "tool_call", toolName: "Glob" })).toBe("directory")
    expect(classifyExplorationTool({ id: "6", kind: "tool_call", toolName: "list_dir" })).toBe("directory")

    expect(classifyExplorationTool({ id: "7", kind: "tool_call", toolName: "Grep" })).toBe("search")
    expect(classifyExplorationTool({ id: "8", kind: "tool_call", toolName: "codebase_search" })).toBe("search")

    expect(classifyExplorationTool({ id: "9", kind: "tool_call", toolName: "mcp__fs__grepSearch" })).toBe("mcp")
    expect(classifyExplorationTool({ id: "10", kind: "tool_call", toolName: "mcp_linear_list_issues" })).toBe("mcp")

    expect(classifyExplorationTool({ id: "11", kind: "tool_call", toolName: "WebSearch" })).toBe("web")
    expect(classifyExplorationTool({ id: "12", kind: "tool_call", toolName: "web_fetch" })).toBe("web")

    expect(classifyExplorationTool({ id: "13", kind: "tool_call", toolName: "Bash" })).toBe("shell")
    expect(classifyExplorationTool({ id: "14", kind: "tool_call", toolName: "run_terminal_cmd" })).toBe("shell")

    expect(classifyExplorationTool({ id: "15", kind: "tool_call", toolName: "Edit" })).toBe("edit")
    expect(classifyExplorationTool({ id: "16", kind: "tool_call", toolName: "Write" })).toBe("edit")
    expect(classifyExplorationTool({ id: "17", kind: "tool_call", toolName: "apply_patch" })).toBe("edit")

    expect(classifyExplorationTool({ id: "18", kind: "tool_call", toolName: "Agent" })).toBe("subagent")
    expect(classifyExplorationTool({ id: "19", kind: "tool_call", toolName: "Task" })).toBe("subagent")
  })

  test("returns null for unknown tools and non-tool blocks", () => {
    expect(classifyExplorationTool({ id: "1", kind: "tool_call", toolName: "MysteryTool" })).toBeNull()
    expect(classifyExplorationTool({ id: "2", kind: "text" })).toBeNull()
    expect(classifyExplorationTool({ id: "3", kind: "thinking" })).toBeNull()
  })

  test("honors explicit toolCategory override", () => {
    expect(
      classifyExplorationTool({
        id: "1",
        kind: "tool_call",
        toolName: "custom_tool",
        toolCategory: "file",
      })
    ).toBe("file")
    expect(
      classifyExplorationTool({
        id: "2",
        kind: "tool_call",
        toolName: "Read",
        toolCategory: "shell",
      })
    ).toBe("shell")
    expect(
      classifyExplorationTool({
        id: "3",
        kind: "tool_call",
        toolName: "custom_write",
        toolCategory: "write",
      })
    ).toBe("edit")
    expect(
      classifyExplorationTool({
        id: "4",
        kind: "tool_call",
        toolName: "Read",
        toolCategory: "other",
      })
    ).toBeNull()
  })
})

describe("formatShortShellCommand", () => {
  test("strips leading cd boilerplate, joins line continuations, and truncates cleanly", () => {
    expect(formatShortShellCommand("cd /Users/me/repo && git status -s")).toBe("git status -s")
    expect(formatShortShellCommand("cd /Users/me/repo && \\\n  go test ./...")).toBe("go test ./...")
    expect(formatShortShellCommand("# comment line\nbun test\necho done")).toBe("bun test")
    expect(formatShortShellCommand("bun test\necho done")).toBe("bun test")
    expect(formatShortShellCommand("   ")).toBeUndefined()
  })
})

describe("summarizeExplorationCounts", () => {
  test("formats active and completed multi-category labels with proper plurals", () => {
    const counts = { directories: 2, files: 3, searches: 2, web: 0, thinking: 1 }
    expect(summarizeExplorationCounts(counts, true)).toBe(
      "Exploring 2 directories, 3 files, 2 searches"
    )
    expect(summarizeExplorationCounts(counts, false)).toBe(
      "Explored 2 directories, 3 files, 2 searches"
    )
  })

  test("formats mixed exploration, MCP, and shell groups cleanly", () => {
    const counts = {
      directories: 0,
      files: 6,
      searches: 8,
      web: 0,
      mcpTools: 5,
      commands: 22,
      subagents: 0,
      edits: 0,
      additions: 0,
      deletions: 0,
      thinking: 2,
    }
    const summary = buildStepGroupSummary(counts, false)
    expect(summary.action).toBe("Explored")
    expect(summary.label).toBe("Explored 6 files, 8 searches, 5 tools, ran 22 commands")
    expect(summary.detailParts).toEqual([
      { kind: "file", text: "6 files", count: 6, unitSuffix: " files" },
      { kind: "text", text: "8 searches", count: 8, unitSuffix: " searches" },
      { kind: "mcpTools", text: "5 tools", toolCount: 5, count: 5, unitSuffix: " tools" },
      {
        kind: "commands",
        text: "ran 22 commands",
        commandCount: 22,
        count: 22,
        unitPrefix: "ran ",
        unitSuffix: " commands",
      },
    ])
  })

  test("formats shell-only groups cleanly", () => {
    expect(summarizeExplorationCounts({ commands: 1 }, true)).toBe("Running 1 command")
    expect(summarizeExplorationCounts({ commands: 1 }, false)).toBe("Ran 1 command")
    expect(summarizeExplorationCounts({ commands: 3 }, false)).toBe("Ran 3 commands")
  })

  test("uses singular forms for counts of 1", () => {
    const counts = { directories: 1, files: 1, searches: 1, web: 1, thinking: 0 }
    expect(summarizeExplorationCounts(counts, false)).toBe(
      "Explored 1 directory, 1 file, 1 search, 1 page"
    )
  })

  test("uses natural phrasing for search-only groups", () => {
    const counts = { directories: 0, files: 0, searches: 2, web: 0, thinking: 0 }
    expect(summarizeExplorationCounts(counts, true)).toBe("Searching 2 queries")
    expect(summarizeExplorationCounts(counts, false)).toBe("Searched 2 queries")
  })
})

describe("groupTranscriptSteps", () => {
  test("groups consecutive thinking, exploration, MCP, and shell calls into a single tool_group", () => {
    const steps: TranscriptStep[] = [
      { id: "t1", kind: "thinking", content: "Inspecting project", status: "completed" },
      { id: "d1", kind: "tool_call", toolName: "LS", title: "packages/", status: "completed" },
      { id: "d2", kind: "tool_call", toolName: "Glob", title: "**/*.tsx", status: "completed" },
      { id: "f1", kind: "tool_call", toolName: "Read", title: "index.ts", status: "completed" },
      { id: "f2", kind: "tool_call", toolName: "Read", title: "app.tsx", status: "completed" },
      { id: "f3", kind: "tool_call", toolName: "Read", title: "styles.css", status: "completed" },
      { id: "s1", kind: "tool_call", toolName: "Grep", title: "BayerDither", status: "completed" },
      { id: "s2", kind: "tool_call", toolName: "Grep", title: "EffortSlider", status: "completed" },
      { id: "mcp1", kind: "tool_call", toolName: "mcp__github__get_pr", title: "PR #42", status: "completed" },
      { id: "sh1", kind: "tool_call", toolName: "Bash", title: "bun test", status: "completed" },
      { id: "m1", kind: "text", content: "Here is what I found.", status: "completed" },
    ]

    const projected = groupTranscriptSteps(steps)
    expect(projected).toHaveLength(2)

    const group = projected[0]
    expect(group?.kind).toBe("tool_group")
    if (group?.kind === "tool_group") {
      expect(group.items).toHaveLength(10)
      expect(group.isStreaming).toBe(false)
      expect(group.label).toBe(
        "Explored 2 directories, 3 files, 2 searches, 1 tool, ran 1 command"
      )
      expect(group.counts).toEqual({
        directories: 2,
        files: 3,
        searches: 2,
        web: 0,
        mcpTools: 1,
        commands: 1,
        subagents: 0,
        edits: 0,
        additions: 0,
        deletions: 0,
        thinking: 1,
      })
    }

    expect(projected[1]).toEqual({ kind: "item", item: steps[10]! })
  })

  test("formats a single-command shell-only group with short command summary", () => {
    const steps: TranscriptStep[] = [
      { id: "b1", kind: "tool_call", toolName: "Bash", title: "git status", status: "completed" },
    ]
    const projected = groupTranscriptSteps(steps)
    expect(projected).toHaveLength(1)
    const group = projected[0]
    expect(group?.kind).toBe("tool_group")
    if (group?.kind === "tool_group") {
      expect(group.label).toBe("Ran git status")
      expect(group.activeLabel).toBe("Running git status")
    }
  })

  test("marks tool_group as streaming while any step is running or pending", () => {
    const steps: TranscriptStep[] = [
      { id: "f1", kind: "tool_call", toolName: "Read", title: "a.ts", status: "completed" },
      { id: "f2", kind: "tool_call", toolName: "Read", title: "b.ts", status: "completed" },
      { id: "f3", kind: "tool_call", toolName: "Read", title: "c.ts", status: "running" },
    ]

    const projected = groupTranscriptSteps(steps)
    expect(projected).toHaveLength(1)
    const group = projected[0]
    expect(group?.kind).toBe("tool_group")
    if (group?.kind === "tool_group") {
      expect(group.isStreaming).toBe(true)
      expect(group.label).toBe("Exploring 3 files")
    }
  })

  test("keeps standalone thinking steps ungrouped when no tools are adjacent", () => {
    const steps: TranscriptStep[] = [
      { id: "t1", kind: "thinking", content: "Planning reply", status: "completed" },
      { id: "m1", kind: "text", content: "Done!", status: "completed" },
    ]

    const projected = groupTranscriptSteps(steps)
    expect(projected).toHaveLength(2)
    expect(projected[0]).toEqual({ kind: "item", item: steps[0]! })
    expect(projected[1]).toEqual({ kind: "item", item: steps[1]! })
  })

  test("splits groups around edits, text, diffs, and interactive blocks while folding shell into groups", () => {
    const steps: TranscriptStep[] = [
      { id: "f1", kind: "tool_call", toolName: "Read", status: "completed" },
      { id: "e1", kind: "tool_call", toolName: "Edit", status: "completed" },
      { id: "b1", kind: "tool_call", toolName: "Bash", title: "bun test", status: "completed" },
      { id: "t1", kind: "thinking", status: "completed" },
      { id: "s1", kind: "tool_call", toolName: "Grep", status: "completed" },
      { id: "a1", kind: "approval", status: "pending" },
      { id: "w1", kind: "tool_call", toolName: "WebFetch", status: "running" },
    ]

    const projected = groupTranscriptSteps(steps)
    expect(projected.map((p) => p.kind)).toEqual([
      "tool_group", // f1
      "item", // e1 (Edit stays outside group)
      "tool_group", // b1 + t1 + s1 folded cleanly
      "item", // a1 (approval)
      "tool_group", // w1
    ])
  })

  test("handles empty transcript cleanly", () => {
    expect(groupTranscriptSteps([])).toEqual([])
  })
})

describe("isBareStepRun", () => {
  test("a lone shell command and a thinking-only run render as plain rows", () => {
    const lone = groupTranscriptSteps([
      { id: "b1", kind: "tool_call", toolName: "Bash", title: "git status", status: "running" },
    ])[0]
    if (lone?.kind !== "tool_group") throw new Error("expected a tool group")
    expect(isBareStepRun(lone)).toBe(true)

    const thinking = groupTranscriptSteps(
      [{ id: "t1", kind: "thinking", content: "Hmm", status: "running" }],
      { thinkingRuns: true }
    )[0]
    if (thinking?.kind !== "tool_group") throw new Error("expected a thinking run")
    expect(isBareStepRun(thinking)).toBe(true)
  })

  test("a run with a non-shell tool or a second step gets a header", () => {
    const runs: TranscriptStep[][] = [
      [{ id: "f1", kind: "tool_call", toolName: "Read", status: "running" }],
      [
        { id: "b1", kind: "tool_call", toolName: "Bash", title: "ls", status: "completed" },
        { id: "b2", kind: "tool_call", toolName: "Bash", title: "pwd", status: "running" },
      ],
      [
        { id: "t1", kind: "thinking", content: "Hmm", status: "completed" },
        { id: "b1", kind: "tool_call", toolName: "Bash", title: "ls", status: "running" },
      ],
    ]
    for (const steps of runs) {
      const group = groupTranscriptSteps(steps)[0]
      if (group?.kind !== "tool_group") throw new Error("expected a tool group")
      expect(isBareStepRun(group)).toBe(false)
    }
  })
})

describe("groupTranscriptSteps thinkingRuns", () => {
  test("a thinking run keeps the id of the group it grows into", () => {
    const thinking: TranscriptStep = { id: "t1", kind: "thinking", content: "Hmm", status: "completed" }
    const before = groupTranscriptSteps([thinking], { thinkingRuns: true })
    const after = groupTranscriptSteps(
      [thinking, { id: "b1", kind: "tool_call", toolName: "Bash", title: "ls", status: "running" }],
      { thinkingRuns: true }
    )
    expect(before[0]?.kind).toBe("tool_group")
    expect(after).toHaveLength(1)
    expect(before[0]?.kind === "tool_group" && before[0].id).toBe("group:t1")
    expect(after[0]?.kind === "tool_group" && after[0].id).toBe("group:t1")
  })

  test("without the option thinking stays standalone", () => {
    const thinking: TranscriptStep = { id: "t1", kind: "thinking", content: "Hmm", status: "completed" }
    expect(groupTranscriptSteps([thinking])).toEqual([{ kind: "item", item: thinking }])
  })
})

describe("resolveGroupHeader", () => {
  const thinkingThenCommand: TranscriptStep[] = [
    { id: "t1", kind: "thinking", content: "Checking config", status: "completed" },
    { id: "b1", kind: "tool_call", toolName: "Bash", title: "git show HEAD:config.go", status: "running" },
  ]

  test("names the lone command when the step rows are hidden", () => {
    const group = groupTranscriptSteps(thinkingThenCommand)[0]
    if (group?.kind !== "tool_group") throw new Error("expected a tool group")
    expect(resolveGroupHeader(group, { live: true, previewShowing: false }).label).toBe(
      "Running git show HEAD:config.go"
    )
  })

  test("counts instead of repeating the command row listed right below", () => {
    const group = groupTranscriptSteps(thinkingThenCommand)[0]
    if (group?.kind !== "tool_group") throw new Error("expected a tool group")
    const header = resolveGroupHeader(group, { live: true, previewShowing: true })
    expect(header.label).toBe("Running 1 command")
    expect(header.detailParts[0]?.count).toBe(1)
  })

  test("stays in the present tense between steps while the group is the live one", () => {
    const group = groupTranscriptSteps([
      { id: "f1", kind: "tool_call", toolName: "Read", status: "completed" },
      { id: "b1", kind: "tool_call", toolName: "Bash", title: "ls", status: "completed" },
    ])[0]
    if (group?.kind !== "tool_group") throw new Error("expected a tool group")
    expect(group.isStreaming).toBe(false)
    expect(resolveGroupHeader(group, { live: true, previewShowing: true }).label).toBe(
      "Exploring 1 file, running 1 command"
    )
    expect(resolveGroupHeader(group, { live: false, previewShowing: false }).label).toBe(
      "Explored 1 file, ran 1 command"
    )
  })
})

describe("shouldShowGroupPreview", () => {
  const base = { isStreaming: false, live: false, expanded: false, itemCount: 3 }

  test("the newest group of a live turn stays open between steps", () => {
    expect(shouldShowGroupPreview({ ...base, live: true })).toBe(true)
  })

  test("an older group lists its steps only while one of them runs", () => {
    expect(shouldShowGroupPreview(base)).toBe(false)
    expect(shouldShowGroupPreview({ ...base, isStreaming: true })).toBe(true)
  })

  test("an expanded or empty group has no preview", () => {
    expect(shouldShowGroupPreview({ ...base, live: true, expanded: true })).toBe(false)
    expect(shouldShowGroupPreview({ ...base, live: true, itemCount: 0 })).toBe(false)
  })
})

describe("findLiveStepGroupId", () => {
  const read: TranscriptStep = { id: "f1", kind: "tool_call", toolName: "Read", status: "completed" }
  const text: TranscriptStep = { id: "m1", kind: "text", content: "Next, the config.", status: "completed" }
  const bash: TranscriptStep = { id: "b1", kind: "tool_call", toolName: "Bash", title: "ls", status: "running" }

  test("the trailing group of a live turn is the live one", () => {
    expect(findLiveStepGroupId(groupTranscriptSteps([read, text, bash]), true)).toBe("group:b1")
  })

  test("a group followed by text is settled, and nothing is live once the turn ends", () => {
    expect(findLiveStepGroupId(groupTranscriptSteps([read, text]), true)).toBeUndefined()
    expect(findLiveStepGroupId(groupTranscriptSteps([read, text, bash]), false)).toBeUndefined()
  })
})
