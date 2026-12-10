"use client"

import * as React from "react"
import { Menu } from "lucide-react"
import { cn } from "cn"
import { Ton618Mark } from "@ton618/ui/icons/ton618-mark"

import { Button } from "@/components/ui/button"
import {
  Sheet,
  SheetContent,
  SheetTitle,
  SheetTrigger,
} from "@/components/ui/sheet"
import { GITHUB_URL, NAV_LINKS, RELEASES_URL } from "@/lib/site"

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
        "sticky top-0 z-40 border-b transition-colors duration-200",
        scrolled
          ? "border-border bg-background/85 backdrop-blur-xl"
          : "border-transparent bg-background"
      )}
    >
      <div className="mx-auto flex h-16 w-full max-w-[1200px] items-center justify-between px-5 sm:px-8">
        <a
          href="#top"
          className="flex items-center gap-2.5 text-foreground"
          aria-label="TON 618 home"
        >
          <Ton618Mark size={22} />
          <span className="text-[15px] font-semibold tracking-[-0.02em]">
            TON 618
          </span>
        </a>

        <nav className="hidden items-center gap-7 md:flex" aria-label="Main">
          {NAV_LINKS.map((link) => (
            <a
              key={link.href}
              href={link.href}
              className="text-[14.5px] text-muted-foreground transition-colors hover:text-foreground"
            >
              {link.label}
            </a>
          ))}
        </nav>

        <div className="flex items-center gap-2">
          <a
            href={GITHUB_URL}
            className="hidden px-3 text-[14.5px] text-muted-foreground transition-colors hover:text-foreground sm:inline"
          >
            GitHub
          </a>
          <Button
            size="pill"
            nativeButton={false}
            render={<a href={RELEASES_URL} />}
          >
            Download
          </Button>
          <Sheet open={open} onOpenChange={setOpen}>
            <SheetTrigger
              render={
                <Button
                  variant="ghost"
                  size="icon-lg"
                  className="md:hidden"
                  aria-label="Open menu"
                />
              }
            >
              <Menu className="size-5" />
            </SheetTrigger>
            <SheetContent side="right" className="w-[82%] bg-background p-6">
              <SheetTitle className="flex items-center gap-2.5 text-base">
                <Ton618Mark size={20} />
                TON 618
              </SheetTitle>
              <nav className="mt-6 flex flex-col" aria-label="Mobile">
                {[...NAV_LINKS, { href: GITHUB_URL, label: "GitHub" }].map(
                  (link) => (
                    <a
                      key={link.href}
                      href={link.href}
                      onClick={() => setOpen(false)}
                      className="border-b border-border py-3.5 text-lg text-foreground"
                    >
                      {link.label}
                    </a>
                  )
                )}
              </nav>
            </SheetContent>
          </Sheet>
        </div>
      </div>
    </header>
  )
}
