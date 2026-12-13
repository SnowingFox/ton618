import { BookOpen } from "lucide-react"

/** The "Documentation" tile at the top of the sidebar. */
export function SidebarBanner() {
  return (
    <div className="flex items-center gap-2.5 rounded-[10px] px-2 py-1.5 shadow-[0_0_0_1px_var(--color-fd-border)]">
      <span className="flex size-8 shrink-0 items-center justify-center rounded-[7px] bg-fd-accent">
        <BookOpen className="size-4 text-fd-foreground" />
      </span>
      <span className="flex min-w-0 flex-col leading-tight">
        <span className="text-[13px] font-medium text-fd-foreground">Documentation</span>
        <span className="truncate text-xs text-fd-muted-foreground">Guides, CLI and integrations</span>
      </span>
    </div>
  )
}
