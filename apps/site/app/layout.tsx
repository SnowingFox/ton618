import type { Metadata, Viewport } from "next"
import localFont from "next/font/local"

import "./globals.css"

// The same self-hosted variable faces the app ships, so the site and the
// product read as one thing.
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
  title: "TON 618 — Run a fleet of coding agents from one workbench",
  description:
    "TON 618 runs Claude Code, Codex and OpenCode side by side on your laptop, your devboxes and Docker. Captains supervise the crew and only interrupt you when something needs you.",
}

export const viewport: Viewport = {
  themeColor: "#151413",
  colorScheme: "dark",
}

export default function RootLayout({
  children,
}: Readonly<{
  children: React.ReactNode
}>) {
  return (
    <html
      lang="en"
      className={`dark ${inter.variable} ${geistMono.variable} antialiased`}
    >
      <body>{children}</body>
    </html>
  )
}
