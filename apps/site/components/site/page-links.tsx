import Link from "next/link"
import { ArrowRight } from "lucide-react"

/** Links to other pages of the site, one hairline each. */
export function PageLinks({ pages }: { pages: readonly { href: string; label: string; blurb: string }[] }) {
  return (
    <ul className="border-b border-border">
      {pages.map((p) => (
        <li key={p.href} className="border-t border-border">
          <Link href={p.href} className="group grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-6 py-4 text-[15px] leading-6 outline-none focus-visible:ring-2 focus-visible:ring-ring sm:grid-cols-[220px_minmax(0,1fr)_auto]">
            <span className="font-medium">{p.label}</span>
            <span className="col-start-1 text-muted-foreground sm:col-start-2">{p.blurb}</span>
            <ArrowRight aria-hidden className="col-start-2 row-start-1 size-4 text-muted-foreground transition-transform group-hover:translate-x-0.5 group-hover:text-foreground sm:col-start-3" />
          </Link>
        </li>
      ))}
    </ul>
  )
}

/** Jumps to the parts of a long page. */
export function JumpLinks({ label, parts }: { label: string; parts: readonly { id: string; label: string }[] }) {
  return (
    <nav aria-label={label} className="mt-14 border-y border-border py-4 sm:mt-20">
      <ul className="flex flex-wrap gap-x-7 gap-y-2.5 text-[14px] leading-6">
        {parts.map((p) => (
          <li key={p.id}><a href={`#${p.id}`} className="text-muted-foreground transition-colors hover:text-foreground">{p.label}</a></li>
        ))}
      </ul>
    </nav>
  )
}
