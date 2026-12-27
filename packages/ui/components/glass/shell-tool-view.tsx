"use client"

import * as React from "react"
import { Check, Copy } from "lucide-react"

import { cn } from "../../lib/utils"
import { copyText } from "../../lib/clipboard"
import { CollapsibleStep } from "./collapsible-step"
import { formatShortShellCommand } from "./step-grouping"
import { TextShimmer } from "./text-shimmer"

export interface ShellToolViewProps {
  command: string
  /** Optional working directory hint shown beside command. */
  cwd?: string
  output?: string
  status?: "running" | "completed" | "error" | "cancelled"
  /** Exit status; when omitted, an `Exit code N` header at the top of `output` is used. */
  exitCode?: number | null
  /** `"compact"` (step row that opens the card, default) or `"card"` (the card alone). */
  variant?: "compact" | "card"
  defaultExpanded?: boolean
  onExpandedChange?: (expanded: boolean) => void
  /** Beside the exit status: what is still missing from `output`. */
  outputNote?: React.ReactNode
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
  | "heredoc"
  | "arg"
  | "space"

export interface CommandToken {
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
const COMMAND_SEPARATORS = new Set(["&&", "||", "|", ";"])
const OPERATORS = new Set(["&&", "||", "|", ";", ">", ">>", "<", "<<", "2>", "2>&1"])

function escapeRegExp(text: string): string {
  return text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")
}

/**
 * Splits a shell command into coloured tokens: the command name, its subcommand, flags,
 * strings, paths, env assignments, operators and comments. Newlines start a new command
 * (unless the line ends in `\`), and heredoc bodies stay one plain token.
 */
export function tokenizeShellCommand(command: string): CommandToken[] {
  const tokens: CommandToken[] = []
  const regex =
    /(\s+|#[^\n]*|"[^"]*"|'[^']*'|&&|\|\||>>|<<|2>&1|2>|[|;<>]|[^\s|;&<>]+)/g
  let match: RegExpExecArray | null
  let expectCommand = true
  let expectSubcommand = false
  let lastText = ""
  let heredocDelimiter: string | undefined
  let awaitingHeredocDelimiter = false

  while ((match = regex.exec(command)) !== null) {
    const text = match[0]
    if (/^\s+$/.test(text)) {
      const newline = text.indexOf("\n")
      if (newline >= 0 && heredocDelimiter) {
        // The heredoc body runs from the next line to the delimiter line
        tokens.push({ text: text.slice(0, newline + 1), kind: "space" })
        const bodyStart = match.index + newline + 1
        const endRe = new RegExp(`^[\\t ]*${escapeRegExp(heredocDelimiter)}[\\t ]*$`, "m")
        const rest = command.slice(bodyStart)
        const end = endRe.exec(rest)
        const bodyEnd = end ? bodyStart + end.index : command.length
        if (bodyEnd > bodyStart) {
          tokens.push({ text: command.slice(bodyStart, bodyEnd), kind: "heredoc" })
        }
        if (end) {
          tokens.push({ text: end[0], kind: "operator" })
          regex.lastIndex = bodyEnd + end[0].length
        } else {
          regex.lastIndex = command.length
        }
        heredocDelimiter = undefined
        expectCommand = true
        expectSubcommand = false
        lastText = ""
        continue
      }
      tokens.push({ text, kind: "space" })
      if (newline >= 0 && !lastText.endsWith("\\")) {
        expectCommand = true
        expectSubcommand = false
      }
      continue
    }
    lastText = text
    if (text.startsWith("#")) {
      tokens.push({ text, kind: "comment" })
      continue
    }
    if (OPERATORS.has(text)) {
      tokens.push({ text, kind: "operator" })
      if (COMMAND_SEPARATORS.has(text)) {
        expectCommand = true
        expectSubcommand = false
      }
      awaitingHeredocDelimiter = text === "<<"
      continue
    }
    if (awaitingHeredocDelimiter) {
      awaitingHeredocDelimiter = false
      const delimiter = text.replace(/^-/, "").replace(/^(['"])(.*)\1$/, "$2")
      if (/^[A-Za-z_][A-Za-z0-9_]*$/.test(delimiter)) {
        heredocDelimiter = delimiter
        tokens.push({ text, kind: "string" })
        continue
      }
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

/** Restrained command-line colours (`--shell-*` tokens); output stays monochrome. */
function commandTokenClass(kind: CommandTokenKind): string | undefined {
  switch (kind) {
    case "cmd":
      return "font-medium text-shell-cmd"
    case "subcmd":
      return "text-foreground"
    case "flag":
      return "text-shell-flag"
    case "env":
      return "text-shell-env"
    case "string":
      return "text-shell-string"
    case "path":
      return "text-shell-path"
    case "operator":
      return "text-shell-operator"
    case "comment":
      return "italic text-muted-foreground-3"
    case "heredoc":
      return "text-foreground/75"
    case "arg":
      return "text-foreground/85"
    case "space":
      return undefined
  }
}

function TokenizedCommand({
  command,
  wrap = false,
  className,
}: {
  command: string
  /** Keep the command's own line breaks and wrap long lines (else one line). */
  wrap?: boolean
  className?: string
}): React.JSX.Element {
  const tokens = React.useMemo(() => tokenizeShellCommand(command), [command])

  return (
    <code
      className={cn(
        "min-w-0 font-mono text-[12px]",
        wrap
          ? "block flex-1 leading-[18px] whitespace-pre-wrap break-words"
          : "inline whitespace-nowrap",
        className
      )}
    >
      {tokens.map((tok, i) => (
        <span key={i} className={commandTokenClass(tok.kind)}>
          {tok.text}
        </span>
      ))}
    </code>
  )
}

// ---------------------------------------------------------------------------
// Terminal output: plain monochrome text
// ---------------------------------------------------------------------------

// eslint-disable-next-line no-control-regex
const ANSI_ESCAPE_RE = /\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[()][0-9A-Za-z]/g

/** `Exit code 2` line Claude Code puts at the top of a failed Bash result. */
const EXIT_CODE_HEADER_RE = /^Exit code (-?\d+)[ \t]*(?:\r?\n|$)/

/**
 * Splits the `Exit code N` header some harnesses prepend to a failed command's
 * output, so the card shows it once, in its `exit N` footer.
 */
export function splitShellExitHeader(output: string): { exitCode?: number; output: string } {
  const match = EXIT_CODE_HEADER_RE.exec(output)
  if (!match) return { output }
  return { exitCode: Number(match[1]), output: output.slice(match[0].length) }
}

/**
 * Terminal output as plain text: drops ANSI colour/cursor escapes and keeps only the
 * last write of a carriage-return–overwritten line (progress bars).
 */
export function plainShellOutput(output: string): string {
  return output
    .replace(ANSI_ESCAPE_RE, "")
    .replace(/\r\n/g, "\n")
    .split("\n")
    .map((line) => {
      const cr = line.lastIndexOf("\r")
      return cr >= 0 ? line.slice(cr + 1) : line
    })
    .join("\n")
}

/** Outputs longer than this render as line chunks the browser can skip while off-screen. */
const OUTPUT_CHUNK_MIN_LINES = 300
const OUTPUT_CHUNK_LINES = 150
/** `leading-[17.5px]` of the output `<pre>`: the size a chunk reserves before it is laid out. */
const OUTPUT_LINE_PX = 17.5

/**
 * Splits terminal output into blocks of about `size` lines; concatenated, the blocks give back
 * the text exactly. Every block but the last keeps its trailing "\n", so the text, the line
 * breaks and what a selection copies stay the same as one text node.
 */
export function chunkOutputText(text: string, size: number = OUTPUT_CHUNK_LINES): string[] {
  const chunks: string[] = []
  let start = 0
  while (start < text.length) {
    let end = start
    for (let n = 0; n < size; n += 1) {
      const nl = text.indexOf("\n", end)
      if (nl === -1) {
        end = text.length
        break
      }
      end = nl + 1
    }
    chunks.push(text.slice(start, end))
    start = end
  }
  return chunks
}

function ShellOutputBody({ output }: { output: string }): React.JSX.Element {
  const text = React.useMemo(() => plainShellOutput(output), [output])
  const chunks = React.useMemo(() => {
    let lines = 1
    for (let i = text.indexOf("\n"); i !== -1 && lines < OUTPUT_CHUNK_MIN_LINES; i = text.indexOf("\n", i + 1)) {
      lines += 1
    }
    return lines < OUTPUT_CHUNK_MIN_LINES ? null : chunkOutputText(text)
  }, [text])
  if (!chunks) return <>{text}</>
  // 10k-line outputs (TON-147): the same text, in blocks with `content-visibility: auto`, so
  // only the lines in the 264px window get styled, laid out and painted. Each block is a
  // `display: block` span holding its lines without the final "\n" (a block box already
  // breaks the line there); the "\n" itself stays in the text between blocks, so
  // `textContent`, selection and copy are exactly the output.
  return (
    <>
      {chunks.map((chunk, index) => {
        const last = index === chunks.length - 1
        const body = !last && chunk.endsWith("\n") ? chunk.slice(0, -1) : chunk
        const lineCount = body.split("\n").length
        return (
          <React.Fragment key={index}>
            <span
              data-slot="shell-output-chunk"
              style={
                index === 0
                  ? // The first block is what opens on screen: no containment, so it paints
                    // exactly like before (containment snaps to whole pixels under the
                    // card's 0.5px border)
                    { display: "block" }
                  : {
                      display: "block",
                      contentVisibility: "auto",
                      containIntrinsicSize: `auto ${Math.round(lineCount * OUTPUT_LINE_PX)}px`,
                    }
              }
            >
              {body}
            </span>
            {!last && body !== chunk && (
              <span aria-hidden="true" style={{ display: "none" }}>
                {"\n"}
              </span>
            )}
          </React.Fragment>
        )
      })}
    </>
  )
}

/** Footer label of a settled (or running) command: `exit 0`, `exit 2`, `failed`, … */
function shellExitLabel(
  status: NonNullable<ShellToolViewProps["status"]>,
  exitCode: number | undefined
): { text: string; error: boolean } | undefined {
  if (status === "running") return undefined
  if (status === "cancelled") return { text: "cancelled", error: false }
  if (exitCode !== undefined) return { text: `exit ${exitCode}`, error: exitCode !== 0 }
  if (status === "error") return { text: "failed", error: true }
  return undefined
}

/**
 * Shell command view (`ShellToolView`):
 * - Default `variant="compact"`: a quiet monochrome step row (`Ran <short cmd>`) that opens
 *   a light card: the command after a muted `$` in restrained syntax colours, the plain
 *   monochrome output (scrollable, fading out at the bottom while more is below), and a
 *   muted `exit N` footer (non-zero in the destructive colour).
 * - `variant="card"`: the same card on its own, without the step row.
 */
export function ShellToolView({
  command,
  cwd,
  output,
  status = "completed",
  exitCode,
  variant = "compact",
  defaultExpanded = false,
  onExpandedChange,
  outputNote,
  className,
}: ShellToolViewProps): React.JSX.Element {
  const [expanded, setExpanded] = React.useState(defaultExpanded)
  const [copied, setCopied] = React.useState(false)
  const outputRef = React.useRef<HTMLPreElement>(null)

  const shortCommand = React.useMemo(
    () => formatShortShellCommand(command, 60) ?? command.trim(),
    [command]
  )
  const { exitCode: headerExitCode, output: bodyOutput } = React.useMemo(
    () => splitShellExitHeader(output ?? ""),
    [output]
  )
  const trimmedOutput = bodyOutput.replace(/\n+$/, "")
  const hasOutput = trimmedOutput.trim().length > 0
  const isRunning = status === "running"
  const resolvedExitCode =
    typeof exitCode === "number" ? exitCode : headerExitCode
  const exitLabel = shellExitLabel(status, resolvedExitCode)
  const isError = Boolean(exitLabel?.error)
  const panelOpen = variant === "card" || expanded

  // A live command follows its newest output; a settled one opens at the top
  React.useEffect(() => {
    if (isRunning && outputRef.current) {
      outputRef.current.scrollTop = outputRef.current.scrollHeight
    }
  }, [trimmedOutput, isRunning, panelOpen])

  const handleCopy = React.useCallback(async () => {
    if (await copyText(command)) {
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1800)
    }
  }, [command])

  const card = (
    <div
      data-slot="shell-card"
      className={cn(
        "group/shell-panel relative overflow-hidden rounded-[10px] border-[0.5px] border-border-2/80 bg-card font-mono text-[12px] shadow-[var(--sh-plate)]",
        variant === "card" && className
      )}
    >
      <div className="flex items-start gap-2 py-2 pr-8 pl-3">
        <span
          aria-hidden="true"
          className="leading-[18px] text-muted-foreground-3 select-none"
        >
          $
        </span>
        <TokenizedCommand
          command={command}
          wrap
          className="scroll-fade-b no-scrollbar max-h-[180px] overflow-y-auto"
        />
      </div>
      <button
        type="button"
        onClick={handleCopy}
        aria-label="Copy command"
        className="absolute top-1.5 right-1.5 inline-flex size-5 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 opacity-0 outline-none transition-[opacity,color,background-color] group-hover/shell-panel:opacity-100 hover:bg-secondary hover:text-foreground focus-visible:opacity-100 focus-visible:ring-1 focus-visible:ring-ring/40"
      >
        {copied ? <Check className="size-3 text-success" /> : <Copy className="size-3" />}
      </button>

      {hasOutput && (
        <pre
          ref={outputRef}
          data-slot="shell-output"
          style={{ fontFamily: "var(--font-terminal)", ["--scroll-fade-ramp" as string]: "36px" }}
          className="scroll-fade-b max-h-[264px] overflow-y-auto px-3 pb-2 text-[11.5px] leading-[17.5px] whitespace-pre-wrap break-all text-foreground/75"
        >
          <ShellOutputBody output={trimmedOutput} />
        </pre>
      )}

      {(isRunning || exitLabel || cwd || outputNote) && (
        <div
          data-slot="shell-footer"
          className="flex h-6 items-center justify-between gap-3 px-3 pb-1 text-[11px] leading-none tabular-nums"
        >
          {isRunning ? (
            <TextShimmer tone="tertiary">running</TextShimmer>
          ) : exitLabel ? (
            <span
              data-slot="shell-exit"
              className={exitLabel.error ? "text-destructive" : "text-muted-foreground-3"}
            >
              {exitLabel.text}
            </span>
          ) : (
            <span />
          )}
          {outputNote && <span className="mr-auto shrink-0">{outputNote}</span>}
          {cwd && (
            <span title={cwd} className="min-w-0 truncate text-muted-foreground-3">
              {cwd}
            </span>
          )}
        </div>
      )}
    </div>
  )

  if (variant === "card") return card

  const trailingStatus =
    !isRunning && isError && exitLabel ? (
      <span className="inline-flex items-center gap-1 rounded-full bg-destructive-soft/55 px-1.5 py-px font-mono text-[10.5px] font-medium text-destructive">
        <span className="size-1.5 rounded-full bg-destructive" />
        <span>{exitLabel.text}</span>
      </span>
    ) : status === "cancelled" ? (
      <span className="text-[11px] text-muted-foreground-3">cancelled</span>
    ) : undefined

  return (
    <div data-slot="shell-tool-compact" className={cn("flex flex-col", className)}>
      <CollapsibleStep
        action={isRunning ? "Running" : "Ran"}
        details={
          <span className="font-mono text-[12px] text-muted-foreground-2">
            {shortCommand}
          </span>
        }
        loading={isRunning}
        shimmerDetails={isRunning}
        tone="tertiary"
        trailing={trailingStatus}
        open={expanded}
        onOpenChange={(open) => {
          setExpanded(open)
          onExpandedChange?.(open)
        }}
      >
        {card}
      </CollapsibleStep>
    </div>
  )
}
