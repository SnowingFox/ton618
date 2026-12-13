import { Section, SectionHeader } from "@/components/site/primitives"
import { SteerGrid } from "@/components/site/steer-anywhere"
import { docs } from "@/lib/site"

export function Integrations() {
  return (
    <Section id="integrations" aria-labelledby="integrations-title">
      <SectionHeader
        id="integrations-title"
        eyebrow="Steer from anywhere"
        title="Work arrives where your team already talks."
        muted="Replies go back the same way."
        link={{ href: docs("integrations/github"), label: "Integrations" }}
      />
      <SteerGrid className="mt-10" />
    </Section>
  )
}
