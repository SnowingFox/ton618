import { Section, SectionHeader } from "./primitives"
import { ProductWindow } from "./product-window"
import type { WindowName } from "./product-windows"
import { docs } from "@/lib/site"

type Showcase = {
  id: string
  label: string
  title: string
  lead: string
  window: WindowName
  caption: string
  note: string
  link: { href: string; label: string }
}

const SHOWCASES: Showcase[] = [
  {
    id: "captains",
    label: "Captains and crew",
    title: "Hand over a goal. Get reviewed pull requests back.",
    lead: "A captain splits the goal into steps and starts an agent on each. It reviews their pull requests before it reports to you.",
    window: "crew",
    caption: "One captain, one agent per step.",
    note: "It merges only when you tell it to.",
    link: { href: "/features/captains", label: "Captains & crew" },
  },
  {
    id: "review",
    label: "Files and changes",
    title: "The code, next to the conversation.",
    lead: "Every file, change and Drive document opens in a tab of its own. Pick one from the tree, or click it in the agent's answer.",
    window: "files",
    caption: "Read it where it was written.",
    note: "Changed files are marked, and tabs survive a reload.",
    link: { href: "/features/threads", label: "Threads" },
  },
  {
    id: "cloud",
    label: "Cloud",
    title: "Sandboxes that start ready.",
    lead: "A project keeps one snapshot: the repository, cloned and set up. New sandboxes start from it and fetch the newest commits.",
    window: "snapshot",
    caption: "Set up once, for the whole workspace.",
    note: "A sandbox pauses when it is idle and wakes with the next message.",
    link: { href: "/features/machines", label: "Devices & Cloud" },
  },
  {
    id: "connectors",
    label: "Connectors",
    title: "Answers where your team writes.",
    lead: "Scan a QR code to add a Lark or Feishu bot. It gets an agent of its own and answers in the same chat.",
    window: "connectors",
    caption: "One bot, one agent.",
    note: "You find them under Captains → Connectors.",
    link: { href: docs("integrations/lark"), label: "Lark and Feishu" },
  },
]

export function Showcases() {
  return SHOWCASES.map((s) => (
    <Section key={s.id} id={s.id} aria-labelledby={`${s.id}-title`}>
      <SectionHeader id={`${s.id}-title`} eyebrow={s.label} title={s.title} lead={s.lead} link={s.link} />
      <ProductWindow name={s.window} caption={s.caption} note={s.note} className="mt-10 sm:mt-14" />
    </Section>
  ))
}
