import type { Metadata } from "next"
import Link from "next/link"
import { notFound } from "next/navigation"
import { ArrowLeft, ArrowRight } from "lucide-react"

import { Cta } from "@/components/site/cta"
import { FEATURE_PAGE_CONTENT } from "@/components/site/feature-pages"
import { Container, Rule, TextLink } from "@/components/site/primitives"
import { HeroActions } from "@/components/site/session-cta"
import { SiteFooter } from "@/components/site/site-footer"
import { SiteHeader } from "@/components/site/site-header"
import { StarfieldBackdrop } from "@/components/site/starfield-backdrop"
import { FEATURE_PAGES, type FeaturePageSlug, docs } from "@/lib/site"

export const dynamicParams = false

export function generateStaticParams() {
  return FEATURE_PAGES.map((p) => ({ slug: p.slug }))
}

function pageFor(slug: string) {
  return FEATURE_PAGE_CONTENT[slug as FeaturePageSlug] as
    | (typeof FEATURE_PAGE_CONTENT)[FeaturePageSlug]
    | undefined
}

export async function generateMetadata(
  props: PageProps<"/features/[slug]">
): Promise<Metadata> {
  const { slug } = await props.params
  const page = pageFor(slug)
  if (!page) return {}
  return { title: page.eyebrow, description: page.description }
}

export default async function FeatureDetailPage(props: PageProps<"/features/[slug]">) {
  const { slug } = await props.params
  const page = pageFor(slug)
  if (!page) notFound()

  const others = FEATURE_PAGES.filter((p) => p.slug !== page.slug)

  return (
    <>
      <SiteHeader />
      <main id="main">
        <header className="relative overflow-hidden">
          <StarfieldBackdrop />
          <Container className="relative pt-16 sm:pt-24">
            <nav aria-label="Breadcrumb" className="mb-7 flex items-center gap-2 text-[13px]">
              <Link
                href="/features"
                className="inline-flex items-center gap-1.5 text-muted-foreground transition-colors hover:text-foreground"
              >
                <ArrowLeft aria-hidden className="size-3.5" />
                Features
              </Link>
              <span aria-hidden className="text-faint">/</span>
              <span aria-current="page" className="font-mono text-[12px] tracking-[0.06em] uppercase">
                {page.eyebrow}
              </span>
            </nav>
            <div className="grid gap-6 lg:grid-cols-12 lg:gap-x-6">
              <h1 className="text-[44px] leading-[1.02] font-[600] tracking-[-0.045em] text-balance sm:text-[60px] lg:col-span-7 lg:text-[68px]">
                {page.title}
              </h1>
              <p className="max-w-[44ch] text-[18px] leading-[30px] text-pretty lg:col-span-4 lg:col-start-9 lg:pt-3">
                <span className="font-medium text-foreground">{page.lede.strong}</span>{" "}
                <span className="text-muted-foreground">{page.lede.rest}</span>
              </p>
            </div>
            <div className="mt-9 flex flex-wrap items-center gap-x-6 gap-y-4">
              <HeroActions />
              <TextLink href={docs(page.docs)}>Read the docs</TextLink>
            </div>
            <nav aria-label="Sections" className="mt-14">
              <ul className="flex flex-wrap gap-2">
                {page.sections.map((s) => (
                  <li key={s.id}>
                    <a
                      href={`#${s.id}`}
                      className="inline-flex h-8 items-center rounded-full px-3.5 text-[13.5px] text-muted-foreground ring-1 ring-border ring-inset transition-colors hover:text-foreground hover:ring-border-2"
                    >
                      {s.title}
                    </a>
                  </li>
                ))}
              </ul>
            </nav>
          </Container>
        </header>

        {page.sections.map((s) => (
          <section
            key={s.id}
            id={s.id}
            aria-labelledby={`${s.id}-title`}
            className="mt-24 scroll-mt-20 sm:mt-32"
          >
            <Container>
              <Rule className="mb-8" />
              <h2
                id={`${s.id}-title`}
                className="text-[34px] leading-[1.02] font-[650] tracking-[-0.04em] text-balance sm:text-[52px]"
              >
                {s.title}
              </h2>
              <p className="mt-4 max-w-[58ch] text-[16.5px] leading-7 text-pretty text-muted-foreground">
                {s.body}
              </p>
              <ul className="mt-10 grid gap-3 md:grid-cols-2 xl:gap-5">
                {s.cards.map((c) => (
                  <li
                    key={c.title}
                    className="flex min-w-0 flex-col overflow-hidden rounded-[24px] border border-border bg-background dark:bg-card"
                  >
                    <div
                      aria-hidden
                      className="flex h-[300px] items-center justify-center overflow-hidden bg-surface px-6 sm:h-[340px] dark:bg-background/50"
                    >
                      {c.mock}
                    </div>
                    <div className="border-t border-border p-6 sm:p-7">
                      <h3 className="text-[22px] leading-tight font-[600] tracking-[-0.025em]">
                        {c.title}
                      </h3>
                      <p className="mt-2 max-w-[48ch] text-[14.5px] leading-[1.6] text-pretty text-muted-foreground">
                        {c.body}
                      </p>
                    </div>
                  </li>
                ))}
              </ul>
            </Container>
          </section>
        ))}

        <section aria-labelledby="more-title" className="mt-24 sm:mt-32">
          <Container>
            <Rule className="mb-6" />
            <h2 id="more-title" className="text-[13px] font-medium text-muted-foreground">
              More features
            </h2>
            <ul className="mt-4 grid gap-3 sm:grid-cols-3 xl:gap-5">
              {others.map((p) => (
                <li key={p.slug}>
                  <Link
                    href={`/features/${p.slug}`}
                    className="group flex h-full flex-col rounded-[20px] border border-border p-5 transition-colors hover:border-border-2 focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
                  >
                    <span className="flex items-center justify-between text-[16px] font-medium">
                      {p.label}
                      <ArrowRight
                        aria-hidden
                        className="size-4 text-faint transition-transform group-hover:translate-x-0.5 group-hover:text-foreground"
                      />
                    </span>
                    <span className="mt-1 text-[13.5px] text-muted-foreground">{p.blurb}</span>
                  </Link>
                </li>
              ))}
              <li>
                <Link
                  href="/features"
                  className="group flex h-full flex-col rounded-[20px] bg-surface p-5 transition-colors hover:bg-surface-2 focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
                >
                  <span className="flex items-center justify-between text-[16px] font-medium">
                    All features
                    <ArrowRight
                      aria-hidden
                      className="size-4 text-faint transition-transform group-hover:translate-x-0.5 group-hover:text-foreground"
                    />
                  </span>
                  <span className="mt-1 text-[13.5px] text-muted-foreground">
                    Twelve parts of one workbench
                  </span>
                </Link>
              </li>
            </ul>
          </Container>
        </section>

        <Cta />
      </main>
      <SiteFooter />
    </>
  )
}
