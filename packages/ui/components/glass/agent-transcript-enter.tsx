import type * as React from "react"
import { cn } from "../../lib/utils"

export interface AgentTranscriptEnterProps extends React.HTMLAttributes<HTMLDivElement> {
  /** Disable entrance animation (e.g. for historical messages loaded on mount). */
  animate?: boolean
}

/**
 * Smooth vertical entrance wrapper for newly streamed transcript blocks.
 */
export function AgentTranscriptEnter({
  animate = true,
  className,
  children,
  ...props
}: AgentTranscriptEnterProps): React.JSX.Element {
  return (
    <div
      data-slot="agent-transcript-enter"
      className={cn(animate && "glass-transcript-enter", className)}
      {...props}
    >
      {children}
    </div>
  )
}
