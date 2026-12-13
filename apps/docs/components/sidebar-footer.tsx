import { ArrowUpRight } from "lucide-react"

import { APP_URL } from "@/lib/shared"

/** Bottom of the sidebar: a quiet link into the product. */
export function SidebarFooter() {
  return (
    <a
      href={APP_URL}
      target="_blank"
      rel="noreferrer"
      className="flex items-center gap-2 rounded-lg px-2 py-1.5 text-sm text-fd-muted-foreground transition-colors hover:bg-fd-accent hover:text-fd-accent-foreground"
    >
      <ArrowUpRight className="size-4" />
      Open ton618
    </a>
  )
}
