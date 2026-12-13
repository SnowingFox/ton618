import Link from "next/link"
import { Ton618Mark } from "@ton618/ui/icons/ton618-mark"

import { Container } from "@/components/site/primitives"
import { ThemeToggle } from "@/components/site/theme-toggle"
import {
  CHANGELOG_URL,
  DOCS_URL,
  FEATURES,
  GITHUB_URL,
  ISSUES_URL,
  LICENSE_URL,
  RELEASES_URL,
  docs,
} from "@/lib/site"

type FooterLink = { label: string; href: string }

const COLUMNS: { heading: string; links: FooterLink[] }[] = [
  {
    heading: "Product",
    links: [
      { label: "All features", href: "/features" },
      ...FEATURES.slice(0, 6).map((f) => ({
        label: f.label,
        href: `/features#${f.id}`,
      })),
    ],
  },
  {
    heading: "Platform",
    links: FEATURES.slice(6).map((f) => ({
      label: f.label,
      href: `/features#${f.id}`,
    })),
  },
  {
    heading: "Docs",
    links: [
      { label: "Introduction", href: DOCS_URL },
      { label: "Quickstart", href: docs("get-started/quickstart") },
      { label: "Install", href: docs("get-started/install") },
      { label: "CLI reference", href: docs("cli") },
      { label: "Architecture", href: docs("resources/architecture") },
      { label: "FAQ", href: docs("resources/faq") },
    ],
  },
  {
    heading: "Project",
    links: [
      { label: "GitHub", href: GITHUB_URL },
      { label: "Releases", href: RELEASES_URL },
      { label: "Changelog", href: CHANGELOG_URL },
      { label: "Report an issue", href: ISSUES_URL },
      { label: "MIT License", href: LICENSE_URL },
    ],
  },
]

function FooterAnchor({ href, label }: FooterLink) {
  const cls =
    "text-[14px] text-muted-foreground transition-colors hover:text-foreground"
  if (href.startsWith("/") && !href.startsWith("/docs")) {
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
    <footer className="border-t border-border">
      <Container>
        <div className="grid gap-12 border-border py-16 sm:grid-cols-2 lg:grid-cols-[1.4fr_1fr_1fr_1fr_1fr] lg:border-x lg:px-12">
          <div className="sm:col-span-2 lg:col-span-1">
            <Link
              href="/"
              className="flex items-center gap-2.5"
              aria-label="TON 618 home"
            >
              <Ton618Mark size={22} />
              <span className="text-[15px] font-semibold tracking-[-0.03em]">
                TON 618
              </span>
            </Link>
            <p className="mt-4 max-w-[260px] text-[14px] leading-[1.6] text-muted-foreground">
              The open-source workbench for fleets of coding agents.
            </p>
            <div className="mt-6 flex items-center gap-1">
              <ThemeToggle className="-ml-2" />
            </div>
          </div>
          {COLUMNS.map((col) => (
            <nav key={col.heading} aria-label={col.heading}>
              <p className="font-mono text-[11.5px] tracking-[0.08em] text-faint uppercase">
                {col.heading}
              </p>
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
      </Container>
      <div className="border-t border-border">
        <Container>
          <div className="flex flex-col justify-between gap-2 border-border py-6 text-[13px] text-faint sm:flex-row lg:border-x lg:px-12">
            <span>© 2026 ton618 contributors · MIT License</span>
            <span>
              Named after one of the most massive black holes known.
            </span>
          </div>
        </Container>
      </div>
    </footer>
  )
}
