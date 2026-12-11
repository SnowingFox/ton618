import { Download } from "lucide-react"
import { Ton618Mark } from "@ton618/ui/icons/ton618-mark"

import { Button } from "@/components/ui/button"
import { Container, Rule } from "@/components/site/primitives"
import { DitherField } from "@/components/site/dither-field"
import { DOCS_URL, GITHUB_URL, RELEASES_URL } from "@/lib/site"

const CHANGELOG = [
  {
    date: "Dec 10, 2026",
    title: "Instant sends that steer a running turn",
  },
  {
    date: "Dec 10, 2026",
    title: "Subagent side view with prompt, model and resume",
  },
  {
    date: "Dec 10, 2026",
    title: "Inline branch and worktree create, switch and delete",
  },
] as const

const FOOTER = [
  {
    heading: "Product",
    links: [
      { label: "Threads", href: "#product" },
      { label: "Captains", href: "#captains" },
      { label: "Workflow", href: "#features" },
      { label: "Models", href: "#models" },
      { label: "Pricing", href: "#pricing" },
    ],
  },
  {
    heading: "Developers",
    links: [
      { label: "Docs", href: DOCS_URL },
      { label: "ton CLI", href: DOCS_URL },
      { label: "REST API", href: DOCS_URL },
      { label: "Releases", href: RELEASES_URL },
    ],
  },
  {
    heading: "Project",
    links: [
      { label: "GitHub", href: GITHUB_URL },
      { label: "Issues", href: `${GITHUB_URL}/issues` },
      { label: "License", href: `${GITHUB_URL}/blob/main/LICENSE` },
    ],
  },
] as const

export function Closing() {
  return (
    <>
      <section className="pt-28 sm:pt-36">
        <Container>
          <Rule />
          <div className="mt-8 grid gap-10 lg:grid-cols-[1fr_1.4fr]">
            <div>
              <p className="text-[13px] font-semibold tracking-[0.08em] text-muted-foreground uppercase">
                Changelog
              </p>
              <h2 className="mt-3 text-[30px] leading-tight font-[520] tracking-[-0.02em]">
                Shipped this week
              </h2>
            </div>
            <ul className="divide-y divide-border border-y border-border">
              {CHANGELOG.map((entry) => (
                <li key={entry.title}>
                  <a
                    href={`${GITHUB_URL}/commits/main`}
                    className="flex flex-col gap-1 py-5 transition-opacity hover:opacity-80 sm:flex-row sm:items-baseline sm:gap-8"
                  >
                    <span className="w-28 shrink-0 text-[13.5px] text-faint tabular-nums">
                      {entry.date}
                    </span>
                    <span className="text-[17px]">{entry.title}</span>
                  </a>
                </li>
              ))}
            </ul>
          </div>
        </Container>
      </section>

      <section className="pt-28 pb-10 sm:pt-36">
        <Container>
          <div className="relative overflow-hidden rounded-[32px] bg-card px-7 py-20 text-center sm:py-28">
            <DitherField className="absolute inset-0 size-full text-foreground opacity-[0.07]" />
            <div className="relative flex flex-col items-center">
              <Ton618Mark size={40} />
              <h2 className="mt-8 max-w-2xl text-[36px] leading-[1.06] font-[520] tracking-[-0.03em] text-balance sm:text-[52px]">
                Give your agents a crew to work in.
              </h2>
              <p className="mt-5 max-w-lg text-[17px] leading-[1.6] text-muted-foreground">
                Download the desktop app, or run the server in Docker and open it
                in any browser.
              </p>
              <div className="mt-9 flex flex-wrap justify-center gap-3">
                <Button
                  size="pill-lg"
                  nativeButton={false}
                  render={<a href={RELEASES_URL} />}
                >
                  <Download className="size-[18px]" />
                  Download for macOS
                </Button>
                <Button
                  size="pill-lg"
                  variant="secondary"
                  nativeButton={false}
                  render={<a href={GITHUB_URL} />}
                >
                  Star on GitHub
                </Button>
              </div>
            </div>
          </div>
        </Container>
      </section>
    </>
  )
}

export function SiteFooter() {
  return (
    <footer className="pt-16 pb-12">
      <Container>
        <div className="grid gap-10 border-t border-border pt-12 sm:grid-cols-[1.5fr_1fr_1fr_1fr]">
          <div>
            <span className="flex items-center gap-2.5">
              <Ton618Mark size={20} />
              <span className="text-[15px] font-semibold tracking-[-0.02em]">
                TON 618
              </span>
            </span>
            <p className="mt-4 max-w-xs text-[14px] leading-[1.6] text-muted-foreground">
              A local-first workbench for running fleets of coding agents.
            </p>
          </div>
          {FOOTER.map((col) => (
            <div key={col.heading}>
              <p className="text-[13px] text-faint">{col.heading}</p>
              <ul className="mt-4 flex flex-col gap-2.5">
                {col.links.map((link) => (
                  <li key={link.label}>
                    <a
                      href={link.href}
                      className="text-[14.5px] text-muted-foreground transition-colors hover:text-foreground"
                    >
                      {link.label}
                    </a>
                  </li>
                ))}
              </ul>
            </div>
          ))}
        </div>
        <div className="mt-16 flex flex-col justify-between gap-3 text-[13px] text-faint sm:flex-row">
          <span>© 2026 TON 618 contributors · MIT License</span>
          <span>
            Named after one of the most massive black holes known. It pulls a
            lot of work in.
          </span>
        </div>
      </Container>
    </footer>
  )
}
