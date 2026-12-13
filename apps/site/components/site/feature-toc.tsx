"use client"

import * as React from "react"
import { cn } from "cn"

import { FEATURES } from "@/lib/site"

/** Sticky section index for /features that tracks the section in view. */
export function FeatureToc() {
  const [active, setActive] = React.useState<string>(FEATURES[0].id)

  React.useEffect(() => {
    const els = FEATURES.map((f) => document.getElementById(f.id)).filter(
      (el): el is HTMLElement => el !== null
    )
    const observer = new IntersectionObserver(
      (entries) => {
        const visible = entries
          .filter((e) => e.isIntersecting)
          .sort((a, b) => a.boundingClientRect.top - b.boundingClientRect.top)
        if (visible[0]) setActive(visible[0].target.id)
      },
      { rootMargin: "-30% 0px -60% 0px" }
    )
    els.forEach((el) => observer.observe(el))
    return () => observer.disconnect()
  }, [])

  return (
    <nav aria-label="Feature index" className="hidden lg:block">
      <ol className="sticky top-16 flex flex-col gap-0.5 py-20 pr-6 pl-6">
        {FEATURES.map((f, i) => (
          <li key={f.id}>
            <a
              href={`#${f.id}`}
              aria-current={active === f.id ? "location" : undefined}
              className={cn(
                "flex items-baseline gap-2.5 rounded-md py-1 text-[13.5px] transition-colors",
                active === f.id
                  ? "text-foreground"
                  : "text-muted-foreground hover:text-foreground"
              )}
            >
              <span className="font-mono text-[11px] text-faint tabular-nums">
                {String(i + 1).padStart(2, "0")}
              </span>
              {f.label}
            </a>
          </li>
        ))}
      </ol>
    </nav>
  )
}
