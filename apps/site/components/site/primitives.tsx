import { ArrowRight } from "lucide-react"
import { cn } from "cn"

export function Container({
  className,
  ...props
}: React.ComponentProps<"div">) {
  return (
    <div
      className={cn("mx-auto w-full max-w-[1200px] px-5 sm:px-8", className)}
      {...props}
    />
  )
}

/** Hairline with a short bright tick at the left edge. */
export function Rule({ className }: { className?: string }) {
  return (
    <div aria-hidden className={cn("relative h-px w-full bg-border", className)}>
      <span className="absolute top-0 left-0 h-px w-2.5 bg-foreground" />
    </div>
  )
}

export function Eyebrow({
  className,
  ...props
}: React.ComponentProps<"p">) {
  return (
    <p
      className={cn(
        "text-[13px] font-semibold tracking-[0.08em] text-muted-foreground uppercase",
        className
      )}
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
  return (
    <a
      href={href}
      className={cn(
        "group inline-flex items-center gap-1.5 text-[15px] font-medium text-foreground transition-opacity hover:opacity-80",
        className
      )}
    >
      {children}
      <ArrowRight className="size-4 transition-transform group-hover:translate-x-0.5" />
    </a>
  )
}

export function SectionHeader({
  eyebrow,
  title,
  lead,
  link,
  className,
}: {
  eyebrow: string
  title: React.ReactNode
  lead?: React.ReactNode
  link?: { href: string; label: string }
  className?: string
}) {
  return (
    <div className={cn("flex flex-col", className)}>
      <Rule />
      <Eyebrow className="mt-8">{eyebrow}</Eyebrow>
      <h2 className="mt-3 max-w-3xl text-[34px] leading-[1.08] font-[520] tracking-[-0.025em] text-balance sm:text-[46px]">
        {title}
      </h2>
      {lead ? (
        <p className="mt-5 max-w-2xl text-[17px] leading-[1.65] text-pretty text-muted-foreground">
          {lead}
        </p>
      ) : null}
      {link ? (
        <TextLink href={link.href} className="mt-6">
          {link.label}
        </TextLink>
      ) : null}
    </div>
  )
}

/** Large rounded surface used for every feature card on the page. */
export function Panel({
  title,
  tag,
  description,
  children,
  className,
  dashed = false,
}: {
  title: React.ReactNode
  tag?: string
  description?: React.ReactNode
  children?: React.ReactNode
  className?: string
  dashed?: boolean
}) {
  return (
    <div
      className={cn(
        "relative flex min-w-0 flex-col overflow-hidden rounded-[28px] p-7 sm:p-8",
        dashed ? "border border-dashed border-border-2" : "bg-card",
        className
      )}
    >
      <div className="flex items-start justify-between gap-4">
        <h3 className="text-[26px] leading-tight font-[500] tracking-[-0.02em]">
          {title}
        </h3>
        {tag ? (
          <span className="mt-2 shrink-0 text-[11.5px] font-semibold tracking-[0.08em] text-faint uppercase">
            {tag}
          </span>
        ) : null}
      </div>
      {description ? (
        <p className="mt-3 max-w-sm text-[15.5px] leading-[1.6] text-pretty text-muted-foreground">
          {description}
        </p>
      ) : null}
      {children}
    </div>
  )
}

/** A raised inner surface for mock UI inside a panel. */
export function Inset({
  className,
  ...props
}: React.ComponentProps<"div">) {
  return (
    <div
      className={cn(
        "rounded-2xl border border-border bg-surface-2/70 shadow-[0_1px_0_0_oklch(1_0_0/0.04)_inset]",
        className
      )}
      {...props}
    />
  )
}
