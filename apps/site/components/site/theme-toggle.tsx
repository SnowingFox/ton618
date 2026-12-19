"use client"

import * as React from "react"
import { Moon, Sun } from "lucide-react"
import { cn } from "cn"

const KEY = "galaxia-site-theme"

/** Light/dark switch. The pre-paint script in layout.tsx applies the stored choice. */
export function ThemeToggle({ className }: { className?: string }) {
  const [dark, setDark] = React.useState<boolean | null>(null)

  React.useEffect(() => {
    setDark(document.documentElement.classList.contains("dark"))
  }, [])

  const toggle = () => {
    const next = !document.documentElement.classList.contains("dark")
    document.documentElement.classList.toggle("dark", next)
    try {
      localStorage.setItem(KEY, next ? "dark" : "light")
    } catch {
      // Storage can be unavailable (private mode); the toggle still works.
    }
    setDark(next)
  }

  return (
    <button
      type="button"
      onClick={toggle}
      aria-label={dark ? "Switch to light theme" : "Switch to dark theme"}
      className={cn(
        "grid size-8 place-items-center rounded-[4px] text-muted-foreground transition-colors duration-100 hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/40 focus-visible:outline-none",
        className
      )}
    >
      {/* Both icons render from the first paint; CSS picks one, so nothing pops in. */}
      <Sun aria-hidden className="hidden size-[15px] dark:block" />
      <Moon aria-hidden className="size-[15px] dark:hidden" />
    </button>
  )
}
