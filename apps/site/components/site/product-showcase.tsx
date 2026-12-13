"use client"

import { Tabs } from "@base-ui/react/tabs"
import { cn } from "cn"

import { Screenshot } from "@/components/site/screenshot"
import type { ShotName } from "@/components/site/shots"

const VIEWS: { value: ShotName; dark?: ShotName; label: string; alt: string }[] = [
  {
    value: "homeLight",
    dark: "homeDark",
    label: "Home",
    alt: "The TON 618 home page: a composer with project, cloud machine and model pickers over the pixel starfield, and the sidebar with the Release Bot captain and recent threads",
  },
  {
    value: "captain",
    label: "Captain",
    alt: "A Captain (Release Bot) reporting release status, with its panel listing the issue that needs you, the issues in progress, its crew threads and a pull request stack",
  },
  {
    value: "fleet",
    label: "Fleet",
    alt: "The Fleet board: counts for working, needs you, waiting and idle, a plan, an approval and a question waiting on you, the Captain and its background tasks",
  },
  {
    value: "issues",
    label: "Issues",
    alt: "The Issues board: an issue that needs you and two in progress, with linked pull requests, sub-issue progress and assignees",
  },
  {
    value: "plan",
    label: "Plan mode",
    alt: "A /plan turn: the agent's proposed approach and a plan with Request changes, View plan and Build",
  },
  {
    value: "thread",
    label: "Thread",
    alt: "A crew thread: the agent's summary, a file changes card and the composer showing the model and the worktree branch",
  },
]

/** The hero's product window: real screenshots behind a segmented control. */
export function ProductShowcase() {
  return (
    <Tabs.Root defaultValue="homeLight" className="flex flex-col items-center">
      <Tabs.List
        aria-label="Product views"
        className="relative inline-flex rounded-full border border-border bg-background/80 p-1 backdrop-blur"
      >
        {VIEWS.map((v) => (
          <Tabs.Tab
            key={v.value}
            value={v.value}
            className={cn(
              "h-8 cursor-pointer rounded-full px-3.5 text-[13.5px] text-muted-foreground transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring sm:px-4",
              // Inactive tabs brighten on hover. Active styles live on their own selector: Tailwind
              // compiles `data-active:` to a zero-specificity :where(), so a plain `hover:text-foreground`
              // used to beat `data-active:text-background` and left the active pill's label invisible.
              "not-data-active:hover:bg-accent not-data-active:hover:text-foreground",
              "data-active:bg-foreground data-active:font-medium data-active:text-background data-active:shadow-sm"
            )}
          >
            {v.label}
          </Tabs.Tab>
        ))}
      </Tabs.List>
      {/* Panels stay mounted (images preloaded) and share one aspect ratio, so switching never resizes the window. */}
      <div className="mt-6 w-full">
        {VIEWS.map((v, i) => (
          <Tabs.Panel
            key={v.value}
            value={v.value}
            keepMounted
            className="outline-none"
          >
            <Screenshot
              name={v.value}
              darkName={v.dark}
              alt={v.alt}
              priority={i === 0}
              sizes="(min-width: 1200px) 1100px, 100vw"
            />
          </Tabs.Panel>
        ))}
      </div>
    </Tabs.Root>
  )
}
