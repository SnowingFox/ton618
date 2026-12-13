import type { BaseLayoutProps } from "fumadocs-ui/layouts/shared"
import { Ton618Mark } from "@ton618/ui/icons/ton618-mark"

import { GITHUB_URL } from "./shared"

export function baseOptions(): BaseLayoutProps {
  return {
    nav: {
      title: (
        <span className="flex items-center gap-2 font-medium tracking-tight">
          <Ton618Mark size={20} className="text-fd-foreground" />
          <span>TON 618</span>
          <span className="rounded-[4px] border border-fd-border px-1.5 py-px font-mono text-[10px] font-normal uppercase tracking-wider text-fd-muted-foreground">
            Docs
          </span>
        </span>
      ),
      url: "/docs",
    },
    githubUrl: GITHUB_URL,
    links: [{ text: "ton618.ai-skills.sh", url: "https://ton618.ai-skills.sh", external: true }],
  }
}
