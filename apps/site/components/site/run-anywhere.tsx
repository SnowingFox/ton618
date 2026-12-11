"use client"

import * as React from "react"
import { Check, Copy } from "lucide-react"

import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { Container, Inset, SectionHeader } from "@/components/site/primitives"

const INSTALLS = [
  {
    value: "docker",
    label: "Docker",
    note: "Postgres, the Go server and the web UI in one compose file. Open localhost:8618.",
    lines: [
      "git clone https://github.com/SnowingFox/ton618 && cd ton618",
      "docker compose up --build -d",
    ],
  },
  {
    value: "daemon",
    label: "Remote + daemon",
    note: "Run the server anywhere, then bridge your laptop's repos, SSH config and agent CLIs into it.",
    lines: ["cd server && go run ./cmd/ton618-daemon \\", "  --server wss://ton.example.com/ws/nodes"],
  },
  {
    value: "source",
    label: "From source",
    note: "Bun for the apps, Go for the control plane, Postgres 17 for state.",
    lines: ["make db-up && make install", "make server   # :8618", "make dev-web  # :5178"],
  },
] as const

const POINTS = [
  {
    title: "Local first",
    body: "One Go binary and a Postgres database. Your code never leaves the machines you choose.",
  },
  {
    title: "SSH devboxes",
    body: "Reads ~/.ssh/config, reuses ControlMaster sockets and supports Kerberos GSSAPI.",
  },
  {
    title: "Docker sandboxes",
    body: "Spin up a container per project and install the harnesses into it for you.",
  },
] as const

export function RunAnywhere() {
  return (
    <section className="pt-28 sm:pt-36">
      <Container>
        <SectionHeader
          eyebrow="Run anywhere"
          title="Your laptop, your devbox, your cloud."
          lead="Threads run on execution targets. Point one at a local folder, an SSH host or a Docker container and every agent works the same way on it."
        />

        <div className="mt-12 grid gap-3 lg:grid-cols-[1fr_1.25fr]">
          <div className="flex min-w-0 flex-col divide-y divide-border rounded-[28px] bg-card px-7">
            {POINTS.map((p) => (
              <div key={p.title} className="py-6">
                <h3 className="text-[18px] font-[500]">{p.title}</h3>
                <p className="mt-1.5 text-[15px] leading-[1.6] text-muted-foreground">
                  {p.body}
                </p>
              </div>
            ))}
          </div>

          <div className="min-w-0 rounded-[28px] border border-dashed border-border-2 p-6 sm:p-8">
            <Tabs defaultValue="docker" className="gap-5">
              <TabsList variant="line" className="gap-5">
                {INSTALLS.map((i) => (
                  <TabsTrigger
                    key={i.value}
                    value={i.value}
                    className="px-0 text-[15px]"
                  >
                    {i.label}
                  </TabsTrigger>
                ))}
              </TabsList>
              {INSTALLS.map((i) => (
                <TabsContent key={i.value} value={i.value}>
                  <p className="min-h-[48px] text-[15px] leading-[1.6] text-muted-foreground">
                    {i.note}
                  </p>
                  <CodeBlock lines={i.lines} />
                </TabsContent>
              ))}
            </Tabs>
          </div>
        </div>
      </Container>
    </section>
  )
}

function CodeBlock({ lines }: { lines: readonly string[] }) {
  const [copied, setCopied] = React.useState(false)

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(lines.join("\n"))
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1500)
    } catch {
      // Clipboard can be blocked (insecure origin); nothing to do.
    }
  }

  return (
    <Inset className="relative mt-4 min-h-[132px] overflow-x-auto p-4 pr-12 font-mono text-[13px] leading-[1.85]">
      <button
        type="button"
        onClick={copy}
        aria-label={copied ? "Copied" : "Copy commands"}
        className="absolute top-3 right-3 grid size-8 place-items-center rounded-lg text-faint transition-colors hover:bg-foreground/5 hover:text-foreground"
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
