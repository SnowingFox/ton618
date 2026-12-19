import type { Metadata, Viewport } from "next"
import localFont from "next/font/local"
import { RootProvider } from "fumadocs-ui/provider/next"

import "./global.css"

// The same self-hosted variable faces the app and the site ship.
const inter = localFont({
  src: "../../../packages/ui/assets/fonts/InterVariable.woff2",
  variable: "--font-inter",
  weight: "100 900",
  display: "swap",
})

const geistMono = localFont({
  src: "../../../packages/ui/assets/fonts/GeistMono-Variable.woff2",
  variable: "--font-geist-mono",
  weight: "100 900",
  display: "swap",
})

export const metadata: Metadata = {
  title: {
    template: "%s · Galaxia Docs",
    default: "Galaxia Docs",
  },
  description:
    "Documentation for Galaxia: run and supervise fleets of Claude Code, Codex and OpenCode agents on cloud machines, devboxes or your laptop.",
}

export const viewport: Viewport = {
  themeColor: [
    { media: "(prefers-color-scheme: light)", color: "#f5f5f6" },
    { media: "(prefers-color-scheme: dark)", color: "#0e0e10" },
  ],
}

export default function Layout({ children }: LayoutProps<"/">) {
  return (
    <html
      lang="en"
      className={`${inter.variable} ${geistMono.variable} antialiased`}
      suppressHydrationWarning
    >
      <body className="flex min-h-screen flex-col">
        <RootProvider>{children}</RootProvider>
      </body>
    </html>
  )
}
