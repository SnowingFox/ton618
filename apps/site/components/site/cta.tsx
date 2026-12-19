import { GalaxiaMark } from "@galaxia/ui/icons/galaxia-mark"

import { DitherField } from "@/components/site/dither-field"
import { Container, Rule } from "@/components/site/primitives"
import { HeroActions } from "@/components/site/session-cta"

export function Cta() {
  return (
    <section aria-labelledby="cta-title" className="mt-24 sm:mt-32">
      <Container>
        <Rule />
        <div className="relative overflow-hidden rounded-b-[28px] px-6 py-24 text-center sm:py-32">
          <DitherField className="absolute inset-0 size-full text-foreground opacity-[0.08]" />
          <div className="relative flex flex-col items-center">
            <GalaxiaMark size={48} />
            <h2
              id="cta-title"
              className="mt-8 max-w-2xl text-[34px] leading-[1.06] font-[550] tracking-[-0.035em] text-balance sm:text-[48px]"
            >
              Put a crew to work tonight.
            </h2>
            <p className="mt-5 max-w-md text-[16px] leading-[1.6] text-muted-foreground">
              Open it in the browser, install the desktop app, or run the server
              in Docker. Your first thread is a few minutes away.
            </p>
            <HeroActions className="mt-9 justify-center" />
          </div>
        </div>
      </Container>
    </section>
  )
}
