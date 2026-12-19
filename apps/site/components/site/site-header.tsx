"use client"

import * as React from "react"
import Link from "next/link"
import { NavigationMenu } from "@base-ui/react/navigation-menu"
import { ArrowRight, ChevronDown, Menu } from "lucide-react"
import { cn } from "cn"
import { GalaxiaMark } from "@galaxia/ui/icons/galaxia-mark"
import { GitHubLogo } from "@galaxia/ui/icons/logos"

import { Button } from "@/components/ui/button"
import {
  Sheet,
  SheetContent,
  SheetTitle,
  SheetTrigger,
} from "@/components/ui/sheet"
import { HeaderCta, MobileCta } from "@/components/site/session-cta"
import { ThemeToggle } from "@/components/site/theme-toggle"
import { DOCS_URL, FEATURES, FEATURE_PAGES, GITHUB_URL } from "@/lib/site"

/** Nav items (TON-171): 13px muted ghost chips, 4px radius, colour-only hover at 100ms. */
const triggerCls =
  "inline-flex h-7 items-center gap-1 rounded-[4px] px-2.5 text-[13px] font-medium text-muted-foreground transition-colors duration-100 outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/40 data-popup-open:bg-accent data-popup-open:text-foreground"

export function SiteHeader() {
  const [scrolled, setScrolled] = React.useState(false)
  const [open, setOpen] = React.useState(false)

  React.useEffect(() => {
    const onScroll = () => setScrolled(window.scrollY > 8)
    onScroll()
    window.addEventListener("scroll", onScroll, { passive: true })
    return () => window.removeEventListener("scroll", onScroll)
  }, [])

  return (
    <header
      className={cn(
        // TON-171 (owner: 「site 的 header 进行一个优化」): flat, quiet bar. A 0.5px hairline fades
        // in once the page scrolls; no blur, no colour jump.
        "sticky top-0 z-40 border-b-[0.5px] bg-background transition-[border-color] duration-150 ease-out motion-reduce:transition-none",
        scrolled ? "border-border-2" : "border-transparent"
      )}
    >
      <div className="mx-auto flex h-14 w-full max-w-[1200px] items-center justify-between gap-4 px-6 sm:px-8">
        <Link
          href="/"
          className="flex items-center gap-2.5 rounded-md text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
          aria-label="Galaxia home"
        >
          <GalaxiaMark size={20} />
          <span className="text-[14px] font-semibold tracking-[-0.02em]">
            Galaxia
          </span>
        </Link>

        <NavigationMenu.Root className="hidden md:block" aria-label="Main">
          <NavigationMenu.List className="flex items-center gap-0.5">
            <NavigationMenu.Item>
              <NavigationMenu.Trigger className={triggerCls}>
                Product
                <NavigationMenu.Icon className="transition-transform duration-200 data-popup-open:rotate-180">
                  <ChevronDown aria-hidden className="size-3.5" />
                </NavigationMenu.Icon>
              </NavigationMenu.Trigger>
              <NavigationMenu.Content className="w-[min(640px,calc(100vw-40px))] p-2 transition-opacity duration-150 data-ending-style:opacity-0 data-starting-style:opacity-0">
                <div className="grid grid-cols-[1fr_220px] gap-2">
                  <ul className="grid grid-cols-2 gap-0.5">
                    {FEATURES.map((f) => (
                      <li key={f.id}>
                        <NavigationMenu.Link
                          render={<Link href={`/features#${f.id}`} />}
                          className="block rounded-lg px-3 py-2 outline-none hover:bg-accent focus-visible:bg-accent"
                        >
                          <span className="block text-[13.5px] font-medium text-foreground">
                            {f.label}
                          </span>
                          <span className="block text-[12.5px] text-muted-foreground">
                            {f.blurb}
                          </span>
                        </NavigationMenu.Link>
                      </li>
                    ))}
                  </ul>
                  <div className="flex flex-col gap-1 rounded-xl bg-surface p-2">
                    {FEATURE_PAGES.map((f) => (
                      <NavigationMenu.Link
                        key={f.slug}
                        render={<Link href={`/features/${f.slug}`} />}
                        className="block rounded-lg px-3 py-2 outline-none hover:bg-accent focus-visible:bg-accent"
                      >
                        <span className="block text-[13.5px] font-medium text-foreground">
                          {f.label}
                        </span>
                        <span className="block text-[12px] leading-snug text-muted-foreground">
                          {f.blurb}
                        </span>
                      </NavigationMenu.Link>
                    ))}
                    <NavigationMenu.Link
                      render={<Link href="/features" />}
                      className="group mt-auto flex items-center gap-2 rounded-lg px-3 py-2 text-[13.5px] font-medium outline-none hover:bg-accent focus-visible:bg-accent"
                    >
                      <GalaxiaMark size={16} />
                      All features
                      <ArrowRight
                        aria-hidden
                        className="size-3.5 transition-transform group-hover:translate-x-0.5"
                      />
                    </NavigationMenu.Link>
                  </div>
                </div>
              </NavigationMenu.Content>
            </NavigationMenu.Item>
            <NavigationMenu.Item>
              <NavigationMenu.Link
                render={<a href={DOCS_URL} />}
                className={triggerCls}
              >
                Docs
              </NavigationMenu.Link>
            </NavigationMenu.Item>
            <NavigationMenu.Item>
              <NavigationMenu.Link
                render={<Link href="/#plans" />}
                className={triggerCls}
              >
                Plans
              </NavigationMenu.Link>
            </NavigationMenu.Item>
            <NavigationMenu.Item>
              <NavigationMenu.Link
                render={<a href={GITHUB_URL} />}
                className={triggerCls}
              >
                GitHub
              </NavigationMenu.Link>
            </NavigationMenu.Item>
          </NavigationMenu.List>

          <NavigationMenu.Portal>
            <NavigationMenu.Positioner
              sideOffset={10}
              collisionPadding={{ left: 20, right: 20 }}
              className="z-50 h-(--positioner-height) w-(--positioner-width) max-w-(--available-width)"
            >
              <NavigationMenu.Popup className="relative h-(--popup-height) w-(--popup-width) origin-(--transform-origin) overflow-hidden rounded-xl border-[0.5px] border-border-2 bg-popover text-popover-foreground shadow-[0_6px_18px_oklch(0_0_0/0.04),0_3px_9px_oklch(0_0_0/0.04),0_1px_1px_oklch(0_0_0/0.05)] transition-[opacity,transform] duration-150 ease-[cubic-bezier(0.22,1,0.36,1)] data-ending-style:scale-[0.97] data-ending-style:opacity-0 data-starting-style:scale-[0.97] data-starting-style:opacity-0 motion-reduce:data-ending-style:scale-100 motion-reduce:data-starting-style:scale-100 dark:shadow-[0_3px_8px_oklch(0_0_0/0.14),0_2px_5px_oklch(0_0_0/0.13),0_1px_1px_oklch(0_0_0/0.13)]">
                <NavigationMenu.Viewport className="relative size-full overflow-hidden" />
              </NavigationMenu.Popup>
            </NavigationMenu.Positioner>
          </NavigationMenu.Portal>
        </NavigationMenu.Root>

        <div className="flex items-center gap-1.5">
          <ThemeToggle />
          <a
            href={GITHUB_URL}
            aria-label="Galaxia on GitHub"
            className="hidden size-8 place-items-center rounded-[4px] text-muted-foreground transition-colors duration-100 hover:bg-accent hover:text-foreground sm:grid md:hidden"
          >
            <GitHubLogo size={15} />
          </a>
          <HeaderCta className="hidden sm:flex" />
          <Sheet open={open} onOpenChange={setOpen}>
            <SheetTrigger
              render={
                <Button
                  variant="ghost"
                  size="icon"
                  className="rounded-[4px] md:hidden"
                  aria-label="Open menu"
                />
              }
            >
              <Menu className="size-[18px]" />
            </SheetTrigger>
            <SheetContent
              side="right"
              className="w-[86%] overflow-y-auto bg-background p-6"
            >
              <SheetTitle className="flex items-center gap-2.5 text-base">
                <GalaxiaMark size={20} />
                Galaxia
              </SheetTitle>
              <nav className="mt-2 flex flex-col" aria-label="Mobile">
                <p className="pt-4 pb-2 font-mono text-[11.5px] tracking-[0.08em] text-faint uppercase">
                  Features
                </p>
                <ul className="grid grid-cols-2 gap-x-4 border-b border-border pb-4">
                  {FEATURES.map((f) => (
                    <li key={f.id}>
                      <Link
                        href={`/features#${f.id}`}
                        onClick={() => setOpen(false)}
                        className="block py-1.5 text-[15px] text-muted-foreground hover:text-foreground"
                      >
                        {f.label}
                      </Link>
                    </li>
                  ))}
                </ul>
                {[
                  { href: "/features", label: "All features" },
                  ...FEATURE_PAGES.map((f) => ({ href: `/features/${f.slug}`, label: f.label })),
                  { href: DOCS_URL, label: "Docs" },
                  { href: "/#plans", label: "Plans" },
                  { href: "/#open-source", label: "Self-host" },
                  { href: GITHUB_URL, label: "GitHub" },
                ].map((link) =>
                  link.href.startsWith("/") ? (
                    <Link
                      key={link.label}
                      href={link.href}
                      onClick={() => setOpen(false)}
                      className="border-b border-border py-3.5 text-lg text-foreground"
                    >
                      {link.label}
                    </Link>
                  ) : (
                    <a
                      key={link.label}
                      href={link.href}
                      onClick={() => setOpen(false)}
                      className="border-b border-border py-3.5 text-lg text-foreground"
                    >
                      {link.label}
                    </a>
                  )
                )}
              </nav>
              <MobileCta />
            </SheetContent>
          </Sheet>
        </div>
      </div>
    </header>
  )
}
