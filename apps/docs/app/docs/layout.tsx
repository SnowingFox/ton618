import { DocsLayout } from "fumadocs-ui/layouts/docs"

import { SidebarBanner } from "@/components/sidebar-banner"
import { SidebarFooter } from "@/components/sidebar-footer"
import { baseOptions } from "@/lib/layout.shared"
import { source } from "@/lib/source"

export default function Layout({ children }: LayoutProps<"/docs">) {
  const { links: _links, ...base } = baseOptions()
  return (
    <DocsLayout
      tree={source.getPageTree()}
      {...base}
      sidebar={{ banner: <SidebarBanner />, footer: <SidebarFooter />, collapsible: false }}
    >
      {children}
    </DocsLayout>
  )
}
