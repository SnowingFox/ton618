import { Cta } from "@/components/site/cta"
import { FeatureGrid } from "@/components/site/feature-grid"
import { Hero } from "@/components/site/hero"
import { HowItWorks } from "@/components/site/how-it-works"
import { Integrations } from "@/components/site/integrations"
import { Models } from "@/components/site/models"
import { OpenSource } from "@/components/site/open-source"
import { RunAnywhere } from "@/components/site/run-anywhere"
import { SiteFooter } from "@/components/site/site-footer"
import { SiteHeader } from "@/components/site/site-header"

export default function Page() {
  return (
    <>
      <SiteHeader />
      <main id="main">
        <Hero />
        <HowItWorks />
        <FeatureGrid />
        <RunAnywhere />
        <Models />
        <Integrations />
        <OpenSource />
        <Cta />
      </main>
      <SiteFooter />
    </>
  )
}
