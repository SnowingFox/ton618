import type { Metadata } from "next"
import Link from "next/link"
import { notFound } from "next/navigation"

import { FEATURE_PAGE_CONTENT } from "@/components/site/feature-pages"
import { HeroLabel, PageHero } from "@/components/site/page-hero"
import { JumpLinks, PageLinks } from "@/components/site/page-links"
import { Section, SectionHeader, TextLink } from "@/components/site/primitives"
import { ProductWindow } from "@/components/site/product-window"
import { HeroActions } from "@/components/site/session-cta"
import { SiteFooter } from "@/components/site/site-footer"
import { SiteHeader } from "@/components/site/site-header"
import { WorkstreamDiagram } from "@/components/site/workstream/workstream-diagram"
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
        <PageHero
          label={<HeroLabel name={page.eyebrow}><Link href="/features" className="transition-colors hover:text-foreground">Features</Link></HeroLabel>}
          title={page.title}
          strong={page.lede.strong}
          rest={page.lede.rest}
          actions={<><HeroActions /><TextLink href={docs(page.docs)}>Read the docs</TextLink></>}
        >
          <ProductWindow first name={page.window.name} caption={page.window.caption} note={page.window.note} className="mt-14 sm:mt-20" />
          <JumpLinks label="Sections" parts={page.sections.map((s) => ({ id: s.id, label: s.title }))} />
        </PageHero>

        {page.sections.map((s) => (
          <Section key={s.id} id={s.id} aria-labelledby={`${s.id}-title`}>
            <SectionHeader id={`${s.id}-title`} title={s.title} lead={s.body} />
            <ul className="mt-10 grid gap-x-6 gap-y-10 md:grid-cols-2">
              {s.cards.map((c) => (
                <li key={c.title} className="min-w-0">
                  <div aria-hidden className="flex h-[300px] items-center justify-center overflow-hidden rounded-[20px] bg-[image:var(--plate)] px-5 ring-1 ring-border ring-inset sm:h-[360px] md:rounded-[28px]">
                    {c.mock}
                  </div>
                  <h3 className="mt-4 text-[15px] leading-6 font-medium">{c.title}</h3>
                  <p className="mt-0.5 max-w-[56ch] text-[14px] leading-[22px] text-pretty text-muted-foreground">{c.body}</p>
                </li>
              ))}
            </ul>
          </Section>
        ))}

        {page.slug === "captains" ? <WorkstreamDiagram /> : null}

        <Section aria-labelledby="more-title">
          <h2 id="more-title" className="mb-6 text-[13px] leading-5 text-muted-foreground">More features</h2>
          <PageLinks pages={[...others.map((p) => ({ href: `/features/${p.slug}`, label: p.label, blurb: p.blurb })), { href: "/features", label: "All features", blurb: "Twelve parts of one workbench" }]} />
        </Section>
      </main>
      <SiteFooter />
    </>
  )
}
