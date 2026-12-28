"use client"

import { CalendarClock, CircleDashed, FolderKanban, List } from "lucide-react"

import { useStory } from "./clock"
import { needsAt } from "./timeline"

/** The count at the end of a sidebar row. */
export function Badge({ n }: { n: number }) {
  return (
    <span className="grid h-[17px] min-w-[17px] place-items-center rounded-full bg-[var(--ha-fg)] px-1 text-[10.5px] font-semibold text-[var(--ha-bg)] tabular-nums">
      {n}
    </span>
  )
}

/** The bottom row of the sidebar: your avatar, then Threads, Issues, Projects and Automations as icons. */
export function SidebarFooter() {
  const needsYou = useStory((t) => needsAt(t) > 0)
  return (
    <div className="flex h-[56px] items-center gap-2.5 border-t border-[var(--ha-border)] px-4">
      <span className="relative grid size-[28px] place-items-center rounded-full bg-[var(--ha-fg)] text-[10.5px] font-semibold text-[var(--ha-bg)]">
        AK
        <span className="absolute -right-px -bottom-px size-[9px] rounded-full border-2 border-[var(--ha-side)] bg-[var(--ha-success)]" />
      </span>
      <span className="flex-1" />
      {/* Threads, Issues, Projects and Automations: icons only, as in the app. */}
      <List className="size-[14px] text-[var(--ha-muted-1)]" strokeWidth={1.8} />
      <span className="relative ml-2">
        <CircleDashed className="size-[14px] text-[var(--ha-muted-1)]" strokeWidth={1.8} />
        {needsYou ? (
          <span className="absolute -top-2.5 -right-2.5 scale-[0.8]">
            <Badge n={1} />
          </span>
        ) : null}
      </span>
      <FolderKanban className="ml-2 size-[14px] text-[var(--ha-muted-1)]" strokeWidth={1.8} />
      <CalendarClock className="ml-2 size-[14px] text-[var(--ha-muted-1)]" strokeWidth={1.8} />
    </div>
  )
}
