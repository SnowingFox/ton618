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

interface CommandToken {
  text: string
  kind: "cmd" | "flag" | "string" | "operator" | "arg"
}

function tokenizeCommand(command: string): CommandToken[] {
  const tokens: CommandToken[] = []
  const regex = /("[^"]*"|'[^']*'|&&|\|\||[|;]|[^\s|;&]+)/g
  let match: RegExpExecArray | null
  let expectCommand = true

  while ((match = regex.exec(command)) !== null) {
    const text = match[0]
    if (text === "&&" || text === "||" || text === "|" || text === ";") {
      tokens.push({ text, kind: "operator" })
      expectCommand = true
    } else if (
      (text.startsWith('"') && text.endsWith('"')) ||
      (text.startsWith("'") && text.endsWith("'"))
    ) {
      tokens.push({ text, kind: "string" })
      expectCommand = false
    } else if (expectCommand) {
      tokens.push({ text, kind: "cmd" })
      expectCommand = false
    } else if (text.startsWith("-")) {
      tokens.push({ text, kind: "flag" })
    } else {
      tokens.push({ text, kind: "arg" })
    }
  }

  return tokens
}

function TokenizedCommandLine({
  tokens,
  className,
}: {
  tokens: readonly CommandToken[]
  className?: string
}): React.JSX.Element {
  return (
    <code
      className={cn(
        "flex min-w-0 flex-1 items-baseline gap-1 overflow-x-auto font-mono text-[12px] whitespace-nowrap no-scrollbar",
        className
      )}
    >
      {tokens.map((tok, i) => (
        <span
          key={`${i}-${tok.text}`}
          className={cn(
            tok.kind === "cmd" && "font-medium text-foreground",
            tok.kind === "flag" && "text-primary-ink",
            tok.kind === "string" && "text-diff-add",
            tok.kind === "operator" && "text-muted-foreground-2",
            tok.kind === "arg" && "text-muted-foreground-1"
          )}
        >
          {tok.text}
        </span>
      ))}
    </code>
  )
}

/**
 * Shell command view (`ShellToolView`):
 * - Default `variant="compact"`: borderless single line (`Ran <short cmd>` / `Running <short cmd>`)
 *   with reveal-on-hover disclosure chevron and clean hairline terminal drawer on click.
 * - `variant="card"`: restrained hairline card with tokenized command header and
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

  const tokens = React.useMemo(() => tokenizeCommand(command), [command])
  const shortCommand = React.useMemo(
    () => formatShortShellCommand(command, 60) ?? command.trim(),
    [command]
  )
  const trimmedOutput = output?.replace(/\n$/, "") ?? ""
  const hasOutput = trimmedOutput.length > 0
  const isRunning = status === "running"
  const isError =
    status === "error" || (exitCode !== undefined && exitCode !== null && exitCode !== 0)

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

  if (variant === "compact") {
    const trailingStatus =
      !isRunning && isError ? (
        <span className="inline-flex items-center gap-1 font-mono text-[11px] text-muted-foreground-2">
          <span className="size-1.5 rounded-full bg-destructive/80" />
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
            <span className="font-mono text-[12px] text-muted-foreground-2">
              {shortCommand}
            </span>
          }
          loading={isRunning}
          shimmerDetails={isRunning}
          tone="secondary"
          trailing={trailingStatus}
          open={expanded}
          onOpenChange={setExpanded}
        >
          <div className="group/shell-panel relative overflow-hidden rounded-lg border border-border-1 bg-section/45 px-3 py-2 font-mono text-[12px]">
            <div className="flex items-center justify-between gap-2">
              <div className="flex min-w-0 flex-1 items-center gap-1.5">
                <span className="select-none text-muted-foreground-3">$</span>
                <TokenizedCommandLine tokens={tokens} />
              </div>

              <div className="flex shrink-0 items-center gap-1.5">
                {cwd && (
                  <span className="hidden max-w-36 truncate text-[11px] text-muted-foreground-3 sm:inline">
                    {cwd}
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
                className="mt-2 max-h-[320px] overflow-y-auto border-t border-border-1/70 pt-2 text-[11.5px] leading-[17px] whitespace-pre-wrap break-all text-muted-foreground-1"
              >
                {trimmedOutput}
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
          <SpinningLoader size={13} className="shrink-0 text-primary-ink" />
        ) : (
          <Terminal className="size-3.5 shrink-0 text-muted-foreground-2" />
        )}
        <TokenizedCommandLine tokens={tokens} />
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
            className="inline-flex items-center gap-1 font-mono text-[11px] text-muted-foreground-2 tabular-nums"
          >
            <span className="size-1.5 rounded-full bg-destructive/80" />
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
            "px-3 py-2 text-[12px] leading-[18px] whitespace-pre-wrap break-all text-muted-foreground-1",
            expanded
              ? "max-h-[480px] overflow-y-auto"
              : "glass-step-preview-mask no-scrollbar max-h-[96px] overflow-y-hidden"
          )}
        >
          {trimmedOutput}
        </pre>
      ) : undefined}
    </ToolCallCard>
  )
}
