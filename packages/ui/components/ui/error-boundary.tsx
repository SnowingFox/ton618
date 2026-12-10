"use client"

import * as React from "react"
import { AlertTriangle, RotateCcw } from "lucide-react"

import { cn } from "../../lib/utils"
import { Button } from "./button"

export interface ErrorBoundaryProps {
  children: React.ReactNode
  fallback?: React.ReactNode | ((error: Error, reset: () => void) => React.ReactNode)
  title?: string
  description?: string
  onError?: (error: Error, errorInfo: React.ErrorInfo) => void
  onReset?: () => void
  /**
   * When any value in this array changes (shallow compare) while an error is
   * shown, the boundary resets itself — e.g. pass `[pathname]` so navigating
   * away from a crashed route recovers without a reload.
   */
  resetKeys?: readonly unknown[]
  className?: string
}

function resetKeysChanged(
  prev: readonly unknown[] | undefined,
  next: readonly unknown[] | undefined
): boolean {
  if (prev === next) return false
  if (!prev || !next || prev.length !== next.length) return true
  return prev.some((value, index) => !Object.is(value, next[index]))
}

interface ErrorBoundaryState {
  error: Error | null
}

/**
 * Restrained React ErrorBoundary with clean recovery UI (Try again / Reload).
 */
export class ErrorBoundary extends React.Component<
  ErrorBoundaryProps,
  ErrorBoundaryState
> {
  override state: ErrorBoundaryState = {
    error: null,
  }

  static getDerivedStateFromError(error: Error): ErrorBoundaryState {
    return { error }
  }

  override componentDidCatch(error: Error, errorInfo: React.ErrorInfo): void {
    this.props.onError?.(error, errorInfo)
  }

  override componentDidUpdate(prevProps: ErrorBoundaryProps): void {
    if (
      this.state.error !== null &&
      resetKeysChanged(prevProps.resetKeys, this.props.resetKeys)
    ) {
      this.setState({ error: null })
    }
  }

  handleReset = (): void => {
    this.setState({ error: null })
    this.props.onReset?.()
  }

  handleReload = (): void => {
    if (typeof window !== "undefined") {
      window.location.reload()
    }
  }

  override render(): React.ReactNode {
    const { error } = this.state
    if (!error) {
      return this.props.children
    }

    const { fallback, title = "Something went wrong", description, className } =
      this.props

    if (typeof fallback === "function") {
      return fallback(error, this.handleReset)
    }
    if (fallback !== undefined) {
      return fallback
    }

    return (
      <div
        role="alert"
        data-slot="error-boundary"
        className={cn(
          "flex min-h-[240px] w-full flex-1 items-center justify-center p-6",
          className
        )}
      >
        <div className="flex w-full max-w-md flex-col items-center gap-4 rounded-xl border border-border-1 bg-card p-6 text-center shadow-card">
          <div className="flex size-10 items-center justify-center rounded-lg bg-destructive-soft text-destructive">
            <AlertTriangle className="size-5" aria-hidden="true" />
          </div>
          <div className="flex flex-col gap-1">
            <h2 className="font-heading text-title-sm font-medium text-foreground">
              {title}
            </h2>
            <p className="text-label text-muted-foreground-1">
              {description ??
                "An unexpected error occurred while rendering this view."}
            </p>
          </div>
          {error.message && (
            <pre className="max-h-28 w-full overflow-auto rounded-md border border-border-1 bg-section px-3 py-2 text-left font-mono text-caption text-muted-foreground-1 whitespace-pre-wrap break-words">
              {error.message}
            </pre>
          )}
          <div className="flex items-center gap-2 pt-1">
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={this.handleReset}
            >
              Try again
            </Button>
            <Button
              type="button"
              variant="default"
              size="sm"
              onClick={this.handleReload}
            >
              <RotateCcw className="size-3.5" aria-hidden="true" />
              Reload
            </Button>
          </div>
        </div>
      </div>
    )
  }
}
