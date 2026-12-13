import { ArrowRight } from "lucide-react"
import { Ton618Mark } from "@ton618/ui/icons/ton618-mark"

import { Button } from "@/components/ui/button"
import { DitherField } from "@/components/site/dither-field"
import { Section } from "@/components/site/primitives"
import { GITHUB_URL, docs } from "@/lib/site"

export function Cta() {
  return (
    <Section aria-label="Get started" innerClassName="lg:px-0 py-0 sm:py-0">
      <div className="relative overflow-hidden px-6 py-24 text-center sm:py-32">
        <DitherField className="absolute inset-0 size-full text-foreground opacity-[0.08]" />
        <div className="relative flex flex-col items-center">
          <Ton618Mark size={48} />
          <h2 className="mt-8 max-w-2xl text-[36px] leading-[1.06] font-[500] tracking-[-0.035em] text-balance sm:text-[54px]">
            Put a crew to work tonight.
          </h2>
          <p className="mt-5 max-w-md text-[16.5px] leading-[1.6] text-muted-foreground">
            Install the desktop app or run the server in Docker. Your first
            thread is a few minutes away.
          </p>
          <div className="mt-9 flex flex-wrap justify-center gap-3">
            <Button
              size="pill-lg"
              nativeButton={false}
              render={<a href={docs("get-started/quickstart")} />}
            >
              Read the quickstart
              <ArrowRight aria-hidden className="size-[18px]" />
            </Button>
            <Button
              size="pill-lg"
              variant="outline"
              nativeButton={false}
              render={<a href={GITHUB_URL} />}
              className="border-border-2 bg-transparent dark:bg-transparent"
            >
              Star on GitHub
            </Button>
          </div>
        </div>
      </div>
    </Section>
  )
}
