import { Check, Container as ContainerIcon, Laptop, Server } from "lucide-react"
import { QuotaSegments } from "@ton618/ui/components/widgets/quota-segments"
import {
  AnthropicLogo,
  ClaudeCodeLogo,
  CodexLogo,
  OpenAILogo,
  OpenCodeLogo,
} from "@ton618/ui/icons/logos"

import {
  Container,
  Inset,
  Panel,
  Rule,
} from "@/components/site/primitives"

export function Products() {
  return (
    <section id="product" className="pt-28 sm:pt-36">
      <Container>
        <Rule />
        <p className="mt-6 text-[15px] text-muted-foreground">Product</p>

        <div className="mt-6 grid gap-3 lg:grid-cols-2">
          <Panel
            title="Threads"
            tag="Harnesses"
            description="Claude Code, Codex and OpenCode run as real threads: live streaming, mid-turn steering and session resume."
            className="min-h-[440px]"
          >
            <HarnessMock />
          </Panel>

          <Panel
            title="Captains"
            tag="Orchestration"
            description="Long-lived supervisors that recruit crew threads, follow up on them and hand back finished work."
            className="min-h-[440px]"
          >
            <NeedsYouMock />
          </Panel>

          <Panel
            title="Targets"
            tag="Execution"
            description="Your laptop, any SSH devbox or a Docker sandbox. Threads run wherever the code lives."
            className="min-h-[440px]"
          >
            <TargetsMock />
          </Panel>

          <Panel
            title="Models"
            tag="Routing"
            description="Use the subscriptions, keys and gateways you already have. Quotas stay visible before you hit them."
            className="min-h-[440px]"
          >
            <QuotaMock />
          </Panel>

          <Panel
            dashed
            title="Your tooling"
            tag="CLI & API"
            description="Everything in the app is scriptable from the ton CLI or a plain REST and WebSocket API."
            className="lg:col-span-2"
          >
            <ApiMock />
          </Panel>
        </div>
      </Container>
    </section>
  )
}

function HarnessMock() {
  const rows = [
    {
      Logo: ClaudeCodeLogo,
      name: "Claude Code",
      protocol: "stream-json",
      note: "default",
    },
    { Logo: CodexLogo, name: "Codex", protocol: "app-server", note: null },
    { Logo: OpenCodeLogo, name: "OpenCode", protocol: "acp", note: null },
  ] as const

  return (
    <div className="mt-auto flex justify-end pt-10">
      <Inset className="w-full max-w-[360px] p-1.5">
        {rows.map(({ Logo, name, protocol, note }, i) => (
          <div
            key={name}
            className={`flex items-center gap-3 rounded-xl px-3 py-2.5 ${i === 0 ? "bg-foreground/[0.06]" : ""}`}
          >
            <Logo size={18} />
            <span className="text-[14px] font-medium">{name}</span>
            {note ? (
              <span className="rounded-full border border-border-2 px-1.5 text-[10.5px] text-muted-foreground">
                {note}
              </span>
            ) : null}
            <span className="ml-auto font-mono text-[11.5px] text-faint">
              {protocol}
            </span>
            {i === 0 ? <Check className="size-3.5 text-foreground" /> : null}
          </div>
        ))}
      </Inset>
    </div>
  )
}

function NeedsYouMock() {
  return (
    <div className="mt-auto flex flex-col items-center gap-3 pt-10">
      <Inset className="w-full max-w-[340px] px-4 py-3.5">
        <p className="text-[12px] text-faint">Atlas · needs your OK</p>
        <p className="mt-1.5 text-[15px] font-medium">
          Merge fix/export-timeouts
        </p>
        <p className="text-[13px] text-muted-foreground">
          3 crew finished · tests pass · +214 −97
        </p>
        <div className="mt-3.5 flex gap-2">
          <span className="rounded-lg border border-border-2 bg-background/60 px-2.5 py-1 text-[12.5px] font-medium">
            Approve
          </span>
          <span className="px-1 py-1 text-[12.5px] text-muted-foreground">
            Open diff
          </span>
        </div>
      </Inset>
      <p className="text-[12px] text-faint">
        11 other threads are running. None of them need you.
      </p>
    </div>
  )
}

