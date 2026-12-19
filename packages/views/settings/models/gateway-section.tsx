import * as React from "react";
import {
  ArrowRight,
  Check,
  Copy,
  Laptop,
  Lock,
  RefreshCw,
  SlidersHorizontal,
  Unplug,
} from "lucide-react";
import {
  useBillingAccount,
  useGatewayStatus,
  useModels,
  usePlatform,
  useProviders,
  useQuotas,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  MagpieLogo,
  ProviderLogo,
  SettingsCard,
  SettingsSection,
  Skeleton,
  Ton618Mark,
  cn,
  copyText,
  toast,
  buttonVariants,
} from "@ton618/ui";
import { formatMicros } from "../../admin/admin-format";
import { AppLink } from "../../navigation";
import { StatusDot } from "../settings-page-header";
import {
  AddConnectionSheet,
  ConnectionStatusPill,
} from "./add-connection-sheet";
import {
  extractDisconnectedProviderKeys,
  mergeSubscriptions,
  modelProviderKey,
  providerLabel,
} from "./model-catalog";
import { useProviderActions } from "./use-provider-actions";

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
  const providersQuery = useProviders();
  const modelsQuery = useModels();
  const quotasQuery = useQuotas();
  const {
    refreshProvider,
    disconnectProvider,
    reconnectProvider,
    refreshingId,
    disconnectingId,
    reconnectingId,
  } = useProviderActions();

  const status = gatewayQuery.data;
  const account = billingQuery.data;
  const [copied, setCopied] = React.useState(false);
  const [magpieSheetOpen, setMagpieSheetOpen] = React.useState(false);

  const disconnectedKeys = React.useMemo(
    () => extractDisconnectedProviderKeys(providersQuery.data ?? []),
    [providersQuery.data],
  );
  const subscriptions = React.useMemo(
    () => mergeSubscriptions(quotasQuery.data ?? [], disconnectedKeys),
    [quotasQuery.data, disconnectedKeys],
  );
  const magpieModelCount = React.useMemo(
    () =>
      (modelsQuery.data ?? []).filter(
        (m) => m.routeKind === "magpie" || m.routeId === "magpie",
      ).length,
    [modelsQuery.data],
  );

  const magpieDisconnected = disconnectedKeys.has("magpie");
  const online = Boolean(status?.daemonOnline);
  const available = !magpieDisconnected && online && Boolean(status?.magpieReachable);
  const officialActive = Boolean(status?.officialAvailable);
  // No Official provider on this server (TON618_OFFICIAL_ROUTES=off): no Official card at all.
  const officialOff = Boolean(status?.officialOff);
  // Older servers don't send officialConfigured; treat "available" as configured there.
  const officialConfigured = status?.officialConfigured ?? officialActive;
  const officialModels = React.useMemo(
    () => (modelsQuery.data ?? []).filter((m) => m.routeKind === "official"),
    [modelsQuery.data],
  );
  const officialMakers = React.useMemo(() => {
    const seen = new Map<string, number>();
    for (const m of officialModels) {
      const key = modelProviderKey(m);
      seen.set(key, (seen.get(key) ?? 0) + 1);
    }
    return [...seen.entries()].map(([key, count]) => ({ key, count }));
  }, [officialModels]);
  const isDesktop = platform.isDesktop;

  const magpieRefreshing = refreshingId === "magpie";
  const magpieDisconnecting = disconnectingId === "magpie";
  const magpieReconnecting = reconnectingId === "magpie";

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

  const handleRefreshMagpie = async () => {
    try {
      const res = await refreshProvider("magpie");
      if (res.ok) {
        toast.success(
          `Refreshed Magpie · ${res.modelCount} ${res.modelCount === 1 ? "model" : "models"}`,
        );
      } else {
        toast.error(res.error || "Unable to reach local Magpie gateway");
      }
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : "Failed to refresh Magpie models",
      );
    }
  };

  const handleDisconnectMagpie = async () => {
    try {
      await disconnectProvider("magpie");
      toast.success("Disconnected Magpie");
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : "Failed to disconnect Magpie",
      );
    }
  };

  const handleReconnectMagpie = async () => {
    try {
      const res = await reconnectProvider("magpie");
      const count = res.modelCount ?? 0;
      toast.success(
        count > 0
          ? `Reconnected Magpie · ${count} ${count === 1 ? "model" : "models"}`
          : "Reconnected Magpie",
      );
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : "Failed to reconnect Magpie",
      );
    }
  };

  return (
    <SettingsSection
      title="Gateways & relay"
      description={
        officialOff
          ? "Relay your private local Magpie from TON 618 Desktop at $0."
          : "Use the platform Official Gateway billed to workspace credits, or relay your private local Magpie from TON 618 Desktop at $0."
      }
    >
      <div className="flex flex-col gap-3">
        {/* Card 1: TON 618 Official Gateway */}
        {!officialOff && (
          <SettingsCard>
            <div className="flex items-center gap-3 px-4 py-3.5">
              <span className="flex size-9 shrink-0 items-center justify-center">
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
                      ? "Claude, GPT, Grok, Gemini, Kimi, GLM, DeepSeek, Qwen and MiniMax at provider list price, billed to workspace credits."
                      : officialConfigured
                        ? (status?.officialReason ??
                          "The Official gateway upstream isn't answering right now. Models stay listed and come back when it does.")
                        : "Official gateway not configured: the server admin sets TON618_OFFICIAL_UPSTREAM_URL. Until then the Official models are listed but disabled."}
                </span>
              </div>
              <ConnectionStatusPill
                tone={
                  gatewayQuery.isLoading
                    ? "busy"
                    : officialActive
                      ? "connected"
                      : "muted"
                }
                label={
                  gatewayQuery.isLoading
                    ? "Checking"
                    : officialActive
                      ? "Connected"
                      : officialConfigured
                        ? "Unavailable"
                        : "Not set up"
                }
              />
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
                {officialMakers.length > 0 && (
                  <StatusLine label="Models">
                    <span className="flex min-w-0 flex-wrap items-center justify-end gap-1.5">
                      {officialMakers.map((m) => (
                        <span
                          key={m.key}
                          title={`${providerLabel(m.key)} · ${m.count} ${m.count === 1 ? "model" : "models"}`}
                          className={cn(
                            "inline-flex h-5 items-center gap-1 rounded-md bg-secondary/70 px-1.5 text-micro text-muted-foreground-1",
                            !officialActive && "opacity-60",
                          )}
                        >
                          <ProviderLogo provider={m.key} size={11} mono />
                          <span>{providerLabel(m.key)}</span>
                        </span>
                      ))}
                    </span>
                  </StatusLine>
                )}
                {!officialActive && (
                  <StatusLine label="Meanwhile">
                    <span className="text-caption text-muted-foreground-2">
                      Run these models on your own API key (Add connection → API keys)
                    </span>
                  </StatusLine>
                )}
              </>
            )}
          </SettingsCard>
        )}

        {/* Card 2: Personal Desktop Magpie Relay */}
        <SettingsCard>
          <div className="flex items-center gap-3 px-4 py-3.5">
            <span
              className={cn(
                "flex size-9 shrink-0 items-center justify-center transition-opacity",
                magpieDisconnected && "opacity-50",
              )}
            >
              <MagpieLogo size={16} />
            </span>
            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <div className="flex flex-wrap items-center gap-2">
                <span
                  className={cn(
                    "text-label font-medium",
                    magpieDisconnected
                      ? "text-muted-foreground-1"
                      : "text-foreground",
                  )}
                >
                  Personal Desktop Magpie Relay
                </span>
                {!isDesktop && !available && !magpieDisconnected && (
                  <span className="inline-flex h-5 shrink-0 items-center gap-1 rounded-full bg-secondary/75 px-2 text-[10.5px] font-medium text-muted-foreground-2">
                    <Laptop className="size-2.5" />
                    <span>Desktop only</span>
                  </span>
                )}
              </div>
              <span className="text-caption text-muted-foreground-2">
                {magpieDisconnected
                  ? "Disconnected — local Magpie models are hidden until you reconnect."
                  : available && !isDesktop
                    ? "Relaying local Magpie through your TON 618 Desktop app · $0 fee · Owner-only."
                    : "$0 platform fee · Strictly private to your account — never shared with teammates."}
              </span>
            </div>
            <ConnectionStatusPill
              tone={
                magpieDisconnected
                  ? "disconnected"
                  : gatewayQuery.isLoading
                    ? "busy"
                    : available
                      ? "connected"
                      : "muted"
              }
              label={
                magpieDisconnected
                  ? "Off"
                  : gatewayQuery.isLoading
                    ? "Checking"
                    : available
                      ? "Connected"
                      : "Offline"
              }
            />
          </div>

          {/* Only show Desktop helper note when offline on web */}
          {!isDesktop && !available && !magpieDisconnected && (
            <div className="px-4 py-3">
              <div className="flex items-start gap-2.5 rounded-xl bg-secondary/45 px-3.5 py-2.5 text-caption text-muted-foreground-1">
                <Laptop className="mt-0.5 size-3.5 shrink-0 text-muted-foreground-2" />
                <span>
                  Install or open TON 618 Desktop to relay your local Magpie.
                  Subscriptions and tokens never leave your machine.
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
              <StatusLine label="Privacy & fee" muted={magpieDisconnected}>
                <Lock className="size-3 shrink-0 text-muted-foreground-2" />
                <span className="text-caption text-foreground">
                  Owner-only · $0 markup
                </span>
              </StatusLine>
              <StatusLine label="Desktop relay" muted={magpieDisconnected}>
                <StatusDot tone={online ? "ok" : "off"} />
                <span className="truncate text-foreground">
                  {online ? (status?.activeNodeName ?? "Online") : "Offline"}
                </span>
              </StatusLine>
              <StatusLine label="Local Magpie" muted={magpieDisconnected}>
                <StatusDot
                  tone={
                    !magpieDisconnected && status?.magpieReachable
                      ? "ok"
                      : "off"
                  }
                />
                <span className="truncate text-foreground">
                  {magpieDisconnected
                    ? "Off"
                    : status?.magpieReachable
                      ? "Reachable"
                      : "Not reachable"}
                </span>
                {!magpieDisconnected && status?.magpieUrl && (
                  <code className="truncate font-mono text-micro text-muted-foreground-2">
                    {status.magpieUrl}
                  </code>
                )}
              </StatusLine>
              {!magpieDisconnected && (
                <StatusLine label="Models">
                  <span className="text-caption text-foreground tabular-nums">
                    {modelsQuery.isLoading
                      ? "…"
                      : `${magpieModelCount} ${magpieModelCount === 1 ? "model" : "models"}`}
                  </span>
                </StatusLine>
              )}
              <StatusLine label="Relay base URL" muted={magpieDisconnected}>
                <code className="min-w-0 truncate font-mono text-caption text-foreground">
                  {status?.relayBaseUrl || "—"}
                </code>
                {status?.relayBaseUrl && (
                  <Button variant="ghost"
                    type="button"
                    aria-label="Copy relay base URL"
                    onClick={() => void handleCopy()}
                    className="flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
                  >
                    {copied ? (
                      <Check className="size-3.5 text-emerald-600 dark:text-emerald-400" />
                    ) : (
                      <Copy className="size-3.5" />
                    )}
                  </Button>
                )}
              </StatusLine>

              {/* Action bar: Refresh models, Manage, Disconnect / Reconnect */}
              <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3">
                {magpieDisconnected ? (
                  <>
                    <span className="text-caption text-muted-foreground-2">
                      Reconnect to resume syncing models from local Magpie.
                    </span>
                    <Button variant="ghost"
                      type="button"
                      disabled={magpieReconnecting}
                      onClick={() => void handleReconnectMagpie()}
                      className={buttonVariants({ variant: "outline" })}
                    >
                      {magpieReconnecting ? (
                        <DotGridLoader size={11} />
                      ) : (
                        <RefreshCw className="size-3.5" />
                      )}
                      <span>
                        {magpieReconnecting ? "Reconnecting…" : "Reconnect"}
                      </span>
                    </Button>
                  </>
                ) : (
                  <>
                    <div className="flex flex-wrap items-center gap-2">
                      <Button variant="ghost"
                        type="button"
                        disabled={magpieRefreshing}
                        onClick={() => void handleRefreshMagpie()}
                        className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg bg-secondary/75 px-3 text-caption font-medium text-foreground transition-colors hover:bg-secondary disabled:pointer-events-none disabled:opacity-50"
                      >
                        <RefreshCw
                          className={cn(
                            "size-3.5 text-muted-foreground-1",
                            magpieRefreshing && "animate-spin",
                          )}
                        />
                        <span>
                          {magpieRefreshing ? "Refreshing…" : "Refresh models"}
                        </span>
                      </Button>
                      <Button variant="ghost"
                        type="button"
                        onClick={() => setMagpieSheetOpen(true)}
                        className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg px-2.5 text-caption font-medium text-muted-foreground-1 transition-colors hover:bg-secondary/60 hover:text-foreground"
                      >
                        <SlidersHorizontal className="size-3.5" />
                        <span>Manage</span>
                      </Button>
                    </div>
                    <Button variant="ghost"
                      type="button"
                      disabled={magpieDisconnecting}
                      onClick={() => void handleDisconnectMagpie()}
                      className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg px-2.5 text-caption font-medium text-muted-foreground-2 transition-colors hover:bg-destructive-soft/50 hover:text-destructive disabled:pointer-events-none disabled:opacity-50"
                    >
                      {magpieDisconnecting ? (
                        <DotGridLoader size={11} />
                      ) : (
                        <Unplug className="size-3.5" />
                      )}
                      <span>
                        {magpieDisconnecting ? "Disconnecting…" : "Disconnect"}
                      </span>
                    </Button>
                  </>
                )}
              </div>
            </>
          )}
        </SettingsCard>
      </div>

      <AddConnectionSheet
        open={magpieSheetOpen}
        onOpenChange={setMagpieSheetOpen}
        initialPresetId="magpie"
        subscriptions={subscriptions}
        magpieReachable={available}
        magpieUrl={status?.magpieUrl}
        disconnectedProviders={disconnectedKeys}
      />
    </SettingsSection>
  );
}
