import * as React from "react";
import {
  ArrowRight,
  Check,
  ChevronDown,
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
  Pressable,
  DotGridLoader,
  MagpieLogo,
  ProviderLogo,
  SettingsCard,
  SettingsSection,
  Skeleton,
  Ton618Mark,
  cn,
  copyText,
} from "@ton618/ui";
import { connectionNotices } from "./connection-notices";
import { formatMicros } from "../../admin/admin-format";
import { hasNoOfficialModel } from "../../billing/credits-model";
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

export function GatewaySection({ ref }: { ref?: React.Ref<HTMLElement> }): React.JSX.Element | null {
  const gatewayQuery = useGatewayStatus();
  const billingQuery = useBillingAccount();
  const modelsQuery = useModels();
  const status = gatewayQuery.data;
  const account = billingQuery.data;
  // The gateway can be up for somebody else only, for example with the operator's own accounts (TON-502).
  const noneForMe = Boolean(status?.officialAvailable) && hasNoOfficialModel(modelsQuery.data);
  const checking = gatewayQuery.isLoading || modelsQuery.isLoading;
  // The list failed to load: whether there is anything for this person isn't known.
  const listMissing = Boolean(status?.officialAvailable) && !checking && !modelsQuery.data;
  const officialActive = Boolean(status?.officialAvailable) && !noneForMe && !listMissing;
  // No Official provider on this server (TON618_OFFICIAL_ROUTES=off): no Official card at all.
  const officialOff = Boolean(status?.officialOff);
  // Older servers don't send officialConfigured; treat "available" as configured there.
  const officialConfigured = status?.officialConfigured ?? Boolean(status?.officialAvailable);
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
  const modelCreditsLeft = account
    ? Math.max(0, account.modelMicrosIncluded - account.modelMicrosUsed)
    : 0;

  if (officialOff) return null;
  return (
    <SettingsSection ref={ref} className="scroll-mt-6" title="Official gateway">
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
              {checking
                ? "Checking official gateway…"
                : noneForMe
                  ? "It has no models for you yet. Your own subscriptions and API keys work without it."
                  : listMissing
                    ? "Your models couldn't be loaded, so it isn't known what it has for you. Refresh to try again."
                  : officialActive
                  ? `Models with no key of your own, at provider list price, billed to ${account?.modelFree ? "your free monthly allowance, then to workspace credits" : "workspace credits"}.`
                  : officialConfigured
                    ? (status?.officialReason ??
                      "The Official gateway upstream isn't answering right now. Models stay listed and come back when it does.")
                    : "Official gateway not configured: the server admin sets TON618_OFFICIAL_UPSTREAM_URL. Until then the Official models are listed but disabled."}
            </span>
          </div>
          <ConnectionStatusPill
            tone={
              checking
                ? "busy"
                : officialActive
                  ? "connected"
                  : "muted"
            }
            label={
              checking
                ? "Checking"
                : noneForMe
                  ? "No models yet"
                  : listMissing
                    ? "Not checked"
                  : officialActive
                  ? "Connected"
                  : officialConfigured
                    ? "Unavailable"
                    : "Not set up"
            }
          />
        </div>

        {checking ? (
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
            {!officialActive && !listMissing && (
              <StatusLine label="Meanwhile">
                <span className="text-caption text-muted-foreground-2">
                  {noneForMe ? "Add an API key under Your models." : "Add an API key under Your models to use these models."}
                </span>
              </StatusLine>
            )}
          </>
        )}
      </SettingsCard>
    </SettingsSection>
  );
}

