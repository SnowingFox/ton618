import { Cta } from "@/components/site/cta"
import { FeatureIndex } from "@/components/site/feature-index"
import { Hero } from "@/components/site/hero"
import { HowItWorks } from "@/components/site/how-it-works"
import { Integrations } from "@/components/site/integrations"
import { Models } from "@/components/site/models"
import { OffscreenPause } from "@/components/site/offscreen-pause"
import { OpenSource } from "@/components/site/open-source"
import { Plans } from "@/components/site/plans"
import { Products } from "@/components/site/products"
import { SiteFooter } from "@/components/site/site-footer"
import { SiteHeader } from "@/components/site/site-header"
import { WorkstreamDiagram } from "@/components/site/workstream/workstream-diagram"

export default function Page() {
  return (
    <>
      <SiteHeader />
      <main id="main">
        <Hero />
        <Products />
        <HowItWorks />
        <WorkstreamDiagram />
        <Integrations />
        <Models />
        <FeatureIndex />
        <OpenSource />
        <Plans />
        <Cta />
      </main>
      <SiteFooter />
      <OffscreenPause />
    </>
  )
}
