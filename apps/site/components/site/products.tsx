import Link from "next/link"
import { cn } from "cn"

import {
  MiniBubble,
  MiniCrewList,
  MiniDiff,
  MiniMachines,
  MiniNeedsYou,
} from "@/components/site/mini-ui"
import { Section } from "@/components/site/primitives"

/**
 * The products row: three tall cards, each with a name, a tag, one line of
 * copy and a small live-looking UI that runs off the bottom edge.
 */
export function Products() {
  return (
    <Section id="products" aria-label="Products" className="mt-24 sm:mt-36">
      <p className="mb-6 text-[13px] leading-5 font-medium text-muted-foreground">Products</p>
      <ul className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:gap-5">
        <ProductCard
          href="/features/threads"
          title="Threads"
          tag="AGENT"
          body="Plan first, then steer while it works. Review the diff next to the turn that made it."
        >
          <div className="absolute inset-x-0 top-0 flex flex-col items-end gap-3">
            <MiniBubble>Rate-limit the public API.</MiniBubble>
            <MiniDiff
              className="w-full"
              file="server/router.go"
              lines={[
                { t: " ", s: "r.Use(auth())" },
                { t: "+", s: "r.Use(limit(60))" },
                { t: " ", s: "r.Use(json())" },
                { t: "+", s: "r.Get(\"/healthz\", ok)" },
              ]}
            />
          </div>
        </ProductCard>

        <ProductCard
          href="/features/captains"
          title="Captains & crew"
          tag="BOTS"
          body="A lead agent splits a goal into crew threads, reads what they hand back and asks only when it's yours."
        >
          <div className="absolute inset-x-0 top-0">
            <MiniNeedsYou className="relative z-10 mr-6" />
            <MiniCrewList
              className="-mt-2 ml-6"
              rows={[
                { title: "Migrate invoices table", meta: "Opus 5.5 · TON-12", state: "done", harness: "claude" },
                { title: "Backfill billing events", meta: "GPT-5.4 · TON-13", state: "working", harness: "codex" },
                { title: "Update the Stripe client", meta: "Opus 5.5 · TON-14", state: "working", harness: "claude" },
              ]}
            />
          </div>
        </ProductCard>

        <ProductCard
          href="/features/machines"
          title="Machines"
          tag="RUNTIME"
          body="Your laptop, SSH devboxes or cloud machines that sleep when idle. Every thread works the same on each."
          className="sm:col-span-2 lg:col-span-1"
        >
          <div className="absolute inset-x-0 top-0">
            <MiniMachines
              rows={[
                { name: "MacBook Pro", kind: "local", detail: "This device · 3 repos", state: "busy" },
                { name: "devbox-cn-2", kind: "ssh", detail: "SSH · Kerberos", state: "online" },
                { name: "cloud-large-7f2", kind: "cloud", detail: "Docker · checkpoint 4m ago", state: "sleeping" },
              ]}
            />
            <div className="mt-3 flex items-center justify-end gap-2 pr-1 font-mono text-[11px] text-faint">
              <span className="mini-pulse size-[6px] bg-foreground/60" />
              wakes on the next message
            </div>
          </div>
        </ProductCard>
      </ul>
    </Section>
  )
}

function ProductCard({
  href,
  title,
  tag,
  body,
  children,
  className,
}: {
  href: string
  title: string
  tag: string
  body: string
  children: React.ReactNode
  className?: string
}) {
  return (
    <li className={cn("min-w-0", className)}>
      <Link
        href={href}
        className="group relative flex h-[400px] flex-col overflow-hidden rounded-[28px] sm:h-[460px] bg-surface p-6 pb-0 outline-none after:pointer-events-none after:absolute after:inset-0 after:rounded-[inherit] after:bg-foreground/[0.03] after:opacity-0 after:transition-opacity after:duration-300 hover:after:opacity-100 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background sm:p-7 sm:pb-0"
      >
        <span className="relative z-[1] block pr-20">
          <span className="block text-[24px] leading-[1.15] font-[550] tracking-[-0.02em] text-foreground">
            {title}
          </span>
          <span className="mt-2.5 block max-w-[32ch] text-[14.5px] leading-[1.5] text-pretty text-muted-foreground">
            {body}
          </span>
        </span>
        <span className="absolute top-[30px] right-7 z-[1] font-mono text-[11px] leading-4 tracking-[0.04em] text-faint">
          {tag}
        </span>
        <div aria-hidden className="relative mt-8 min-h-0 flex-1">
          {children}
        </div>
      </Link>
    </li>
  )
}