export function PersonalRelay(): React.JSX.Element {
  const platform = usePlatform();
  const gatewayQuery = useGatewayStatus();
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
        (m) => m.routeId === "magpie",
      ).length,
    [modelsQuery.data],
  );

  const magpieDisconnected = disconnectedKeys.has("magpie");
  const online = Boolean(status?.daemonOnline);
  const available = !magpieDisconnected && online && Boolean(status?.magpieReachable);
  const isDesktop = platform.isDesktop;

  const magpieRefreshing = refreshingId === "magpie";
  const magpieDisconnecting = disconnectingId === "magpie";
  const magpieReconnecting = reconnectingId === "magpie";

  const handleCopy = async () => {
    if (!status?.relayBaseUrl) return;
    if (await copyText(status.relayBaseUrl)) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    }
  };

  const notices = connectionNotices();
  const handleRefreshMagpie = async () => {
    try {
      const res = await refreshProvider("magpie");
      if (res.ok) {
        notices.success(
          `Refreshed Magpie · ${res.modelCount} ${res.modelCount === 1 ? "model" : "models"}`,
        );
      } else {
        notices.error(res.error || "Unable to reach local Magpie gateway");
      }
    } catch (err) {
      notices.error(
        err instanceof Error ? err.message : "Failed to refresh Magpie models",
      );
    }
  };

  const handleDisconnectMagpie = async () => {
    try {
      await disconnectProvider("magpie");
      notices.success("Disconnected Magpie");
    } catch (err) {
      notices.error(
        err instanceof Error ? err.message : "Failed to disconnect Magpie",
      );
    }
  };

  const handleReconnectMagpie = async () => {
    try {
      const res = await reconnectProvider("magpie");
      const count = res.modelCount ?? 0;
      notices.success(
        count > 0
          ? `Reconnected Magpie · ${count} ${count === 1 ? "model" : "models"}`
          : "Reconnected Magpie",
      );
    } catch (err) {
      notices.error(
        err instanceof Error ? err.message : "Failed to reconnect Magpie",
      );
    }
  };

  const [expanded, setExpanded] = React.useState(false);
  return (
    <>
      <Pressable
        aria-expanded={expanded}
        onClick={() => setExpanded(!expanded)}
        className="flex w-full items-center gap-3 rounded-(--radius-card) px-3 py-2.5 text-left hover:bg-card-hover/50"
      >
        <span className="flex size-6 shrink-0 items-center justify-center">
          <MagpieLogo size={16} />
        </span>
        <span className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="text-label font-medium">Personal Desktop Magpie Relay</span>
          <span className="text-caption text-muted-foreground-2">
            {!isDesktop && !available && !magpieDisconnected ? "Desktop only" : "Only you"} · $0 markup
          </span>
        </span>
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
        <ChevronDown className={cn("mx-1 size-3.5 shrink-0 text-muted-foreground-2 transition-transform", expanded && "rotate-180")} />
      </Pressable>
      {expanded && (
        <SettingsCard>
          <p className="px-4 py-3 text-caption text-muted-foreground-2">
            {magpieDisconnected
              ? "Local Magpie models are hidden until you reconnect."
              : "Relay your private local Magpie from TON 618 Desktop at $0."}
          </p>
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
                  <Pressable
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
                  </Pressable>
                )}
              </StatusLine>

              {/* Action bar: Refresh models, Manage, Disconnect / Reconnect */}
              <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3">
                {magpieDisconnected ? (
                  <>
                    <span className="text-caption text-muted-foreground-2">
                      Reconnect to resume syncing models from local Magpie.
                    </span>
                    <Button
                      type="button"
                      disabled={magpieReconnecting}
                      onClick={() => void handleReconnectMagpie()}
                      variant="outline"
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
                      <Button variant="ghost" size="sm"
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
                      <Button variant="ghost" size="sm"
                        type="button"
                        onClick={() => setMagpieSheetOpen(true)}
                        className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg px-2.5 text-caption font-medium text-muted-foreground-1 transition-colors hover:bg-secondary/60 hover:text-foreground"
                      >
                        <SlidersHorizontal className="size-3.5" />
                        <span>Manage</span>
                      </Button>
                    </div>
                    <Button variant="ghost" size="sm"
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
      )}

      <AddConnectionSheet
        open={magpieSheetOpen}
        onOpenChange={setMagpieSheetOpen}
        initialPresetId="magpie"
        subscriptions={subscriptions}
        magpieReachable={available}
        magpieUrl={status?.magpieUrl}
        disconnectedProviders={disconnectedKeys}
      />
    </>
  );
}
