import Link from "next/link"
import { ArrowUpRight } from "lucide-react"
import { cn } from "cn"

import {
  Section,
  SectionHeader,
  TextLink,
} from "@/components/site/primitives"
import { ShotCrop } from "@/components/site/screenshot"
import type { ShotName } from "@/components/site/shots"

type Card = {
  id: string
  title: string
  body: string
  wide?: boolean
  shot: { name: ShotName; alt: string; scale: number; x: number; y: number }
}

const CARDS: Card[] = [
  {
    id: "fleet",
    title: "One board for the whole fleet",
    body: "Every thread sorted into needs you, working, waiting and idle, with Captains, background tasks, machines and cost.",
    wide: true,
    shot: {
      name: "fleet",
      alt: "The Fleet board with state counts, the plan, approval and question that need you, and the Captain",
      scale: 1.45,
      x: 52,
      y: 18,
    },
  },
  {
    id: "subagents",
    title: "Subagents you can open",
    body: "Each Task an agent spawns becomes a card with tokens and time. Open it in a side panel to read the whole run.",
    wide: true,
    shot: {
      name: "subagents",
      alt: "Two completed Explore subagent cards with token counts and durations",
      scale: 1.7,
      x: 56,
      y: 16,
    },
  },
  {
    id: "issues",
    title: "Native issues",
    body: "A tracker built for agents: codes like TON-12, sub-issues, comments, and a needs-you status.",
    shot: {
      name: "issues",
      alt: "The Issues board: Needs you and In progress groups with linked pull requests and assignees",
      scale: 2.1,
      x: 34,
      y: 8,
    },
  },
  {
    id: "threads",
    title: "Commands and skills",
    body: "/plan, /btw, /compact and every SKILL.md in your repo or home folder, one slash away.",
    shot: {
      name: "slash",
      alt: "The slash menu listing /plan, /side, /btw, /compact, /fast, /clear and discovered skills",
      scale: 1.9,
      x: 55,
      y: 72,
    },
  },
  {
    id: "browser",
    title: "An embedded browser",
    body: "Agents open your app in the desktop app's Chromium and click, fill, read and screenshot it.",
    shot: {
      name: "browser",
      alt: "The desktop app's built-in browser showing a page an agent opened with ton browser",
      scale: 1.6,
      x: 62,
      y: 12,
    },
  },
]

export function FeatureGrid() {
  return (
    <Section id="features">
      <div className="flex flex-col justify-between gap-6 md:flex-row md:items-end">
        <SectionHeader
          eyebrow="Features"
          title="Everything a crew of agents needs."
          muted="Nothing they don't."
        />
        <TextLink href="/features" className="shrink-0">
          See all features
        </TextLink>
      </div>
      <div className="mt-12 grid gap-4 md:grid-cols-6">
        {CARDS.map((c) => (
          <Link
            key={c.title}
            href={`/features#${c.id}`}
            className={cn(
              "group flex min-w-0 flex-col overflow-hidden rounded-2xl border border-border bg-card transition-colors hover:border-border-2 focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none",
              c.wide ? "md:col-span-3" : "md:col-span-2"
            )}
          >
            <div className="border-b border-border bg-surface p-3">
              <ShotCrop
                name={c.shot.name}
                alt={c.shot.alt}
                scale={c.shot.scale}
                x={c.shot.x}
                y={c.shot.y}
                aspect={c.wide ? "16 / 9" : "4 / 3"}
                className="rounded-lg"
                sizes={c.wide ? "(min-width: 768px) 540px, 100vw" : "(min-width: 768px) 360px, 100vw"}
              />
            </div>
            <div className="flex flex-1 flex-col p-6">
              <h3 className="flex items-center justify-between gap-3 text-[17px] font-[500] tracking-[-0.01em]">
                {c.title}
                <ArrowUpRight
                  aria-hidden
                  className="size-4 text-faint transition-colors group-hover:text-foreground"
                />
              </h3>
              <p className="mt-2 text-[14.5px] leading-[1.6] text-muted-foreground">
                {c.body}
              </p>
            </div>
          </Link>
        ))}
      </div>
    </Section>
  )
}
