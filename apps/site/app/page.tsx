import { Captains } from "@/components/site/captains"
import { Closing, SiteFooter } from "@/components/site/closing"
import { Hero } from "@/components/site/hero"
import { Models } from "@/components/site/models"
import { Pricing } from "@/components/site/pricing"
import { Products } from "@/components/site/products"
import { RunAnywhere } from "@/components/site/run-anywhere"
import { SiteHeader } from "@/components/site/site-header"
import { UseCases } from "@/components/site/use-cases"
import { Workflow } from "@/components/site/workflow"

export default function Page() {
  return (
    <>
      <SiteHeader />
      <main>
        <Hero />
        <Products />
        <Captains />
        <Workflow />
        <UseCases />
        <Models />
        <RunAnywhere />
        <Pricing />
        <Closing />
      </main>
      <SiteFooter />
    </>
  )
}
