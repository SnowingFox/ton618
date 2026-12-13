import Link from "next/link"
import { ArrowUpRight } from "lucide-react"

import { Section, SectionHeader } from "@/components/site/primitives"
import { FEATURES } from "@/lib/site"

/** Every part of the workbench as a compact, scannable index into /features. */
export function FeatureIndex() {
  return (
    <Section id="features" aria-labelledby="features-title">
      <SectionHeader
        id="features-title"
        eyebrow="Features"
        title="Everything a crew of agents needs."
        muted="Nothing they don't."
        link={{ href: "/features", label: "See all features" }}
      />
      <ul className="mt-10 grid gap-px overflow-hidden rounded-[24px] border border-border bg-border sm:grid-cols-2 lg:grid-cols-4">
        {FEATURES.map((f, i) => (
          <li key={f.id} className="bg-background">
            <Link
              href={`/features#${f.id}`}
              className="group flex h-full flex-col gap-1 p-5 transition-colors outline-none hover:bg-accent focus-visible:bg-accent"
            >
              <span className="flex items-center justify-between font-mono text-[11px] text-faint tabular-nums">
                {String(i + 1).padStart(2, "0")}
                <ArrowUpRight
                  aria-hidden
                  className="size-3.5 opacity-0 transition-opacity group-hover:opacity-100"
                />
              </span>
              <span className="mt-2 text-[15px] font-medium text-foreground">{f.label}</span>
              <span className="text-[13.5px] text-muted-foreground">{f.blurb}</span>
            </Link>
          </li>
        ))}
      </ul>
    </Section>
  )
}
