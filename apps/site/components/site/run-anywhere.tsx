import { Cloud, Laptop, Server, Smartphone } from "lucide-react"

import { Section, SectionHeader } from "@/components/site/primitives"
import { Screenshot } from "@/components/site/screenshot"
import { docs } from "@/lib/site"

const PLACES = [
  {
    icon: Laptop,
    title: "Your laptop",
    body: "Local repos and the agent CLIs you already signed in to. Each thread can get its own worktree.",
  },
  {
    icon: Server,
    title: "SSH devboxes",
    body: "Hosts from ~/.ssh/config, with a shared ControlMaster and Kerberos/GSSAPI.",
  },
  {
    icon: Cloud,
    title: "Cloud machines",
    body: "Containers on Docker or Cloudflare. They sleep when idle, wake on the next message and keep checkpoints.",
  },
  {
    icon: Smartphone,
    title: "Your phone",
    body: "The web app fits a phone screen. Check the fleet and approve a plan from anywhere.",
  },
] as const

export function RunAnywhere() {
  return (
    <Section id="run-anywhere">
      <div className="grid gap-12 lg:grid-cols-[1fr_1.15fr] lg:items-center">
        <div>
          <SectionHeader
            eyebrow="Run anywhere"
            title="Agents run where the code is."
            muted="The workbench stays the same."
            link={{ href: docs("workspace/machines"), label: "About machines" }}
          />
          <ul className="mt-10 grid gap-x-8 gap-y-7 sm:grid-cols-2">
            {PLACES.map(({ icon: Icon, title, body }) => (
              <li key={title}>
                <Icon aria-hidden className="size-[18px] text-foreground" />
                <h3 className="mt-3 text-[16px] font-[500]">{title}</h3>
                <p className="mt-1.5 text-[14.5px] leading-[1.6] text-muted-foreground">
                  {body}
                </p>
              </li>
            ))}
          </ul>
        </div>
        <div className="relative">
          <Screenshot
            name="machines"
            alt="The Machines page: a sleeping Docker cloud machine, SSH devboxes and the local device"
          />
          <Screenshot
            name="phoneFleet"
            alt="The Fleet board at phone width"
            className="absolute -bottom-10 -left-4 hidden w-[24%] rounded-[22px] sm:block lg:-left-10"
            imageClassName="rounded-[16px]"
            sizes="180px"
          />
        </div>
      </div>
    </Section>
  )
}
