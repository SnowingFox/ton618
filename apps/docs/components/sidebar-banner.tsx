import { BookOpen } from "lucide-react"

/** The "Documentation" card at the top of the sidebar. */
export function SidebarBanner() {
  return (
    <div className="flex items-center gap-3 rounded-xl border border-fd-border bg-fd-card px-3 py-2.5">
      <span className="flex size-8 shrink-0 items-center justify-center rounded-lg border border-fd-border bg-fd-background">
        <BookOpen className="size-4 text-fd-muted-foreground" />
      </span>
      <span className="flex min-w-0 flex-col leading-tight">
        <span className="text-[13px] font-medium text-fd-foreground">Documentation</span>
        <span className="truncate text-xs text-fd-muted-foreground">Guides, CLI and integrations</span>
      </span>
    </div>
  )
}
