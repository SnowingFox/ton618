import type { Metadata, Viewport } from "next"
import localFont from "next/font/local"

import { SessionProvider } from "@/components/site/session"

import "./globals.css"

// The same self-hosted variable faces the app ships, so the site and the
// product read as one thing.
const inter = localFont({
  src: "../../../../packages/ui/assets/fonts/InterVariable.woff2",
  variable: "--font-inter",
  weight: "100 900",
  display: "swap",
  declarations: [
    {
      prop: "unicode-range",
      value: "U+0000-245F, U+2500-2775, U+2794-1F12F, U+1F14A-10FFFF",
    },
  ],
})

const geistMono = localFont({
  src: "../../../../packages/ui/assets/fonts/GeistMono-Variable.woff2",
  variable: "--font-geist-mono",
  weight: "100 900",
  display: "swap",
})

export const metadata: Metadata = {
  title: {
    default: "TON 618: the open-source workbench for coding-agent fleets",
    template: "%s · TON 618",
  },
  description:
    "Run Claude Code, Codex and OpenCode in Cloud sandboxes, on SSH hosts or on your own computer. Captains coordinate the crew, track issues and stacked PRs, and only bring you what needs you.",
}

export const viewport: Viewport = {
  themeColor: [
    { media: "(prefers-color-scheme: light)", color: "#fcfcfd" },
    { media: "(prefers-color-scheme: dark)", color: "#0d0d0f" },
  ],
}

// Runs before paint so the stored or system theme never flashes.
const THEME_SCRIPT = `(function(){try{var t=localStorage.getItem("ton618-site-theme");var d=t?t==="dark":matchMedia("(prefers-color-scheme: dark)").matches;document.documentElement.classList.toggle("dark",d)}catch(e){}})()`

export default function RootLayout({
  children,
}: Readonly<{
  children: React.ReactNode
}>) {
  return (
    <html
      lang="en"
      suppressHydrationWarning
      className={`${inter.variable} ${geistMono.variable} antialiased`}
    >
      <head>
        <script dangerouslySetInnerHTML={{ __html: THEME_SCRIPT }} />
      </head>
      <body>
        <a
          href="#main"
          className="sr-only focus:not-sr-only focus:fixed focus:top-3 focus:left-3 focus:z-50 focus:rounded-full focus:bg-foreground focus:px-4 focus:py-2 focus:text-background"
        >
          Skip to content
        </a>
        <SessionProvider>{children}</SessionProvider>
      </body>
    </html>
  )
}
