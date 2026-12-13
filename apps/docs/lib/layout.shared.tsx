import type { BaseLayoutProps } from "fumadocs-ui/layouts/shared"
import { ArrowUpRight } from "lucide-react"
import { Ton618Mark } from "@ton618/ui/icons/ton618-mark"

import { APP_URL, GITHUB_URL } from "./shared"

export function baseOptions(): BaseLayoutProps {
  return {
    nav: {
      title: (
        <span className="flex items-center gap-2 text-[15px] font-semibold tracking-[-0.01em]">
          <Ton618Mark size={20} className="text-fd-foreground" />
          <span>ton618</span>
        </span>
      ),
      url: "/docs",
    },
    githubUrl: GITHUB_URL,
    links: [
      {
        type: "main",
        text: "Open ton618",
        icon: <ArrowUpRight />,
        url: APP_URL,
        external: true,
      },
    ],
  }
}
