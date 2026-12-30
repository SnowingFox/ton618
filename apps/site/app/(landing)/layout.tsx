import type { Metadata, Viewport } from "next"
import localFont from "next/font/local"

import { SessionProvider } from "@/components/site/session"

import "./globals.css"

// The app's two faces, cut to the letters of these pages and to the weights 400 to 600 (fonts/README.md): 64 KB, not 414.
// Anything else, such as the Chinese of /privacy, comes from the system.
const inter = localFont({
  src: "../../fonts/InterVariable-latin.woff2",
  variable: "--font-inter",
  weight: "400 600",
  display: "swap",
  declarations: [
    {
      prop: "unicode-range",
      value: "U+0020-007E, U+00A0-017F, U+2010-2015, U+2018-201F, U+2020-2022, U+2026, U+2030, U+2032-2033, U+2039-203A, U+20AC, U+2122, U+2190-2193, U+2196-2199, U+2212, U+2318",
    },
  ],
})

const geistMono = localFont({
  src: "../../fonts/GeistMono-Variable-latin.woff2",
  variable: "--font-geist-mono",
  weight: "400 600",
  display: "swap",
  preload: false,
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
    { media: "(prefers-color-scheme: light)", color: "#f8f8f6" },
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
