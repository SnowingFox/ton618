import { ClaudeCodeLogo, CodexLogo, OpenCodeLogo } from "@ton618/ui/icons/logos"

import { Container } from "./primitives"

const AGENTS = [
  { name: "Claude Code", logo: <ClaudeCodeLogo size={18} mono /> },
  { name: "Codex", logo: <CodexLogo size={18} /> },
  { name: "OpenCode", logo: <OpenCodeLogo size={18} /> },
]

/** The agents that TON 618 drives, between two hairlines. */
export function AgentsStrip() {
  return (
    <Container className="mt-12 sm:mt-14">
      <div className="flex flex-wrap items-center gap-x-14 gap-y-4 border-y border-border py-5 text-[13px]">
        <p className="mr-auto text-muted-foreground">Drives the agents you already use</p>
        <ul className="flex flex-wrap gap-x-10 gap-y-3 sm:gap-x-14">
          {AGENTS.map(({ name, logo }) => (
            <li key={name} className="flex items-center gap-2 text-[15px] font-medium">{logo}{name}</li>
          ))}
        </ul>
      </div>
    </Container>
  )
}
