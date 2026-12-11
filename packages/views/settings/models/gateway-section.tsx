import * as React from "react";
import { ArrowRight, Check, Copy, Laptop, Lock } from "lucide-react";
import {
  useBillingAccount,
  useGatewayStatus,
  usePlatform,
} from "@ton618/core";
import {
  MagpieLogo,
  SettingsCard,
  SettingsSection,
  Skeleton,
  Ton618Mark,
  cn,
  copyText,
} from "@ton618/ui";
import { formatMicros } from "../../admin/admin-format";
import { AppLink } from "../../navigation";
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
 * Separates the managed Platform Official Gateway (workspace credits) from the
 * Personal Desktop Magpie Relay ($0 platform fee, owner-only via ton618-daemon).
 */
export function GatewaySection(): React.JSX.Element {
  const platform = usePlatform();
  const gatewayQuery = useGatewayStatus();
  const billingQuery = useBillingAccount();
  const status = gatewayQuery.data;
  const account = billingQuery.data;
  const [copied, setCopied] = React.useState(false);

  const online = Boolean(status?.daemonOnline);
  const available = online && Boolean(status?.magpieReachable);
  const officialActive = Boolean(status?.officialAvailable);
  const isDesktop = platform.isDesktop;

  const modelCreditsLeft = account
    ? Math.max(0, account.modelMicrosIncluded - account.modelMicrosUsed)
    : 0;

  const handleCopy = async () => {
    if (!status?.relayBaseUrl) return;
    if (await copyText(status.relayBaseUrl)) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    }
  };

  return (
    <SettingsSection
      title="Gateways & relay"
      description="Use the platform Official Gateway billed to workspace credits, or relay your private local Magpie from TON 618 Desktop at $0."
    >
      <div className="flex flex-col gap-3">
        {/* Card 1: TON 618 Official Gateway */}
        <SettingsCard>
          <div className="flex items-center gap-3 px-4 py-3">
            <span className="flex size-8 shrink-0 items-center justify-center rounded-md bg-secondary">
              <Ton618Mark size={16} className="text-foreground" />
            </span>
            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <span className="text-label font-medium text-foreground">
                TON 618 Official Gateway
              </span>
              <span className="text-caption text-muted-foreground-2">
                {gatewayQuery.isLoading
                  ? "Checking official gateway…"
                  : officialActive
                    ? "Active — managed access on Web & Desktop, billed to workspace credits."
                    : "Unavailable on this server — connect a BYOK endpoint or Desktop Magpie."}
              </span>
            </div>
            <span className="inline-flex shrink-0 items-center gap-1.5 text-caption text-muted-foreground-1">
              <StatusDot
                tone={
                  gatewayQuery.isLoading
                    ? "busy"
                    : officialActive
                      ? "ok"
                      : "off"
                }
              />
              {gatewayQuery.isLoading
                ? "Checking"
                : officialActive
                  ? "Active"
                  : "Unavailable"}
            </span>
          </div>

          {gatewayQuery.isLoading ? (
            <div className="flex flex-col gap-2 px-4 py-3">
              <Skeleton className="h-4 w-1/2" />
              <Skeleton className="h-4 w-2/3" />
            </div>
          ) : (
            <>
              <StatusLine label="Billing">
                {billingQuery.isLoading ? (
                  <Skeleton className="h-4 w-36" />
                ) : account ? (
                  <span className="truncate text-caption text-foreground tabular-nums">
                    {account.plan.name} ·{" "}
                    {account.modelMicrosIncluded > 0
                      ? `${formatMicros(modelCreditsLeft)} included left`
                      : `${formatMicros(account.balanceMicros)} balance`}
                  </span>
                ) : (
                  <span className="text-caption text-muted-foreground-2">
                    Billed to workspace credits
                  </span>
                )}
                <AppLink
                  to="/settings/billing"
                  className="inline-flex shrink-0 items-center gap-1 text-micro font-medium text-foreground underline-offset-4 hover:underline"
                >
                  <span>Billing</span>
                  <ArrowRight className="size-3" />
                </AppLink>
              </StatusLine>
              <StatusLine label="Scope">
                <span className="text-caption text-muted-foreground-1">
                  Workspace-wide · Web &amp; Desktop
                </span>
              </StatusLine>
            </>
          )}
        </SettingsCard>

        {/* Card 2: Personal Desktop Magpie Relay */}
        <SettingsCard>
          <div className="flex items-center gap-3 px-4 py-3">
            <span className="flex size-8 shrink-0 items-center justify-center rounded-md bg-secondary">
              <MagpieLogo size={16} />
            </span>
            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="text-label font-medium text-foreground">
                  Personal Desktop Magpie Relay
                </span>
                {!isDesktop && (
                  <span className="inline-flex h-5 shrink-0 items-center gap-1 rounded-full border-[0.5px] border-border-2 bg-secondary px-2 text-[10px] font-medium text-muted-foreground-1">
                    <Laptop className="size-2.5" />
                    <span>Desktop only</span>
                  </span>
                )}
              </div>
              <span className="text-caption text-muted-foreground-2">
                Desktop only · $0 platform fee · Strictly private to your account — never shared with teammates.
              </span>
            </div>
            <span className="inline-flex shrink-0 items-center gap-1.5 text-caption text-muted-foreground-1">
              <StatusDot
                tone={gatewayQuery.isLoading ? "busy" : available ? "ok" : "off"}
              />
              {gatewayQuery.isLoading
                ? "Checking"
                : available
                  ? "Active"
                  : "Offline"}
            </span>
          </div>

          {!isDesktop && (
            <div className="border-t-[0.5px] border-border-1 bg-section/45 px-4 py-2.5">
              <div className="flex items-start gap-2 text-caption text-muted-foreground-1">
                <Laptop className="mt-0.5 size-3.5 shrink-0 text-muted-foreground-2" />
                <span>
                  {available
                    ? "Your TON 618 Desktop app is relaying your local Magpie to this browser session. Credentials stay on your computer."
                    : "Install or open TON 618 Desktop to relay your local Magpie. Subscriptions and tokens never leave your machine."}
                </span>
              </div>
            </div>
          )}

          {gatewayQuery.isLoading ? (
            <div className="flex flex-col gap-2 px-4 py-3">
              <Skeleton className="h-4 w-1/2" />
              <Skeleton className="h-4 w-2/3" />
            </div>
          ) : (
            <>
              <StatusLine label="Privacy & fee">
                <Lock className="size-3 shrink-0 text-muted-foreground-2" />
                <span className="text-caption text-foreground">
                  Owner-only · $0 markup
                </span>
              </StatusLine>
              <StatusLine label="Desktop relay">
                <StatusDot tone={online ? "ok" : "off"} />
                <span className="truncate text-foreground">
                  {online ? (status?.activeNodeName ?? "Online") : "Offline"}
                </span>
              </StatusLine>
              <StatusLine label="Local Magpie">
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
                    {copied ? (
                      <Check className="size-3.5" />
                    ) : (
                      <Copy className="size-3.5" />
                    )}
                  </button>
                )}
              </StatusLine>
            </>
          )}
        </SettingsCard>
      </div>
    </SettingsSection>
  );
}
