import * as React from "react";
import { ArrowLeft, Check, Copy, ExternalLink, Laptop, X } from "lucide-react";
import { Button, DotGridLoader, ProviderLogo, SheetTitle, Switch, copyText, toast } from "@ton618/ui";

import type { ComputerProvider } from "@ton618/core";

const providers = {
  chatgpt: {
    title: "Sign in with ChatGPT", logo: "openai", harness: "Codex",
    description: "Approve TON 618 in your browser to use your ChatGPT plan with Codex. Your sign-in stays on this computer.",
    action: "Continue with ChatGPT",
  },
  grok: {
    title: "Sign in with Grok", logo: "xai", harness: "OpenCode",
    description: "Use your SuperGrok or X Premium plan with OpenCode. OpenCode keeps your sign-in on this computer.",
    action: "Continue with OpenCode",
  },
};

export interface ComputerSignInPanelProps {
  provider: ComputerProvider;
  device: string;
  remote?: boolean;
  disabled?: boolean;
  unavailable?: string;
  busy?: boolean;
  devicePicker?: React.ReactNode;
  background: boolean;
  onBackground: (allow: boolean) => void;
  pending?: boolean;
  connected?: string;
  error?: string;
  code?: string;
  url?: string;
  onAction: () => void;
  onBack: () => void;
  onClose: () => void;
  children?: React.ReactNode;
}

export function ComputerSignInPanel({
  provider, device, remote, disabled, unavailable, busy, devicePicker, background, onBackground, pending, connected,
  error, code, url, onAction, onBack, onClose, children,
}: ComputerSignInPanelProps) {
  const info = providers[provider];
  const [copied, setCopied] = React.useState(false);
  const open = Boolean(url && pending);
  const description = remote
    ? provider === "grok"
      ? `OpenCode keeps your sign-in on ${device}. You can enter the code on any device with SuperGrok or X Premium.`
      : `Finish this on ${device}. Approve TON 618 in the browser there. ChatGPT returns to that computer and your sign-in stays there.`
    : info.description;
  return (
    <>
      <div className="flex shrink-0 items-center gap-2.5 border-b-[0.5px] border-border-1 px-6 py-4">
        <Button variant="ghost" size="icon-xs" aria-label="Back to providers" onClick={onBack}>
          <ArrowLeft className="size-4" />
        </Button>
        <SheetTitle className="min-w-0 flex-1 truncate text-[15px] font-semibold tracking-tight">{info.title}</SheetTitle>
        <Button variant="ghost" size="icon-xs" aria-label="Close" onClick={onClose}><X className="size-4" /></Button>
      </div>
      <div className="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto p-6 text-[13px]">
        <div className="flex items-center gap-3">
          <span className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-secondary/65">
            <ProviderLogo provider={info.logo} size={19} mono />
          </span>
          <div className="min-w-0 flex-1">
            <div className="font-medium">{info.harness}</div>
            <div className="mt-0.5 flex items-center gap-1.5 text-[12px] text-muted-foreground-2">
              <Laptop className="size-3.5 shrink-0" />
              {devicePicker ?? <span className="truncate">{device}</span>}
            </div>
          </div>
        </div>
        <p className="leading-5 text-muted-foreground-1">{unavailable || connected || description}</p>
        {!unavailable && provider === "chatgpt" && (
          <div className="flex items-center gap-4">
            <div className="flex-1">
              <div id="plan-automation" className="font-medium">Allow background use</div>
              <p id="plan-automation-detail" className="mt-1 text-[12px] leading-[18px] text-muted-foreground-2">
                Captains, crew and scheduled tasks need this permission to use your ChatGPT plan while you’re away.
              </p>
            </div>
            <Switch aria-labelledby="plan-automation" aria-describedby="plan-automation-detail" checked={background} disabled={pending || busy || disabled} onCheckedChange={onBackground} />
          </div>
        )}
        {code && (
          <div className="flex flex-col gap-2">
            <p>Enter this code at <span className="break-all font-medium">{url?.replace(/^https:\/\//, "")}</span></p>
            <div className="flex items-center justify-between rounded-lg bg-secondary/65 px-3 py-2">
              <code className="select-all text-[15px] font-medium tracking-[0.12em]">{code}</code>
              <Button variant="ghost" size="icon-sm" aria-label="Copy code" onClick={async () => {
                if (await copyText(code)) setCopied(true);
                else toast.error("Select the code to copy it manually.");
              }}>{copied ? <Check className="size-4" /> : <Copy className="size-4" />}</Button>
            </div>
          </div>
        )}
        {children}
        {error && <p role="alert" className="text-[12px] text-destructive">{error}</p>}
        <div className="flex flex-wrap items-center justify-end gap-3">
          {pending && <span role="status" className="mr-auto flex items-center gap-2 text-[12px] text-muted-foreground-2">
            <DotGridLoader size={11} />Waiting for sign-in
          </span>}
          <Button variant={connected ? "outline" : "primary"} size="sm" className="h-8 px-3 text-[13px]" disabled={disabled || busy || (pending && !open)} onClick={onAction}>
            {busy && <DotGridLoader size={11} />}
            {connected ? "Disconnect" : open ? (code ? "Open xAI" : "Open ChatGPT") : info.action}
            {!connected && <ExternalLink className="size-3.5" />}
          </Button>
        </div>
      </div>
    </>
  );
}
