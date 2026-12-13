import Link from "next/link"
import { ArrowRight } from "lucide-react"
import { cn } from "cn"

export function Container({
  className,
  ...props
}: React.ComponentProps<"div">) {
  return (
    <div
      className={cn("mx-auto w-full max-w-[1200px] px-6 sm:px-8", className)}
      {...props}
    />
  )
}

/**
 * A full-width hairline with a short ink pixel at its left end. It opens every
 * section, so the page reads as one calm ruled sheet.
 */
export function Rule({ className }: { className?: string }) {
  return (
    <div aria-hidden className={cn("relative h-px w-full bg-border", className)}>
      <span className="absolute top-[-1px] left-0 h-[3px] w-[9px] bg-foreground" />
    </div>
  )
}

/**
 * A page section: the shared column, a rule on top, and generous rhythm
 * between sections. `bare` drops the rule (the first section after a hero).
 */
export function Section({
  id,
  children,
  className,
  bare = false,
  "aria-label": ariaLabel,
  "aria-labelledby": ariaLabelledBy,
}: {
  id?: string
  children: React.ReactNode
  className?: string
  bare?: boolean
  "aria-label"?: string
  "aria-labelledby"?: string
}) {
  return (
    <section
      id={id}
      aria-label={ariaLabel}
      aria-labelledby={ariaLabelledBy}
      className={cn("mt-24 scroll-mt-20 sm:mt-32", className)}
    >
      <Container>
        {bare ? null : <Rule className="mb-6" />}
        {children}
      </Container>
    </section>
  )
}

export function Eyebrow({
  className,
  ...props
}: React.ComponentProps<"p">) {
  return (
    <p
      className={cn("text-[13px] leading-5 font-medium text-muted-foreground", className)}
      {...props}
    />
  )
}

export function TextLink({
  href,
  children,
  className,
}: {
  href: string
  children: React.ReactNode
  className?: string
}) {
  const inner = (
    <>
      {children}
      <ArrowRight
        aria-hidden
        className="size-3.5 transition-transform group-hover:translate-x-0.5"
      />
    </>
  )
  const cls = cn(
    "group inline-flex shrink-0 items-center gap-1.5 text-[14px] font-medium text-foreground",
    className
  )
  if (href.startsWith("/")) {
    return (
      <Link href={href} className={cls}>
        {inner}
      </Link>
    )
  }
  return (
    <a href={href} className={cls}>
      {inner}
    </a>
  )
}

/**
 * Section heading: a small label, a calm 34px title with an optional link on
 * the right, and an optional lede under it.
 */
export function SectionHeader({
  id,
  eyebrow,
  title,
  muted,
  lead,
  link,
  className,
}: {
  id?: string
  eyebrow?: string
  title: React.ReactNode
  muted?: React.ReactNode
  lead?: React.ReactNode
  link?: { href: string; label: string }
  className?: string
}) {
  return (
    <div className={cn("grid grid-cols-[minmax(0,1fr)_auto] gap-x-8", className)}>
      {eyebrow ? <Eyebrow className="col-span-2 mb-4">{eyebrow}</Eyebrow> : null}
      <h2
        id={id}
        className="col-start-1 max-w-[760px] text-[28px] leading-[1.15] font-[550] tracking-[-0.025em] text-balance sm:text-[34px]"
      >
        {title}
        {muted ? (
          <>
            {" "}
            <span className="text-muted-foreground">{muted}</span>
          </>
        ) : null}
      </h2>
      {link ? (
        <TextLink href={link.href} className="col-start-2 hidden self-end pb-1.5 lg:inline-flex">
          {link.label}
        </TextLink>
      ) : null}
      {lead ? (
        <p className="col-span-2 mt-4 max-w-[60ch] text-[15.5px] leading-7 text-pretty text-muted-foreground">
          {lead}
        </p>
      ) : null}
      {link ? (
        <TextLink href={link.href} className="col-span-2 mt-4 lg:hidden">
          {link.label}
        </TextLink>
      ) : null}
    </div>
  )
}

/** A raised inner surface for code blocks and small mock UI. */
export function Inset({
  className,
  ...props
}: React.ComponentProps<"div">) {
  return (
    <div
      className={cn("rounded-xl border border-border bg-surface", className)}
      {...props}
    />
  )
}
