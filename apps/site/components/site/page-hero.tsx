import { Container } from "./primitives"
import { StarfieldBackdrop } from "./starfield-backdrop"

/**
 * The top of a page: a small line, a large headline on the left, a short text in two tones on the
 * right, the actions, and the quiet starfield behind it. `children` follow in the same column.
 */
export function PageHero({ label, title, strong, rest, actions, children }: {
  label: React.ReactNode
  title: string
  strong: string
  rest: string
  actions?: React.ReactNode
  children?: React.ReactNode
}) {
  return (
    <header id="top" className="relative overflow-hidden">
      <StarfieldBackdrop />
      <Container className="relative pt-16 sm:pt-[72px]">
        <div className="mb-7 flex min-h-5 flex-wrap items-center gap-x-4 gap-y-2 text-[13px] leading-5">{label}</div>
        <div className="grid gap-x-6 gap-y-6 lg:grid-cols-12 lg:grid-rows-[auto_1fr] lg:gap-y-0">
          <h1 className="text-[44px] leading-[1.02] font-[500] tracking-[-0.045em] text-balance sm:text-[60px] lg:col-span-7 lg:row-start-1 lg:text-[68px]">{title}</h1>
          <p className="max-w-[44ch] text-[18px] leading-[30px] text-pretty text-muted-foreground lg:col-span-4 lg:col-start-9 lg:row-span-2 lg:row-start-1 lg:pt-2">
            <span className="text-foreground">{strong}</span> {rest}
          </p>
          {actions ? <div className="flex flex-wrap items-center gap-x-6 gap-y-4 lg:col-span-7 lg:row-start-2 lg:mt-8">{actions}</div> : null}
        </div>
        {children}
      </Container>
    </header>
  )
}

/** The page's name and, after a hairline, what it belongs to. */
export function HeroLabel({ name, children }: { name: string; children?: React.ReactNode }) {
  return (
    <>
      <span className="font-[550] text-foreground">{name}</span>
      {children ? <span className="border-l border-border-2 pl-4 text-muted-foreground">{children}</span> : null}
    </>
  )
}
