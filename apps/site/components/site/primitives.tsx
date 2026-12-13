import Link from "next/link"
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

/** A square pixel where a section rule meets the column guide lines. */
function Pip({ className }: { className?: string }) {
  return (
    <span
      aria-hidden
      className={cn(
        "absolute -top-[4px] hidden size-[7px] border border-border-2 bg-background lg:block",
        className
      )}
    />
  )
}

/**
 * A page section inside the framed column: thin vertical guides on both sides
 * and a full-width hairline on top with pixel joints, so the page reads as one
 * continuous ruled sheet.
 */
export function Section({
  id,
  children,
  className,
  innerClassName,
  ruled = true,
  "aria-label": ariaLabel,
}: {
  id?: string
  children: React.ReactNode
  className?: string
  innerClassName?: string
  ruled?: boolean
  "aria-label"?: string
}) {
  return (
    <section
      id={id}
      aria-label={ariaLabel}
      className={cn("relative", ruled && "border-t border-border", className)}
    >
      <Container>
        <div
          className={cn(
            "relative border-border py-20 sm:py-28 lg:border-x lg:px-12",
            innerClassName
          )}
        >
          {ruled ? (
            <>
              <Pip className="-left-[4px]" />
              <Pip className="-right-[4px]" />
            </>
          ) : null}
          {children}
        </div>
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
      className={cn(
        "font-mono text-[12px] font-medium tracking-[0.08em] text-muted-foreground uppercase",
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
  const inner = (
    <>
      {children}
      <ArrowRight
        aria-hidden
        className="size-4 transition-transform group-hover:translate-x-0.5"
      />
    </>
  )
  const cls = cn(
    "group inline-flex items-center gap-1.5 text-[15px] font-medium text-foreground underline-offset-4 hover:underline",
    className
  )
  if (href.startsWith("/") && !href.startsWith("/docs")) {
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
 * Two-tone section heading: the first line in full ink, the second muted.
 */
export function SectionHeader({
  eyebrow,
  title,
  muted,
  lead,
  link,
  align = "left",
  className,
}: {
  eyebrow?: string
  title: React.ReactNode
  muted?: React.ReactNode
  lead?: React.ReactNode
  link?: { href: string; label: string }
  align?: "left" | "center"
  className?: string
}) {
  return (
    <div
      className={cn(
        "flex flex-col",
        align === "center" && "items-center text-center",
        className
      )}
    >
      {eyebrow ? <Eyebrow className="mb-4">{eyebrow}</Eyebrow> : null}
      <h2 className="max-w-3xl text-[32px] leading-[1.1] font-[500] tracking-[-0.03em] text-balance sm:text-[42px]">
        {title}
        {muted ? (
          <>
            <br className="hidden sm:block" />{" "}
            <span className="text-muted-foreground">{muted}</span>
          </>
        ) : null}
      </h2>
      {lead ? (
        <p className="mt-5 max-w-2xl text-[16.5px] leading-[1.65] text-pretty text-muted-foreground">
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

/** A raised inner surface for code blocks and small mock UI. */
export function Inset({
  className,
  ...props
}: React.ComponentProps<"div">) {
  return (
    <div
      className={cn(
        "rounded-xl border border-border bg-surface",
        className
      )}
      {...props}
    />
  )
}
