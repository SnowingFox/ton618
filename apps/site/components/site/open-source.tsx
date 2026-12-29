"use client"

import * as React from "react"
import { Check, Copy } from "lucide-react"
import { Tabs } from "@base-ui/react/tabs"
import { cn } from "cn"
import { copyText } from "@ton618/ui/lib/clipboard"

import { Section, SectionHeader } from "@/components/site/primitives"
import { REPO_URL, docs } from "@/lib/site"

const INSTALLS = [
  {
    value: "docker",
    label: "Docker",
    note: "PostgreSQL, the Go server and the web UI in one compose file. The last line signs your browser in.",
    lines: [
      `git clone ${REPO_URL} && cd ton618`,
      "docker compose up --build -d",
      `open "http://127.0.0.1:8618/?ls=$(docker compose exec -T ton618 cat /var/lib/ton618/local-secret)"`,
    ],
  },
  {
    value: "device",
    label: "Add a computer",
    note: "Connect your own computer, with its folders and agent CLIs. Devices → Add a device shows this command with your key.",
    lines: [
      "curl -fsSL https://ton.example.com/install.sh | sh -s -- \\",
      "  --server https://ton.example.com --key ton_dk_…",
    ],
  },
  {
    value: "source",
    label: "From source",
    note: "Bun for the apps, Go for the control plane, PostgreSQL 17 for state.",
    lines: [
      "make db-up && make install",
      "make server      # :8618",
      "make dev-desktop # or make dev-web",
    ],
  },
] as const

const POINTS = [
  {
    title: "MIT licensed",
    body: "All of it: the server, the daemon, the desktop and web apps, and the CLI.",
  },
  {
    title: "One Go server, one database",
    body: "State lives in your PostgreSQL. Local mode needs no sign-in; team mode adds email, GitHub, Google and SSO.",
  },
  {
    title: "API keys stay on the server",
    body: "They are stored encrypted. Agents in Cloud get short-lived tokens for their turn and their repository instead.",
  },
] as const

export function OpenSource() {
  return (
    <Section id="open-source" aria-labelledby="oss-title">
      <SectionHeader
        id="oss-title"
        eyebrow="Open source"
        title="Yours to run."
        lead="The server, the daemon, the apps and the CLI are one MIT-licensed repository. Run them on your hardware, under your rules."
        link={{ href: docs("get-started/self-host"), label: "Self-hosting guide" }}
      />
      <div className="mt-10 grid gap-x-14 gap-y-10 sm:mt-12 lg:grid-cols-[minmax(0,1.5fr)_minmax(0,1fr)]">
        <Tabs.Root defaultValue="docker" className="min-w-0 self-start overflow-hidden rounded-[20px] border border-border bg-card">
          <Tabs.List aria-label="Install options" className="flex gap-1 overflow-x-auto border-b border-border p-2">
            {INSTALLS.map((i) => (
              <Tabs.Tab
                key={i.value}
                value={i.value}
                className={cn(
                  "h-8 shrink-0 rounded-full px-3.5 text-[13.5px] text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring",
                  "data-active:bg-secondary data-active:text-foreground"
                )}
              >
                {i.label}
              </Tabs.Tab>
            ))}
          </Tabs.List>
          {INSTALLS.map((i) => (
            <Tabs.Panel key={i.value} value={i.value} className="p-5 outline-none sm:p-6">
              <p className="min-h-12 text-[14px] leading-6 text-pretty text-muted-foreground">{i.note}</p>
              <CodeBlock lines={i.lines} />
            </Tabs.Panel>
          ))}
        </Tabs.Root>
        <ul className="flex flex-col divide-y divide-border self-start border-y border-border">
          {POINTS.map((p) => (
            <li key={p.title} className="py-5">
              <h3 className="text-[15px] leading-6 font-medium">{p.title}</h3>
              <p className="mt-0.5 text-[14px] leading-[22px] text-pretty text-muted-foreground">{p.body}</p>
            </li>
          ))}
        </ul>
      </div>
    </Section>
  )
}

function CodeBlock({ lines }: { lines: readonly string[] }) {
  const [copied, setCopied] = React.useState(false)
  const resetTimer = React.useRef<number | undefined>(undefined)
  React.useEffect(() => () => window.clearTimeout(resetTimer.current), [])

  const copy = async () => {
    // copyText falls back to execCommand where the Clipboard API is missing (plain HTTP).
    if (!(await copyText(lines.join("\n")))) return
    setCopied(true)
    window.clearTimeout(resetTimer.current)
    resetTimer.current = window.setTimeout(() => setCopied(false), 1500)
  }

  return (
    <div className="relative mt-4 min-h-[116px] rounded-xl bg-surface dark:bg-surface-2">
      <button
        type="button"
        onClick={copy}
        aria-label={copied ? "Copied" : "Copy commands"}
        className="absolute top-2.5 right-2.5 z-[1] grid size-8 place-items-center rounded-full bg-surface text-muted-foreground dark:bg-surface-2 transition-colors hover:text-foreground"
      >
        {copied ? <Check className="size-4" /> : <Copy className="size-4" />}
      </button>
      <div className="overflow-x-auto p-4 pr-14 font-mono text-[12.5px] leading-[1.9]">
        {lines.map((line) => (
          <p key={line} className="whitespace-pre">
            {line.startsWith(" ") ? null : <span className="text-faint select-none">$ </span>}
            {line}
          </p>
        ))}
      </div>
    </div>
  )
}
