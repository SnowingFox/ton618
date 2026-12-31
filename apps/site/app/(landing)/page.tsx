import { AgentsStrip } from "@/components/site/agents-strip"
import { Hero } from "@/components/site/hero"
import { MoreParts } from "@/components/site/more-parts"
import { OpenSource } from "@/components/site/open-source"
import { Plans } from "@/components/site/plans"
import { Showcases } from "@/components/site/showcases"
import { SiteFooter } from "@/components/site/site-footer"
import { SiteHeader } from "@/components/site/site-header"

export default function Page() {
  return (
    <>
      <SiteHeader />
      <main id="main">
        <Hero />
        <AgentsStrip />
        <Showcases />
        <MoreParts />
        <OpenSource />
        <Plans />
      </main>
      <SiteFooter />
    </>
  )
}
