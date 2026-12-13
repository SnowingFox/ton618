"use client"

import { ArrowRight } from "lucide-react"
import { cn } from "cn"

import { Button } from "@/components/ui/button"
import { useSession } from "@/components/site/session"
import { APP_URL, SIGNIN_URL, docs } from "@/lib/site"

/**
 * The header's primary actions. Signed in: one "Open app" button into the product (/new).
 * Signed out: "Sign in" (the app's own /signin on this origin) and "Get started". While the
 * session check is in flight both slots keep their signed-out width, so nothing shifts.
 */
export function HeaderCta({ className }: { className?: string }) {
  const session = useSession()
  const signedIn = session === "signed-in"
  const pending = session === "unknown"

  if (signedIn) {
    return (
      <Button
        size="pill"
        nativeButton={false}
        render={<a href={APP_URL} />}
        className={cn("ml-1", className)}
      >
        Open app
        <ArrowRight aria-hidden className="size-4" />
      </Button>
    )
  }

  return (
    <span
      className={cn("flex items-center gap-1.5", pending && "opacity-0", className)}
      aria-hidden={pending || undefined}
    >
      <a
        href={SIGNIN_URL}
        className="hidden h-10 items-center rounded-full px-3.5 text-[14.5px] text-muted-foreground transition-colors hover:text-foreground lg:inline-flex"
      >
        Sign in
      </a>
      <Button
        size="pill"
        nativeButton={false}
        render={<a href={docs("get-started/install")} />}
        className="ml-1"
      >
        Get started
      </Button>
    </span>
  )
}

/** Full-width variant for the mobile sheet. */
export function MobileCta() {
  const session = useSession()
  if (session === "signed-in") {
    return (
      <Button
        size="pill-lg"
        nativeButton={false}
        render={<a href={APP_URL} />}
        className="mt-6 w-full"
      >
        Open app
        <ArrowRight aria-hidden className="size-[18px]" />
      </Button>
    )
  }
  return (
    <div className="mt-6 flex flex-col gap-2">
      <Button
        size="pill-lg"
        nativeButton={false}
        render={<a href={docs("get-started/install")} />}
        className="w-full"
      >
        Get started
      </Button>
      <Button
        size="pill-lg"
        variant="outline"
        nativeButton={false}
        render={<a href={SIGNIN_URL} />}
        className="w-full border-border-2 bg-transparent dark:bg-transparent"
      >
        Sign in
      </Button>
    </div>
  )
}
