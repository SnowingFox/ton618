"use client"

import * as React from "react"
import { Check, Copy } from "lucide-react"
import { Tabs } from "@base-ui/react/tabs"
import { cn } from "cn"
import { copyText } from "@galaxia/ui/lib/clipboard"

import { Inset, Section, SectionHeader } from "@/components/site/primitives"
import { GITHUB_URL, docs } from "@/lib/site"

const INSTALLS = [
  {
    value: "docker",
    label: "Docker",
    note: "PostgreSQL, the Go server and the web UI in one compose file. Sign in with the link it prints.",
    lines: [
      `git clone ${GITHUB_URL} && cd galaxia`,
      "docker compose up --build -d",
      "docker compose logs galaxia | grep -o 'http://[^ ]*?ls=[^ ]*'",
    ],
  },
  {
    value: "device",
    label: "Pair a device",
    note: "Connect your own computer (its repos, SSH config and agent CLIs) to a server running anywhere.",
    lines: [
      "cd server && go run ./cmd/galaxia-daemon pair \\",
      "  --server https://galaxia.example.com",
      "galaxia devices approve <code>",
    ],
  },
  {
    value: "cli",
    label: "CLI",
    note: "The galaxia CLI from npm (Node.js 20.19+). Sign in to the hosted workspace or your own server.",
    lines: [
      "npm i -g @galaxiaio/cli",
      "galaxia login --server https://ton618.ai-skills.sh",
      "galaxia fleet --attention",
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
    body: "State lives in your PostgreSQL. Local mode needs no sign-in; team mode adds email, GitHub and Google.",
  },
  {
    title: "Credentials stay on the control plane",
    body: "Cloud machines never hold provider keys or GitHub tokens. Turns get short-lived, scoped ones.",
  },
] as const

export function OpenSource() {
  return (
    <Section id="open-source" aria-labelledby="oss-title">
      <div className="grid gap-12 lg:grid-cols-[1fr_1.2fr]">
        <div>
          <SectionHeader
            id="oss-title"
            eyebrow="Open source"
            title="Yours to run."
            muted="On your hardware, under your rules."
            link={{ href: docs("get-started/install"), label: "Install guide" }}
          />
          <ul className="mt-10 flex flex-col divide-y divide-border border-y border-border">
            {POINTS.map((p) => (
              <li key={p.title} className="py-5">
                <h3 className="text-[16px] font-[500]">{p.title}</h3>
                <p className="mt-1 text-[14.5px] leading-[1.6] text-muted-foreground">
                  {p.body}
                </p>
              </li>
            ))}
          </ul>
        </div>

        <Tabs.Root
          defaultValue="docker"
          className="min-w-0 self-start rounded-[24px] bg-surface p-5 sm:p-7"
        >
          <Tabs.List
            aria-label="Install options"
            className="flex gap-5 border-b border-border"
          >
            {INSTALLS.map((i) => (
              <Tabs.Tab
                key={i.value}
                value={i.value}
                className={cn(
                  "-mb-px border-b-2 border-transparent pb-3 text-[14.5px] text-muted-foreground outline-none hover:text-foreground focus-visible:text-foreground",
                  "data-active:border-foreground data-active:text-foreground"
                )}
              >
                {i.label}
              </Tabs.Tab>
            ))}
          </Tabs.List>
          {INSTALLS.map((i) => (
            <Tabs.Panel key={i.value} value={i.value} className="outline-none">
              <p className="mt-5 min-h-[48px] text-[14.5px] leading-[1.6] text-muted-foreground">
                {i.note}
              </p>
              <CodeBlock lines={i.lines} />
            </Tabs.Panel>
          ))}
        </Tabs.Root>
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
    <Inset className="relative mt-4 bg-background dark:bg-card min-h-[128px] overflow-x-auto p-4 pr-12 font-mono text-[12.5px] leading-[1.9]">
      <button
        type="button"
        onClick={copy}
        aria-label={copied ? "Copied" : "Copy commands"}
        className="absolute top-3 right-3 grid size-8 place-items-center rounded-lg text-faint transition-colors hover:bg-accent hover:text-foreground"
      >
        {copied ? <Check className="size-4" /> : <Copy className="size-4" />}
      </button>
      {lines.map((line) => (
        <p key={line} className="whitespace-pre">
          {line.startsWith(" ") ? null : <span className="text-faint">$ </span>}
          {line}
        </p>
      ))}
    </Inset>
  )
}
