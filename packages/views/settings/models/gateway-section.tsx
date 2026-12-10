import * as React from "react";
import { Check, Copy } from "lucide-react";
import { useGatewayStatus } from "@ton618/core";
import {
  MagpieLogo,
  SettingsCard,
  SettingsSection,
  Skeleton,
  cn,
  copyText,
} from "@ton618/ui";
import { StatusDot } from "../settings-page-header";

function StatusLine({
  label,
  children,
  muted = false,
}: {
  label: string;
  children: React.ReactNode;
  muted?: boolean;
}): React.JSX.Element {
  return (
    <div
      className={cn(
        "flex min-h-11 items-center justify-between gap-4 px-4 py-2.5 text-label",
        muted && "opacity-55",
      )}
    >
      <span className="shrink-0 text-muted-foreground-1">{label}</span>
      <div className="flex min-w-0 items-center justify-end gap-2 text-right">
        {children}
      </div>
    </div>
  );
}

/**
 * Gateway (relay mode): ton618 never holds provider keys. Model requests go through the
 * resident `ton618-daemon` on the user's machine to their local Magpie gateway.
 */
export function GatewaySection(): React.JSX.Element {
  const gatewayQuery = useGatewayStatus();
  const status = gatewayQuery.data;
  const [copied, setCopied] = React.useState(false);

  const online = Boolean(status?.daemonOnline);
  const available = online && Boolean(status?.magpieReachable);

  const handleCopy = async () => {
    if (!status?.relayBaseUrl) return;
    if (await copyText(status.relayBaseUrl)) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    }
  };

  return (
    <SettingsSection
      title="Gateway relay"
      description="ton618 doesn’t host provider keys. Model requests are relayed through the resident ton618-daemon to the Magpie gateway on your own machine."
    >
      <SettingsCard>
        <div className="flex items-center gap-3 px-4 py-3">
          <span className="flex size-8 shrink-0 items-center justify-center rounded-lg border border-border-1 bg-section">
            <MagpieLogo size={16} />
          </span>
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span className="text-label font-medium text-foreground">
              Relay via your machine
            </span>
            <span className="text-caption text-muted-foreground-2">
              {gatewayQuery.isLoading
                ? "Checking relay…"
                : available
                  ? "Available — subscriptions and keys stay on your machine."
                  : online
                    ? "Daemon is online, but Magpie isn’t reachable."
                    : "Unavailable — start the desktop app or ton618-daemon."}
            </span>
          </div>
          <span className="inline-flex shrink-0 items-center gap-1.5 text-caption text-muted-foreground-1">
            <StatusDot tone={gatewayQuery.isLoading ? "busy" : available ? "ok" : "off"} />
            {gatewayQuery.isLoading ? "Checking" : available ? "Active" : "Unavailable"}
          </span>
        </div>

        {gatewayQuery.isLoading ? (
          <div className="flex flex-col gap-2 px-4 py-3">
            <Skeleton className="h-4 w-1/2" />
            <Skeleton className="h-4 w-2/3" />
          </div>
        ) : (
          <>
            <StatusLine label="Daemon">
              <StatusDot tone={online ? "ok" : "off"} />
              <span className="truncate text-foreground">
                {online
                  ? (status?.activeNodeName ?? "Online")
                  : "Offline"}
              </span>
            </StatusLine>
            <StatusLine label="Magpie">
              <StatusDot tone={status?.magpieReachable ? "ok" : "off"} />
              <span className="truncate text-foreground">
                {status?.magpieReachable ? "Reachable" : "Not reachable"}
              </span>
              {status?.magpieUrl && (
                <code className="truncate font-mono text-micro text-muted-foreground-2">
                  {status.magpieUrl}
                </code>
              )}
            </StatusLine>
            <StatusLine label="Relay base URL">
              <code className="min-w-0 truncate font-mono text-caption text-foreground">
                {status?.relayBaseUrl || "—"}
              </code>
              {status?.relayBaseUrl && (
                <button
                  type="button"
                  aria-label="Copy relay base URL"
                  onClick={() => void handleCopy()}
                  className="flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
                >
                  {copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
                </button>
              )}
            </StatusLine>
            <StatusLine label="Official provider" muted>
              <span className="text-muted-foreground-2">
                {status?.officialAvailable ? "Available" : "Coming later"}
              </span>
            </StatusLine>
          </>
        )}
      </SettingsCard>
    </SettingsSection>
  );
}
