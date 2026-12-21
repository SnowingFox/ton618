import { CalendarClock, Monitor, PanelsTopLeft, SquareTerminal, Workflow } from "lucide-react"
import { GitHubLogo, LarkLogo } from "@ton618/ui/icons/logos"
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "@ton618/ui/components/ui/tooltip"

import styles from "./workstream.module.css"

function GitLabMark() {
  return (
    <svg width="19" height="19" viewBox="0 0 24 24" aria-hidden>
      <path fill="#e24329" d="M.6 12.3 3.9 2.2q.4-1.1 1.1 0L8 9h8l3-6.8q.7-1.1 1.1 0l3.3 10.1Q24 15 22 16.5L12 23 2 16.5Q0 15 .6 12.3Z" />
      <path fill="#fc6d26" d="m.8 11.6 7.1 4.1L12 23 2 16.5Q0 15 .8 11.6ZM23.2 11.6l-7.1 4.1L12 23l10-6.5q2-1.5 1.2-4.9Z" />
      <path fill="#fca326" d="m2 16.5 5.9-.8L12 23l4.1-7.3 5.9.8L12 23Z" />
    </svg>
  )
}

const tools = [
  { name: "GitHub", icon: <GitHubLogo size={18} /> },
  { name: "GitLab", icon: <GitLabMark /> },
  { name: "Lark / Feishu", icon: <LarkLogo size={19} /> },
  { name: "Cloud Shell", icon: <SquareTerminal size={18} /> },
  { name: "Cloud Desktop", icon: <Monitor size={18} /> },
  { name: "Sandbox Preview", icon: <PanelsTopLeft size={18} /> },
  { name: "Flows", icon: <Workflow size={18} /> },
  { name: "Automations", icon: <CalendarClock size={18} /> },
]

function ContextPills({ title, items }: { title: string; items: string[] }) {
  return (
    <div>
      <h4 className={styles.label}>{title}</h4>
      <ul className="mx-auto grid max-w-[224px] grid-cols-2 gap-1.5 text-[12px]">
        {items.map((item) => (
          <li key={item} className="rounded-[7px] border border-border-2 py-1.5">{item}</li>
        ))}
      </ul>
    </div>
  )
}

export function SharedContext() {
  return (
    <div className={styles.layer}>
      <h3 className={styles.label}>Shared context</h3>
      <div className={styles.context}>
        <ContextPills title="Captain Drive" items={["Briefs", "Plans", "Renders", "Reports"]} />
        <div>
          <h4 className={styles.label}>Connectors &amp; tools</h4>
          <TooltipProvider>
            <ul className={styles.tools}>
              {tools.map(({ name, icon }) => (
                <li key={name}>
                  <Tooltip>
                    <TooltipTrigger
                      render={<span role="img" tabIndex={0} />}
                      className="inline-grid size-8 cursor-help place-items-center rounded-md hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
                      aria-label={name}
                    >
                      {icon}
                    </TooltipTrigger>
                    <TooltipContent className="inline-flex rounded-md bg-primary px-2 py-1 text-[12px] text-primary-foreground">
                      {name}
                    </TooltipContent>
                  </Tooltip>
                  <span aria-hidden className={styles.toolName}>{name}</span>
                </li>
              ))}
            </ul>
          </TooltipProvider>
        </div>
        <ContextPills title="Memory & outcomes" items={["Decisions", "Conventions", "Preferences", "Outcomes"]} />
      </div>
    </div>
  )
}
