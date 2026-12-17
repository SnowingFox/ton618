import type { BaseLayoutProps } from "fumadocs-ui/layouts/shared"
import { ArrowUpRight } from "lucide-react"
import { GalaxiaMark } from "@galaxia/ui/icons/galaxia-mark"

import { APP_URL, GITHUB_URL } from "./shared"

export function baseOptions(): BaseLayoutProps {
  return {
    nav: {
      title: (
        <span className="flex items-center gap-2 text-[15px] font-semibold tracking-[-0.01em]">
          <GalaxiaMark size={20} className="text-fd-foreground" />
          <span>Galaxia</span>
          <span className="hidden rounded-md px-1.5 py-px text-[11px] font-medium text-fd-muted-foreground shadow-[0_0_0_1px_var(--color-fd-border)] sm:inline">
            Docs
          </span>
        </span>
      ),
      url: "/docs",
      // Shown in the sidebar header on desktop and in the top bar on phones.
      children: (
        <a
          href={APP_URL}
          className="ms-2 me-1 inline-flex h-7 shrink-0 items-center gap-1 self-center rounded-full bg-fd-primary px-2.5 text-[12.5px] font-medium text-fd-primary-foreground transition-opacity hover:opacity-85"
        >
          Open galaxia
          <ArrowUpRight className="size-3.5" />
        </a>
      ),
    },
    githubUrl: GITHUB_URL,
  }
}
