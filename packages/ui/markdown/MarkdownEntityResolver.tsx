"use client"

import * as React from "react"

import type { ParsedEntityRef } from "./entity-utils"

export type MarkdownEntityResolver = (ref: ParsedEntityRef) => React.ReactNode | null

const MarkdownEntityResolverContext = React.createContext<MarkdownEntityResolver | null>(null)

export interface MarkdownEntityResolverProviderProps {
  /**
   * Optional resolver invoked for inline PR, issue, and thread references.
   * Return a ReactNode to render an interactive pill/link, or `null` to keep the raw text verbatim.
   */
  resolveEntity?: MarkdownEntityResolver | null
  children: React.ReactNode
}

/**
 * Provides an inline entity resolver to descendant `Markdown` / `StreamingMarkdown` instances.
 */
export function MarkdownEntityResolverProvider({
  resolveEntity,
  children,
}: MarkdownEntityResolverProviderProps): React.JSX.Element {
  return (
    <MarkdownEntityResolverContext.Provider value={resolveEntity ?? null}>
      {children}
    </MarkdownEntityResolverContext.Provider>
  )
}

export function useMarkdownEntityResolver(): MarkdownEntityResolver | null {
  return React.useContext(MarkdownEntityResolverContext)
}