function TargetsMock() {
  const targets = [
    {
      icon: <Laptop className="size-4" />,
      name: "Local Machine",
      detail: "macOS · claude, codex, opencode",
      ping: "local",
    },
    {
      icon: <Server className="size-4" />,
      name: "devbox-sg-02",
      detail: "SSH · Kerberos · ControlMaster",
      ping: "38 ms",
    },
    {
      icon: <ContainerIcon className="size-4" />,
      name: "sandbox-node22",
      detail: "Docker · harnesses installed",
      ping: "2 ms",
    },
  ]

  return (
    <div className="mt-auto pt-10">
      <Inset className="divide-y divide-border">
        {targets.map((t) => (
          <div key={t.name} className="flex items-center gap-3 px-4 py-3">
            <span className="grid size-8 place-items-center rounded-lg bg-background/70 text-muted-foreground">
              {t.icon}
            </span>
            <span className="flex min-w-0 flex-col leading-tight">
              <span className="text-[14px] font-medium">{t.name}</span>
              <span className="truncate text-[12px] text-faint">{t.detail}</span>
            </span>
            <span className="ml-auto flex items-center gap-1.5 font-mono text-[11.5px] text-muted-foreground tabular-nums">
              <span className="size-1.5 rounded-full bg-success" />
              {t.ping}
            </span>
          </div>
        ))}
      </Inset>
    </div>
  )
}

function QuotaMock() {
  const rows = [
    {
      Logo: AnthropicLogo,
      name: "Claude Max",
      windows: [
        { label: "5h", left: 62, reset: "2h" },
        { label: "7d", left: 81, reset: "Thu" },
      ],
    },
    {
      Logo: OpenAILogo,
      name: "ChatGPT Pro",
      windows: [
        { label: "5h", left: 38, reset: "41m" },
        { label: "7d", left: 70, reset: "Mon" },
      ],
    },
  ]

  return (
    <div className="mt-auto pt-10">
      <Inset className="divide-y divide-border">
        {rows.map(({ Logo, name, windows }) => (
          <div key={name} className="flex flex-col gap-2.5 px-4 py-3.5">
            <span className="flex items-center gap-2 text-[14px] font-medium">
              <Logo size={14} />
              {name}
              <span className="ml-auto text-[11.5px] font-normal text-faint">
                subscription
              </span>
            </span>
            <div className="grid grid-cols-2 gap-3">
              {windows.map((w) => (
                <div
                  key={w.label}
                  className="flex items-center gap-2 font-mono text-[11.5px] text-muted-foreground tabular-nums"
                >
                  <span className="w-5 text-faint">{w.label}</span>
                  <QuotaSegments percent={w.left} />
                  <span className="w-8 text-right text-foreground/90">
                    {w.left}%
                  </span>
                  <span className="text-faint">↻ {w.reset}</span>
                </div>
              ))}
            </div>
          </div>
        ))}
      </Inset>
    </div>
  )
}

function ApiMock() {
  const requests = [
    ["14:02:11", "POST", "/api/threads", "201"],
    ["14:02:09", "POST", "/api/threads/{id}/steer", "202"],
    ["14:02:04", "GET", "/api/fleet/summary", "200"],
    ["14:01:58", "POST", "/api/captains/{id}/crew", "201"],
    ["14:01:51", "GET", "/api/targets/{id}/git", "200"],
  ] as const

  return (
    <div className="mt-10 grid gap-3 md:grid-cols-2">
      <Inset className="min-w-0 overflow-x-auto p-4 font-mono text-[12.5px] leading-[1.75] whitespace-nowrap">
        <p className="mb-2 text-[11.5px] text-faint">zsh</p>
        <p>
          <span className="text-faint">$ </span>ton threads create --crew \
        </p>
        <p className="pl-4">--target devbox-sg-02 --worktree \</p>
        <p className="pl-4">--branch fix/flaky-e2e \</p>
        <p className="pl-4">
          -m <span className="text-diff-add">&quot;Find and fix the flaky checkout test&quot;</span>
        </p>
        <p className="mt-2 text-muted-foreground">
          ✓ Created thread 8f3c… as crew of Atlas
        </p>
      </Inset>
      <Inset className="min-w-0 p-4">
        <div className="flex items-center justify-between gap-3 text-[12px]">
          <span className="text-muted-foreground">Requests</span>
          <span className="flex items-center gap-1.5 text-faint">
            <span className="size-1.5 rounded-full bg-success" />
            Live · ton618-server :8618
          </span>
        </div>
        <ul className="mt-3 divide-y divide-border font-mono text-[12px]">
          {requests.map(([time, method, path, code]) => (
            <li key={time} className="flex items-center gap-3 py-2">
              <span className="text-faint tabular-nums">{time}</span>
              <span className="w-9 text-muted-foreground">{method}</span>
              <span className="truncate">{path}</span>
              <span className="ml-auto text-success">{code}</span>
            </li>
          ))}
        </ul>
      </Inset>
    </div>
  )
}
