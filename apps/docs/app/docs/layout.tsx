import { DocsLayout } from "fumadocs-ui/layouts/docs"

import { SidebarBanner } from "@/components/sidebar-banner"
import { baseOptions } from "@/lib/layout.shared"
import { source } from "@/lib/source"

export default function Layout({ children }: LayoutProps<"/docs">) {
  return (
    <DocsLayout
      tree={source.getPageTree()}
      {...baseOptions()}
      sidebar={{ banner: <SidebarBanner />, collapsible: false }}
    >
      {children}
    </DocsLayout>
  )
}
