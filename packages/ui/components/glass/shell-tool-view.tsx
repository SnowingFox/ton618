"use client"

import * as React from "react"
import { Check, ChevronDown, ChevronUp, Copy, Terminal } from "lucide-react"

import { cn } from "../../lib/utils"
import { copyText } from "../../lib/clipboard"
import { CollapsibleStep } from "./collapsible-step"
import { SpinningLoader } from "./spinning-loader"
import { formatShortShellCommand } from "./step-grouping"
import { ToolCallCard } from "./tool-call-card"

export interface ShellToolViewProps {
  command: string
  /** Optional working directory hint shown beside command. */
  cwd?: string
  output?: string
  status?: "running" | "completed" | "error" | "cancelled"
  exitCode?: number | null
  /** Display density: `"compact"` (borderless single line, default) or `"card"`. */
  variant?: "compact" | "card"
  defaultExpanded?: boolean
  className?: string
}

type CommandTokenKind =
  | "cmd"
  | "subcmd"
  | "flag"
  | "env"
  | "string"
  | "path"
  | "operator"
  | "comment"
  | "arg"
  | "space"

interface CommandToken {
  text: string
  kind: CommandTokenKind
}

const SUBCOMMAND_CLIS = new Set([
  "git",
  "go",
  "bun",
  "bunx",
  "npm",
  "npx",
  "pnpm",
  "yarn",
  "cargo",
  "docker",
  "kubectl",
  "gh",
  "ton",
  "orca",
  "make",
  "brew",
  "pip",
  "uv",
  "python",
  "python3",
  "node",
  "deno",
  "systemctl",
  "launchctl",
  "tmux",
  "psql",
])

const WRAPPER_CMDS = new Set(["sudo", "env", "nohup", "time", "exec", "command", "xargs"])

