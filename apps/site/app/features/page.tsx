import type { Metadata } from "next"
import { ArrowRight } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Cta } from "@/components/site/cta"
import {
  BrowserVisual,
  CliVisual,
  ConnectorsVisual,
  FEATURE_SECTIONS,
  type FeatureSection,
} from "@/components/site/feature-sections"
import { FeatureToc } from "@/components/site/feature-toc"
import { Container, Eyebrow } from "@/components/site/primitives"
import { Screenshot } from "@/components/site/screenshot"
import { SiteFooter } from "@/components/site/site-footer"
import { SiteHeader } from "@/components/site/site-header"
import { StarfieldBackdrop } from "@/components/site/starfield-backdrop"
import { FEATURES, docs } from "@/lib/site"

export const metadata: Metadata = {
  title: "Features",
  description:
    "Threads and plan mode, subagents, Captains and crew, the Fleet board, native issues, stacked PRs, cloud and SSH machines, an embedded browser, models, connectors, the ton CLI, and the desktop and phone apps.",
}

export default function FeaturesPage() {
  return (
    <>
      <SiteHeader />
      <main id="main">
        <section className="relative overflow-hidden">
          <StarfieldBackdrop />
          <Container className="relative">
            <div className="border-border pt-16 pb-16 sm:pt-24 sm:pb-20 lg:border-x lg:px-12">
              <Eyebrow>Features</Eyebrow>
              <h1 className="mt-5 max-w-[18ch] text-[40px] leading-[1.04] font-[500] tracking-[-0.04em] text-balance sm:text-[60px]">
                One workbench for every agent you run.
              </h1>
              <p className="mt-6 max-w-[560px] text-[17px] leading-[1.6] text-pretty text-muted-foreground sm:text-[18.5px]">
                Twelve parts that work together: plan and steer a thread, hand
                a goal to a Captain, run it on any machine, and ship it as a
                stacked PR.
              </p>
              <nav aria-label="Features on this page" className="mt-10">
                <ul className="flex flex-wrap gap-2">
                  {FEATURES.map((f) => (
                    <li key={f.id}>
                      <a
                        href={`#${f.id}`}
                        className="inline-flex h-8 items-center rounded-full border border-border bg-background/70 px-3.5 text-[13.5px] text-muted-foreground backdrop-blur transition-colors hover:border-border-2 hover:text-foreground"
                      >
                        {f.label}
                      </a>
                    </li>
                  ))}
                </ul>
              </nav>
            </div>
          </Container>
        </section>

        <div className="border-t border-border">
          <Container>
            <div className="border-border lg:grid lg:grid-cols-[200px_1fr] lg:border-x">
              <FeatureToc />
              <div className="min-w-0 lg:border-l lg:border-border">
                {FEATURE_SECTIONS.map((s, i) => (
                  <FeatureBlock key={s.id} section={s} index={i} />
                ))}
              </div>
            </div>
          </Container>
        </div>

        <Cta />
      </main>
      <SiteFooter />
    </>
  )
}

function FeatureBlock({
  section: s,
  index,
}: {
  section: FeatureSection
  index: number
}) {
  const label = FEATURES.find((f) => f.id === s.id)?.label ?? s.id
  return (
    <section
      id={s.id}
      aria-labelledby={`${s.id}-title`}
      className="scroll-mt-20 border-b border-border px-0 py-20 last:border-b-0 sm:py-24 lg:px-12"
    >
      <div className="flex items-center gap-3">
        <span className="font-mono text-[12px] text-faint tabular-nums">
          {String(index + 1).padStart(2, "0")}
        </span>
        <Eyebrow>{label}</Eyebrow>
      </div>
      <h2
        id={`${s.id}-title`}
        className="mt-4 max-w-2xl text-[30px] leading-[1.1] font-[500] tracking-[-0.03em] text-balance sm:text-[38px]"
      >
        {s.title}
      </h2>
      <p className="mt-4 max-w-2xl text-[16.5px] leading-[1.65] text-pretty text-muted-foreground">
        {s.body}
      </p>

      <div className="mt-10">
        {s.visual === "cli" ? (
          <CliVisual />
        ) : s.visual === "browser" ? (
          <BrowserVisual />
        ) : s.visual === "connectors" ? (
          <ConnectorsVisual />
        ) : s.shot ? (
          <div className={s.phone ? "grid items-end gap-6 sm:grid-cols-[1fr_200px]" : ""}>
            <Screenshot
              name={s.shot}
              alt={s.alt ?? ""}
              sizes="(min-width: 1200px) 860px, 100vw"
            />
            {s.phone ? (
              <Screenshot
                name="phoneFleet"
                alt="The Fleet board at phone width"
                className="mx-auto w-[200px] rounded-[26px]"
                imageClassName="rounded-[20px]"
                sizes="200px"
              />
            ) : null}
          </div>
        ) : null}
      </div>

      <ul className="mt-10 grid gap-x-8 gap-y-6 sm:grid-cols-3">
        {s.points.map((p) => (
          <li key={p.title}>
            <h3 className="text-[15px] font-[500]">{p.title}</h3>
            <p className="mt-1.5 text-[14px] leading-[1.6] text-muted-foreground">
              {p.body}
            </p>
          </li>
        ))}
      </ul>

      <div className="mt-10 flex flex-wrap items-center gap-x-6 gap-y-3">
        <Button
          size="pill"
          variant="outline"
          nativeButton={false}
          render={<a href={docs(s.docs)} />}
          className="border-border-2 bg-transparent dark:bg-transparent"
        >
          Read the docs
          <ArrowRight aria-hidden className="size-4" />
        </Button>
        {s.useCases.length ? (
          <p className="text-[13.5px] text-muted-foreground">
            <span className="text-faint">Good for: </span>
            {s.useCases.join(" · ")}
          </p>
        ) : null}
      </div>
    </section>
  )
}
