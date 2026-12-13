import type { Metadata, Viewport } from "next"

import { AppMount } from "./app-mount"
import { APP_BOOT_SCRIPT } from "./boot-script"
import "./app.css"

export const metadata: Metadata = {
  title: "TON 618",
  // The app is behind sign-in; keep its routes out of search results.
  robots: { index: false, follow: false },
}

export const viewport: Viewport = {
  width: "device-width",
  initialScale: 1,
  viewportFit: "cover",
}

/**
 * Root layout of the product (/new, /threads/:id, /fleet, /settings/*, ...). Same document the
 * Vite host serves: the app's styles and the appearance boot script. The app mounts here (not in
 * the page) so it survives react-router navigations; the catch-all page renders nothing.
 */
export default function AppLayout({
  children,
}: Readonly<{ children: React.ReactNode }>) {
  return (
    <html lang="en" suppressHydrationWarning>
      <head>
        <script dangerouslySetInnerHTML={{ __html: APP_BOOT_SCRIPT }} />
      </head>
      <body>
        <AppMount />
        {children}
      </body>
    </html>
  )
}