const ENV_ASSIGN_RE = /^[A-Za-z_][A-Za-z0-9_]*=/
const VAR_REF_RE = /^\$(?:[A-Za-z_][A-Za-z0-9_]*|\{[^}]+\}|[0-9?*#@!$-])$/
const PATH_LIKE_RE = /^(?:~\/|\.\.?\/|\/|[A-Za-z0-9_.-]+\/[A-Za-z0-9_./@*+-]*)/

function tokenizeCommandLine(line: string): CommandToken[] {
  const tokens: CommandToken[] = []
  const regex =
    /(\s+|#[^\n]*|"[^"]*"|'[^']*'|&&|\|\||>>|<<|2>&1|2>|[|;<>]|[^\s|;&<>]+)/g
  let match: RegExpExecArray | null
  let expectCommand = true
  let expectSubcommand = false

  while ((match = regex.exec(line)) !== null) {
    const text = match[0]
    if (/^\s+$/.test(text)) {
      tokens.push({ text, kind: "space" })
      continue
    }
    if (text.startsWith("#")) {
      tokens.push({ text, kind: "comment" })
      continue
    }
    if (
      text === "&&" ||
      text === "||" ||
      text === "|" ||
      text === ";" ||
      text === ">" ||
      text === ">>" ||
      text === "<" ||
      text === "<<" ||
      text === "2>" ||
      text === "2>&1"
    ) {
      tokens.push({ text, kind: "operator" })
      if (text === "&&" || text === "||" || text === "|" || text === ";") {
        expectCommand = true
        expectSubcommand = false
      }
      continue
    }
    if (
      (text.startsWith('"') && text.endsWith('"') && text.length >= 2) ||
      (text.startsWith("'") && text.endsWith("'") && text.length >= 2)
    ) {
      tokens.push({ text, kind: "string" })
      expectCommand = false
      expectSubcommand = false
      continue
    }
    if (expectCommand) {
      if (ENV_ASSIGN_RE.test(text)) {
        tokens.push({ text, kind: "env" })
        continue
      }
      tokens.push({ text, kind: "cmd" })
      if (WRAPPER_CMDS.has(text)) {
        expectCommand = true
        expectSubcommand = false
      } else {
        expectCommand = false
        expectSubcommand = SUBCOMMAND_CLIS.has(text)
      }
      continue
    }
    if (text.startsWith("-")) {
      tokens.push({ text, kind: "flag" })
      continue
    }
    if (expectSubcommand) {
      expectSubcommand = false
      if (!PATH_LIKE_RE.test(text) && !VAR_REF_RE.test(text)) {
        tokens.push({ text, kind: "subcmd" })
        continue
      }
    }
    if (VAR_REF_RE.test(text) || ENV_ASSIGN_RE.test(text)) {
      tokens.push({ text, kind: "env" })
    } else if (PATH_LIKE_RE.test(text)) {
      tokens.push({ text, kind: "path" })
    } else {
      tokens.push({ text, kind: "arg" })
    }
  }

  return tokens
}

function commandTokenClass(kind: CommandTokenKind, subtle = false): string | undefined {
  switch (kind) {
    case "cmd":
      return subtle
        ? "font-medium text-sky-700/90 dark:text-sky-300/90"
        : "font-medium text-sky-700 dark:text-sky-300"
    case "subcmd":
      return subtle
        ? "text-indigo-700/85 dark:text-indigo-300/85"
        : "text-indigo-700 dark:text-indigo-300"
    case "flag":
      return subtle
        ? "text-violet-700/85 dark:text-violet-300/85"
        : "text-violet-700 dark:text-violet-300"
    case "env":
      return subtle
        ? "text-amber-700/85 dark:text-amber-300/85"
        : "text-amber-700 dark:text-amber-300"
    case "string":
      return subtle
        ? "text-emerald-700/85 dark:text-emerald-300/85"
        : "text-emerald-700 dark:text-emerald-300"
    case "path":
      return subtle
        ? "text-teal-700/85 dark:text-teal-300/85"
        : "text-teal-700 dark:text-teal-300"
    case "operator":
      return "font-medium text-amber-600/90 dark:text-amber-400/90"
    case "comment":
      return "italic text-muted-foreground-3"
    case "arg":
      return subtle ? "text-muted-foreground-1" : "text-foreground/85"
    case "space":
      return undefined
  }
}

function TokenizedCommand({
  command,
  multiline = false,
  subtle = false,
  className,
}: {
  command: string
  multiline?: boolean
  subtle?: boolean
  className?: string
}): React.JSX.Element {
  const lines = React.useMemo(() => {
    const raw = multiline ? command.split(/\r?\n/) : [command]
    return raw.map(tokenizeCommandLine)
  }, [command, multiline])

  return (
    <code
      className={cn(
        "min-w-0 font-mono text-[12px]",
        multiline
          ? "block flex-1 leading-[18px] whitespace-pre-wrap break-words"
          : "inline whitespace-nowrap",
        className
      )}
    >
      {lines.map((tokens, lineIdx) => (
        <React.Fragment key={lineIdx}>
          {lineIdx > 0 && "\n"}
          {tokens.map((tok, i) => (
            <span key={i} className={commandTokenClass(tok.kind, subtle)}>
              {tok.text}
            </span>
          ))}
        </React.Fragment>
      ))}
    </code>
  )
}

// ---------------------------------------------------------------------------
// Terminal output coloring (ANSI SGR + lightweight semantic fallback)
// ---------------------------------------------------------------------------

// eslint-disable-next-line no-control-regex
const ANSI_DETECT_RE = /\x1b\[[0-9;]*m/
// eslint-disable-next-line no-control-regex
const ANSI_SPLIT_RE = /(\x1b\[[0-9;]*[A-Za-z])/g

const ANSI_FG_CLASSES: Record<number, string> = {
  30: "text-muted-foreground-2",
  31: "text-destructive",
  32: "text-emerald-600 dark:text-emerald-400",
  33: "text-amber-600 dark:text-amber-400",
  34: "text-sky-600 dark:text-sky-400",
  35: "text-violet-600 dark:text-violet-400",
  36: "text-teal-600 dark:text-teal-400",
  37: "text-foreground/85",
  90: "text-muted-foreground-3",
  91: "text-destructive",
  92: "text-emerald-600 dark:text-emerald-400",
  93: "text-amber-500 dark:text-amber-300",
  94: "text-sky-600 dark:text-sky-300",
  95: "text-violet-600 dark:text-violet-300",
  96: "text-teal-600 dark:text-teal-300",
  97: "text-foreground",
}

interface AnsiSpan {
  text: string
  fgClass?: string
  bold?: boolean
  dim?: boolean
}

function parseAnsiText(text: string): AnsiSpan[] {
  const parts = text.split(ANSI_SPLIT_RE)
  const spans: AnsiSpan[] = []
  let fgClass: string | undefined
  let bold = false
  let dim = false

  for (const part of parts) {
    if (!part) continue
    if (part.startsWith("\x1b[")) {
      if (!part.endsWith("m")) continue
      const codes = part
        .slice(2, -1)
        .split(";")
        .map((c) => (c === "" ? 0 : Number(c)))
      for (const code of codes) {
        if (code === 0) {
          fgClass = undefined
          bold = false
          dim = false
        } else if (code === 1) {
          bold = true
        } else if (code === 2) {
          dim = true
        } else if (code === 22) {
          bold = false
          dim = false
        } else if (code === 39) {
          fgClass = undefined
        } else if (code in ANSI_FG_CLASSES) {
          fgClass = ANSI_FG_CLASSES[code]
        }
      }
      continue
    }
    spans.push({ text: part, fgClass, bold, dim })
  }
  return spans
}

const GO_TEST_LINE_RE = /^(\s*)(ok|FAIL|\?)(\s+)(\S+)(\s+)(.*)$/
const SEMANTIC_INLINE_RE =
  /(\b(?:PASS|PASSED|OK|SUCCEEDED)\b|\b(?:FAIL|FAILED|ERROR|ERR!|FATAL|PANIC)\b|\b(?:WARN|WARNING|SKIP|SKIPPED)\b|\(cached\)|\[no test files\]|\b\d+(?:\.\d+)?(?:ms|µs|ns|s)\b|(?:[A-Za-z0-9_./-]+\.[A-Za-z]{1,6}:\d+(?::\d+)?))/g

function renderSemanticInline(text: string): React.ReactNode {
  const parts = text.split(SEMANTIC_INLINE_RE)
  if (parts.length === 1) return text
  return parts.map((part, idx) => {
    if (!part) return null
    if (/^(?:PASS|PASSED|OK|SUCCEEDED)$/.test(part)) {
      return (
        <span key={idx} className="font-medium text-emerald-600 dark:text-emerald-400">
          {part}
        </span>
      )
    }
    if (/^(?:FAIL|FAILED|ERROR|ERR!|FATAL|PANIC)$/.test(part)) {
      return (
        <span key={idx} className="font-medium text-destructive">
          {part}
        </span>
      )
    }
    if (/^(?:WARN|WARNING|SKIP|SKIPPED)$/.test(part)) {
      return (
        <span key={idx} className="font-medium text-amber-600 dark:text-amber-400">
          {part}
        </span>
      )
    }
    if (part === "(cached)" || part === "[no test files]") {
      return (
        <span key={idx} className="text-muted-foreground-3">
          {part}
        </span>
      )
    }
    if (/^\d+(?:\.\d+)?(?:ms|µs|ns|s)$/.test(part)) {
      return (
        <span key={idx} className="text-sky-700/75 tabular-nums dark:text-sky-400/75">
          {part}
        </span>
      )
    }
    if (/^[A-Za-z0-9_./-]+\.[A-Za-z]{1,6}:\d+(?::\d+)?$/.test(part)) {
      return (
        <span key={idx} className="text-sky-700 dark:text-sky-400">
          {part}
        </span>
      )
    }
    return <React.Fragment key={idx}>{part}</React.Fragment>
  })
}

function renderSemanticLine(line: string, index: number): React.JSX.Element {
  // Go test summary rows: `ok  github.com/...  2.350s` / `?  pkg  [no test files]` / `FAIL  pkg  1.2s`
  const goMatch = GO_TEST_LINE_RE.exec(line)
  if (goMatch) {
    const [, indent, status, gap1, pkg, gap2, rest] = goMatch
    const statusClass =
      status === "ok"
        ? "font-medium text-emerald-600 dark:text-emerald-400"
        : status === "FAIL"
          ? "font-medium text-destructive"
          : "font-medium text-amber-600 dark:text-amber-400"
    return (
      <span
        key={index}
        className={cn(
          "block",
          status === "FAIL" && "-mx-1 rounded-xs bg-destructive-soft/25 px-1"
        )}
      >
        {indent}
        <span className={statusClass}>{status}</span>
        {gap1}
        <span className={status === "?" ? "text-muted-foreground-2" : "text-foreground/85"}>
          {pkg}
        </span>
        {gap2}
        <span className="text-muted-foreground-2">{renderSemanticInline(rest ?? "")}</span>
      </span>
    )
  }

  // Diff output inside shell commands (`git diff`, `git show`)
  if (line.startsWith("@@ ") && line.includes(" @@")) {
    return (
      <span key={index} className="block text-sky-700/85 dark:text-sky-300/85">
        {line}
      </span>
    )
  }
  if (line.startsWith("+") && !line.startsWith("+++")) {
    return (
      <span key={index} className="block text-diff-add">
        {line}
      </span>
    )
  }
  if (line.startsWith("-") && !line.startsWith("---")) {
    return (
      <span key={index} className="block text-diff-del">
        {line}
      </span>
    )
  }

  // Pass / fail summary lines (bun test, vitest, jest, pytest, compiler errors)
  const trimmed = line.trimStart()
  if (/^(?:---\s*FAIL:|FAIL\b|fatal:|panic:|error:|Error:|✗|✘|×\s)/.test(trimmed)) {
    return (
      <span
        key={index}
        className="-mx-1 block rounded-xs bg-destructive-soft/20 px-1 text-destructive"
      >
        {line}
      </span>
    )
  }
  if (/^(?:---\s*PASS:|PASS\b|✓|✔|\d+\s+pass\b)/.test(trimmed)) {
    return (
      <span key={index} className="block text-emerald-700 dark:text-emerald-400">
        {line}
      </span>
    )
  }
  if (/^(?:warning:|WARN\b|WARNING\b|0\s+fail\b)/.test(trimmed)) {
    return (
      <span
        key={index}
        className={cn(
          "block",
          trimmed.startsWith("0 fail")
            ? "text-muted-foreground-2"
            : "text-amber-700 dark:text-amber-400"
        )}
      >
        {line}
      </span>
    )
  }

  return (
    <span key={index} className="block">
      {renderSemanticInline(line)}
    </span>
  )
}

const MAX_COLORED_LINES = 450

function ShellOutputBody({ output }: { output: string }): React.JSX.Element {
  const rendered = React.useMemo(() => {
    if (ANSI_DETECT_RE.test(output)) {
      const spans = parseAnsiText(output)
      return spans.map((span, idx) => (
        <span
          key={idx}
          className={cn(span.fgClass, span.bold && "font-semibold", span.dim && "opacity-65")}
        >
          {span.text}
        </span>
      ))
    }
    const lines = output.split("\n")
    if (lines.length > MAX_COLORED_LINES) {
      const head = lines.slice(0, lines.length - MAX_COLORED_LINES).join("\n")
      const tail = lines.slice(lines.length - MAX_COLORED_LINES)
      return (
        <>
          <span className="block">{head}</span>
          {tail.map((line, i) => renderSemanticLine(line, i))}
        </>
      )
    }
    return lines.map((line, i) => renderSemanticLine(line, i))
  }, [output])

  return <>{rendered}</>
}

/**
 * Shell command view (`ShellToolView`):
 * - Default `variant="compact"`: borderless single line (`Ran <short cmd>` / `Running <short cmd>`)
 *   with syntax-tinted command preview, reveal-on-hover disclosure chevron, and clean
 *   color-highlighted terminal drawer on click.
 * - `variant="card"`: restrained hairline card with syntax-highlighted command header and
 *   5-line top-faded preview scrolled to tail.
 */
export function ShellToolView({
  command,
  cwd,
  output,
  status = "completed",
  exitCode,
  variant = "compact",
  defaultExpanded = false,
  className,
}: ShellToolViewProps): React.JSX.Element {
  const [expanded, setExpanded] = React.useState(defaultExpanded)
  const [copied, setCopied] = React.useState(false)
  const outputRef = React.useRef<HTMLPreElement>(null)

  const shortCommand = React.useMemo(
    () => formatShortShellCommand(command, 60) ?? command.trim(),
    [command]
  )
  const trimmedOutput = output?.replace(/\n$/, "") ?? ""
  const hasOutput = trimmedOutput.length > 0
  const isRunning = status === "running"
  const isError =
    status === "error" || (exitCode !== undefined && exitCode !== null && exitCode !== 0)
  const isMultiline = command.includes("\n")

  // Keep preview pinned to latest terminal lines
  React.useEffect(() => {
    if (outputRef.current) {
      outputRef.current.scrollTop = outputRef.current.scrollHeight
    }
  }, [trimmedOutput, expanded])

  const handleCopy = React.useCallback(async () => {
    if (await copyText(command)) {
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1800)
    }
  }, [command])

  const promptColor = isError
    ? "text-destructive"
    : isRunning
      ? "text-sky-600 dark:text-sky-400"
      : "text-emerald-600 dark:text-emerald-400"

  if (variant === "compact") {
    const trailingStatus =
      !isRunning && isError ? (
        <span className="inline-flex items-center gap-1 rounded-full bg-destructive-soft/55 px-1.5 py-px font-mono text-[10.5px] font-medium text-destructive">
          <span className="size-1.5 rounded-full bg-destructive" />
          <span>
            {exitCode !== undefined && exitCode !== null && exitCode !== 0
              ? `exit ${exitCode}`
              : "failed"}
          </span>
        </span>
      ) : status === "cancelled" ? (
        <span className="text-[11px] text-muted-foreground-3">cancelled</span>
      ) : undefined

    return (
      <div data-slot="shell-tool-compact" className={cn("flex flex-col", className)}>
        <CollapsibleStep
          action={isRunning ? "Running" : "Ran"}
          details={
            isRunning ? (
              <span className="font-mono text-[12px] text-muted-foreground-2">
                {shortCommand}
              </span>
            ) : (
              <TokenizedCommand command={shortCommand} subtle />
            )
          }
          loading={isRunning}
          shimmerDetails={isRunning}
          tone="secondary"
          trailing={trailingStatus}
          open={expanded}
          onOpenChange={setExpanded}
        >
          <div className="group/shell-panel relative overflow-hidden rounded-[10px] border-[0.5px] border-border-2/80 bg-card font-mono text-[12px] shadow-[var(--sh-plate)]">
            <div
              className={cn(
                "flex items-start justify-between gap-2 bg-section/60 px-3 py-2",
                hasOutput && "border-b-[0.5px] border-border-1"
              )}
            >
              <div className="flex min-w-0 flex-1 items-start gap-2">
                <span
                  aria-hidden="true"
                  className={cn("leading-[18px] font-semibold select-none", promptColor)}
                >
                  $
                </span>
                <TokenizedCommand
                  command={command}
                  multiline={isMultiline}
                  className={!isMultiline ? "overflow-x-auto leading-[18px] no-scrollbar" : undefined}
                />
              </div>

              <div className="flex shrink-0 items-center gap-1.5 pt-px">
                {cwd && (
                  <span className="hidden max-w-36 truncate rounded-sm bg-secondary/70 px-1.5 py-px text-[10.5px] text-muted-foreground-2 sm:inline">
                    {cwd}
                  </span>
                )}
                {!isRunning && isError && (
                  <span className="rounded-sm bg-destructive-soft/60 px-1.5 py-px text-[10.5px] font-medium text-destructive tabular-nums">
                    {exitCode !== undefined && exitCode !== null && exitCode !== 0
                      ? `exit ${exitCode}`
                      : "failed"}
                  </span>
                )}
                <button
                  type="button"
                  onClick={handleCopy}
                  aria-label="Copy command"
                  className="inline-flex size-5 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 opacity-0 outline-none transition-[opacity,color,background-color] group-hover/shell-panel:opacity-100 hover:bg-secondary hover:text-foreground focus-visible:opacity-100 focus-visible:ring-1 focus-visible:ring-ring/40"
                >
                  {copied ? (
                    <Check className="size-3 text-success" />
                  ) : (
                    <Copy className="size-3" />
                  )}
                </button>
              </div>
            </div>

            {hasOutput && (
              <pre
                ref={outputRef}
                data-slot="shell-output"
                style={{ fontFamily: "var(--font-terminal)" }}
                className="max-h-[340px] overflow-y-auto px-3 py-2 text-[11.5px] leading-[17.5px] whitespace-pre-wrap break-all text-foreground/80"
              >
                <ShellOutputBody output={trimmedOutput} />
              </pre>
            )}
          </div>
        </CollapsibleStep>
      </div>
    )
  }

  // Polished card variant (soft hairline border, zero harsh error box borders)
  const header = (
    <>
      <div className="flex min-w-0 flex-1 items-center gap-2">
        {isRunning ? (
          <SpinningLoader size={13} className="shrink-0 text-sky-600 dark:text-sky-400" />
        ) : (
          <Terminal className={cn("size-3.5 shrink-0", promptColor)} />
        )}
        <TokenizedCommand
          command={command}
          className="flex-1 overflow-x-auto no-scrollbar"
        />
        {cwd && (
          <span className="hidden max-w-36 shrink-0 truncate font-mono text-micro text-muted-foreground-3 sm:inline">
            {cwd}
          </span>
        )}
      </div>

      <div className="flex shrink-0 items-center gap-1.5">
        {!isRunning && isError && (
          <span
            data-slot="shell-exit-pill"
            className="inline-flex items-center gap-1 rounded-full bg-destructive-soft/55 px-1.5 py-px font-mono text-[10.5px] font-medium text-destructive tabular-nums"
          >
            <span className="size-1.5 rounded-full bg-destructive" />
            <span>
              {exitCode !== undefined && exitCode !== null && exitCode !== 0
                ? `exit ${exitCode}`
                : "failed"}
            </span>
          </span>
        )}

        {status === "cancelled" && (
          <span className="text-[11px] text-muted-foreground-3">cancelled</span>
        )}

        <button
          type="button"
          onClick={handleCopy}
          aria-label="Copy command"
          className="inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 opacity-0 outline-none transition-[opacity,background-color,color] group-hover/tool-card:opacity-100 hover:bg-secondary hover:text-foreground focus-visible:opacity-100 focus-visible:ring-1 focus-visible:ring-ring/40"
        >
          {copied ? (
            <Check className="size-3.5 text-success" />
          ) : (
            <Copy className="size-3.5" />
          )}
        </button>

        {hasOutput && (
          <button
            type="button"
            onClick={() => setExpanded((prev) => !prev)}
            aria-label={expanded ? "Collapse output" : "Expand output"}
            className="inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 opacity-0 outline-none transition-[opacity,background-color,color] group-hover/tool-card:opacity-100 hover:bg-secondary hover:text-foreground focus-visible:opacity-100 focus-visible:ring-1 focus-visible:ring-ring/40"
          >
            {expanded ? (
              <ChevronUp className="size-3.5" />
            ) : (
              <ChevronDown className="size-3.5" />
            )}
          </button>
        )}
      </div>
    </>
  )

  return (
    <ToolCallCard
      header={header}
      isStreaming={isRunning}
      expanded={expanded}
      onExpandedChange={setExpanded}
      collapsedMaxHeight={96}
      className={className}
    >
      {hasOutput ? (
        <pre
          ref={outputRef}
          data-slot="shell-output"
          style={{ fontFamily: "var(--font-terminal)" }}
          className={cn(
            "px-3 py-2 text-[12px] leading-[18px] whitespace-pre-wrap break-all text-foreground/80",
            expanded
              ? "max-h-[480px] overflow-y-auto"
              : "glass-step-preview-mask no-scrollbar max-h-[96px] overflow-y-hidden"
          )}
        >
          <ShellOutputBody output={trimmedOutput} />
        </pre>
      ) : undefined}
    </ToolCallCard>
  )
}
