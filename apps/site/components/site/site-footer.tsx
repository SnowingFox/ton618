import Link from "next/link"
import { Ton618Mark } from "@ton618/ui/icons/ton618-mark"

import { Container, Rule } from "@/components/site/primitives"
import { HeroActions } from "@/components/site/session-cta"
import { ThemeToggle } from "@/components/site/theme-toggle"
import {
  CHANGELOG_URL,
  DOCS_URL,
  FEATURE_PAGES,
  REPO_URL,
  ISSUES_URL,
  LATEST_RELEASE_URL,
  LICENSE_URL,
  RELEASES_URL,
  SIGNIN_URL,
  docs,
} from "@/lib/site"

type FooterLink = { label: string; href: string }

const COLUMNS: { heading: string; links: FooterLink[] }[] = [
  {
    heading: "Product",
    links: [
      { label: "All features", href: "/features" },
      ...FEATURE_PAGES.map((f) => ({ label: f.label, href: `/features/${f.slug}` })),
    ],
  },
  {
    heading: "Get started",
    links: [
      { label: "Continue in web", href: SIGNIN_URL },
      { label: "Desktop app", href: LATEST_RELEASE_URL },
      { label: "Self-host", href: "/#open-source" },
      { label: "Quickstart", href: docs("get-started/quickstart") },
    ],
  },
  {
    heading: "Docs",
    links: [
      { label: "Introduction", href: DOCS_URL },
      { label: "Install", href: docs("get-started/install") },
      { label: "CLI reference", href: docs("cli") },
      { label: "Architecture", href: docs("resources/architecture") },
      { label: "FAQ", href: docs("resources/faq") },
    ],
  },
  {
    heading: "Project",
    links: [
      { label: "GitHub", href: REPO_URL },
      { label: "Releases", href: RELEASES_URL },
      { label: "Changelog", href: CHANGELOG_URL },
      { label: "Report an issue", href: ISSUES_URL },
      { label: "MIT License", href: LICENSE_URL },
      { label: "Privacy", href: "/privacy" },
      { label: "Terms", href: "/terms" },
    ],
  },
]

function FooterAnchor({ href, label }: FooterLink) {
  const cls = "text-[13.5px] text-muted-foreground transition-colors hover:text-foreground"
  if (href.startsWith("/") && !href.startsWith("/signin")) {
    return (
      <Link href={href} className={cls}>
        {label}
      </Link>
    )
  }
  return (
    <a href={href} className={cls}>
      {label}
    </a>
  )
}

export function SiteFooter() {
  return (
    <footer className="mt-24 pb-10 sm:mt-32">
      <Container>
        <Rule />
        <div className="grid gap-x-8 gap-y-10 pt-10 lg:grid-cols-[minmax(0,1.3fr)_1px_minmax(0,4fr)]">
          <div className="flex flex-col gap-5">
            <Link href="/" className="inline-flex items-center gap-2.5" aria-label="TON 618 home">
              <Ton618Mark size={22} />
              <span className="text-[16px] font-[550] tracking-[-0.02em]">TON 618</span>
            </Link>
            <p className="max-w-[28ch] text-[14px] leading-6 text-muted-foreground">
              The open-source workbench for coding agents.
            </p>
            <HeroActions />
            <ThemeToggle className="-ml-2.5" />
          </div>
          <div aria-hidden className="hidden bg-border lg:block" />
          <div className="grid grid-cols-2 gap-x-8 gap-y-10 sm:grid-cols-4">
            {COLUMNS.map((col) => (
              <nav key={col.heading} aria-label={col.heading}>
                <p className="text-[13px] font-medium text-foreground">{col.heading}</p>
                <ul className="mt-4 flex flex-col gap-2.5">
                  {col.links.map((link) => (
                    <li key={link.label}>
                      <FooterAnchor {...link} />
                    </li>
                  ))}
                </ul>
              </nav>
            ))}
          </div>
        </div>
        <div className="mt-12 flex flex-col justify-between gap-2 border-t border-border pt-6 text-[13px] text-muted-foreground sm:flex-row">
          <span>© 2026 ton618 contributors · MIT License</span>
          <span>Named after one of the most massive black holes known.</span>
        </div>
      </Container>
    </footer>
  )
}
