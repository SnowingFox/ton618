import * as React from "react";
import {
  Activity,
  ChevronDown,
  MoreHorizontal,
  Pencil,
  Plus,
  RefreshCw,
  SlidersHorizontal,
  Trash2,
  Unplug,
} from "lucide-react";
import {
  useDeleteProvider,
  useDiscoverProviders,
  useGatewayStatus,
  useModelConnections,
  useNodes,
  useProbeProvider,
  useProbeQuotas,
  useProviders,
  useQuotas,
  useUpdateProvider,
  useCanChangeWorkspaceConfig,
  ADMIN_ONLY_HINT,
  type ProviderConfig,
  type QuotaWindow,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  ProviderLogo,
  QuotaSegments,
  SettingsCard,
  SetupState,
  SettingsSection,
  Skeleton,
  Switch,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  formatResetTime,
  toast,
  ModelName,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../../common/format";
import {
  AddConnectionSheet,
  ConnectionStatusPill,
} from "./add-connection-sheet";
import {
  connectDeepLinkTarget,
  describeSubscription,
  exhaustedUntil,
  subscriptionSetupState,
  extractDisconnectedProviderKeys,
  mergeSubscriptions,
  type SubscriptionView,
} from "./model-catalog";
import { formatHostFromUrl, wireApiLabel } from "./provider-presets";
import { useProviderActions } from "./use-provider-actions";
import { WebConnectionList } from "./web-sign-in";

function findQuotaWindow(
  windows: readonly QuotaWindow[],
  target: "5h" | "7d",
): QuotaWindow | undefined {
  if (target === "5h") {
    return windows.find(
      (w) =>
        w.id === "5h" ||
        w.windowMinutes === 300 ||
        /\b5h\b|5\s*hour/i.test(w.label),
    );
  }
  return windows.find(
    (w) =>
      w.id === "7d" ||
      w.windowMinutes === 10080 ||
      /\b7d\b|7\s*day/i.test(w.label),
  );
}

function formatPlanTierLabel(planTier?: string): string {
  const trimmed = planTier?.trim();
  if (!trimmed) return "";
  const capitalized = trimmed.charAt(0).toUpperCase() + trimmed.slice(1);
  return /plan$/i.test(capitalized) ? capitalized : `${capitalized} plan`;
}

function formatSubscriptionHeading(
  sub: SubscriptionView,
  foundOn?: string,
): {
  title: string;
  subtitle: string;
} {
  if (sub.found) {
    // Same shape as a connected row (account, then provider · plan), so Connect changes only
    // the state line.
    const account =
      sub.accountLabel && sub.accountLabel.trim().toLowerCase() !== "default"
        ? sub.accountLabel
        : "";
    const plan = sub.planTier ? formatPlanTierLabel(sub.planTier) : "";
    return account
      ? { title: account, subtitle: [sub.label, plan].filter(Boolean).join(" · ") }
      : { title: sub.label, subtitle: plan || `Signed in on ${foundOn ?? "a device"}` };
  }
  if (!sub.disconnected && sub.authState === "signed_out") {
    return {
      title: sub.label,
      subtitle: "CLI signed out on this computer",
    };
  }
  if (sub.disconnected) {
    return {
      title: sub.label,
      subtitle: "Off. Not used until you connect it.",
    };
  }
  const until = exhaustedUntil(sub.windows);
  const hasRealAccount =
    Boolean(sub.accountLabel) &&
    sub.accountLabel!.trim().toLowerCase() !== "default";

  if (hasRealAccount) {
    const subParts: string[] = [sub.label];
    if (until) {
      subParts.push(`Used up until ${until}`);
    } else if (sub.planTier) {
      subParts.push(formatPlanTierLabel(sub.planTier));
    } else if (sub.authState === "api_key") {
      subParts.push("API key");
    } else if (sub.authState === "subscription") {
      subParts.push("Subscription");
    }
    if (sub.balance) subParts.push(sub.balance);
    return {
      title: sub.accountLabel!,
      subtitle: subParts.join(" · "),
    };
  }

  return {
    title: sub.label,
    subtitle: until ? `Used up until ${until}` : describeSubscription(sub),
  };
}

function formatProviderSubtitle(prov: ProviderConfig): string {
  const parts: string[] = [];
  const modelCount = prov.models?.length ?? 0;
  if (modelCount > 0) {
    parts.push(`Serves ${modelCount} ${modelCount === 1 ? "model" : "models"}`);
  }
  const host = formatHostFromUrl(prov.baseUrl);
  if (host) {
    parts.push(host);
  }
  if (prov.apiKeyHint) {
    parts.push(`key ${prov.apiKeyHint}`);
  } else if (prov.hasApiKey) {
    parts.push("key configured");
  }
  if (parts.length === 0) {
    parts.push(prov.kind || "Custom endpoint");
  }
  return parts.join(" · ");
}

function sourceDisplayLabel(src: string): string {
  switch (src) {
    case "magpie":
      return "Magpie gateway";
    case "cli":
      return "Local CLI";
    case "live":
      return "Live probe";
    default:
      return src;
  }
}

/** "MacBook Pro" for a paired device, "this computer" for the server's own node. */
export function foundOnLabel(
  sub: Pick<SubscriptionView, "found" | "foundNodeIds">,
  nodes: ReadonlyMap<string, { name: string; embedded: boolean }>,
): string | undefined {
  if (!sub.found) return undefined;
  const ids = sub.foundNodeIds ?? [];
  const names = ids
    .map((id) => nodes.get(id))
    .filter((n): n is { name: string; embedded: boolean } => Boolean(n))
    .map((n) => (n.embedded ? "this computer" : n.name));
  if (names.length === 0) return "this computer";
  if (names.length === 1) return names[0];
  return `${names[0]} +${names.length - 1}`;
}

export interface ConnectionsSectionProps {
  /** Deep link (`?connect=codex|claude`): open that provider's connect sheet once. */
  connectTarget?: "codex" | "claude" | null;
  onConnectHandled?: () => void;
}

export function ConnectionsSection({
  connectTarget = null,
  onConnectHandled,
}: ConnectionsSectionProps = {}): React.JSX.Element {
  const quotasQuery = useQuotas();
  const providersQuery = useProviders();
  const gatewayQuery = useGatewayStatus();
  const updateProvider = useUpdateProvider();
  const deleteProvider = useDeleteProvider();
  const probeProvider = useProbeProvider();
  const discoverProviders = useDiscoverProviders();
  const probeQuotas = useProbeQuotas();
  const {
    refreshProvider,
    disconnectProvider,
    reconnectProvider,
    refreshingId,
    disconnectingId,
    reconnectingId,
  } = useProviderActions();

  const [sheetOpen, setSheetOpen] = React.useState(false);
  const [editingProvider, setEditingProvider] =
    React.useState<ProviderConfig | null>(null);
  const [initialPresetId, setInitialPresetId] = React.useState<string | null>(
    null,
  );
  const [expandedKeys, setExpandedKeys] = React.useState<
    Record<string, boolean>
  >({});
  const [togglingId, setTogglingId] = React.useState<string | null>(null);
  const [probingId, setProbingId] = React.useState<string | null>(null);

  const disconnectedKeys = React.useMemo(
    () => extractDisconnectedProviderKeys(providersQuery.data ?? []),
    [providersQuery.data],
  );

  const subscriptions = React.useMemo(
    () => mergeSubscriptions(quotasQuery.data ?? [], disconnectedKeys),
    [quotasQuery.data, disconnectedKeys],
  );

  const connectedSubs = React.useMemo(
    () =>
      subscriptions.filter(
        (s) =>
          !s.disconnected &&
          !s.found &&
          (s.authState === "subscription" || s.authState === "api_key"),
      ),
    [subscriptions],
  );

  const nodesQuery = useNodes();
  const nodeNames = React.useMemo(() => {
    const map = new Map<string, { name: string; embedded: boolean }>();
    for (const n of nodesQuery.data ?? []) map.set(n.id, { name: n.name || n.hostname, embedded: n.embedded });
    return map;
  }, [nodesQuery.data]);

  const webConnections = useModelConnections();
  const webSignedIn = React.useMemo(
    () => new Set((webConnections.data ?? []).map((c) => c.provider as string)),
    [webConnections.data],
  );

  // Connected, explicitly disconnected, and CLIs that are installed but signed out (TON-130:
  // shown as "Signed out" with a quiet Sign in, unless a web sign-in already covers them).
  const activeOrDisconnectedSubs = React.useMemo(
    () =>
      subscriptions.filter(
        (s) =>
          Boolean(s.disconnected) ||
          Boolean(s.found) ||
          s.authState === "subscription" ||
          s.authState === "api_key" ||
          (s.authState === "signed_out" && !webSignedIn.has(s.key)),
      ),
    [subscriptions, webSignedIn],
  );

  const customProviders = React.useMemo(
    () =>
      (providersQuery.data ?? []).filter(
        (p) => !p.discovered && (p.routeKind === "byok" || p.routeKind !== "magpie"),
      ),
    [providersQuery.data],
  );

  const totalConnections =
    connectedSubs.length + customProviders.length + (webConnections.data?.length ?? 0);
  const isLoading = quotasQuery.isLoading && providersQuery.isLoading;

  // Show connected + explicitly disconnected subscriptions; when zero connections exist at all,
  // display quiet sign-in hint rows for Claude / Codex.
  const visibleSubs =
    activeOrDisconnectedSubs.length > 0
      ? activeOrDisconnectedSubs
      : customProviders.length === 0
        ? subscriptions
        : [];

  const toggleExpanded = (key: string) => {
    setExpandedKeys((prev) => ({ ...prev, [key]: !prev[key] }));
  };

  const openAddSheet = (presetId?: string) => {
    setEditingProvider(null);
    setInitialPresetId(presetId ?? null);
    setSheetOpen(true);
  };

  // `?connect=<provider>` (a thread's "Connect Claude", a picker row): when this user's login
  // was found on a device, the fix is one Connect on that row (TON-146 R1), so point at it;
  // otherwise open the sign-in sheet. Waits for quotas so it never guesses.
  const [highlightKey, setHighlightKey] = React.useState<string | null>(null);
  React.useEffect(() => {
    if (!connectTarget || quotasQuery.isLoading) return;
    if (connectDeepLinkTarget(subscriptions, connectTarget) === "found_row") {
      const key = connectTarget;
      setHighlightKey(key);
      window.setTimeout(() => setHighlightKey((cur) => (cur === key ? null : cur)), 2400);
    } else {
      openAddSheet(connectTarget);
    }
    onConnectHandled?.();
    // Only when the deep link changes (or quotas first arrive for it).
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [connectTarget, quotasQuery.isLoading]);

  const openEditSheet = (prov: ProviderConfig) => {
    setEditingProvider(prov);
    setInitialPresetId(null);
    setSheetOpen(true);
  };

  const handleRefreshSubscription = async (sub: SubscriptionView) => {
    try {
      await Promise.all([
        discoverProviders.mutateAsync(undefined),
        probeQuotas.mutateAsync(undefined),
      ]);
      toast.success(`Refreshed ${sub.label}`);
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : `Failed to refresh ${sub.label}`,
      );
    }
  };

  const handleDisconnectSubscription = async (sub: SubscriptionView) => {
    try {
      await disconnectProvider(sub.key);
      toast.success(`Disconnected ${sub.label}`);
    } catch (err) {
      toast.error(
        err instanceof Error
          ? err.message
          : `Failed to disconnect ${sub.label}`,
      );
    }
  };

  const handleReconnectSubscription = async (sub: SubscriptionView) => {
    try {
      await reconnectProvider(sub.key);
      await probeQuotas.mutateAsync(undefined).catch(() => {});
      toast.success(`Connected ${sub.label}`);
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : `Couldn't connect ${sub.label}`,
      );
    }
  };

  const handleToggleEnabled = (prov: ProviderConfig, enabled: boolean) => {
    setTogglingId(prov.id);
    updateProvider.mutate(
      { id: prov.id, input: { enabled } },
      {
        onSuccess: (saved) => {
          toast.success(
            saved.enabled
              ? `Enabled ${saved.name}`
              : `Disabled ${saved.name}`,
          );
        },
        onError: (err) => toast.error(err.message),
        onSettled: () =>
          setTogglingId((cur) => (cur === prov.id ? null : cur)),
      },
    );
  };

  const handleRefreshCustomProvider = async (prov: ProviderConfig) => {
    try {
      const res = await refreshProvider(prov.id);
      if (res.ok) {
        toast.success(
          `Refreshed ${prov.name} · ${res.modelCount} ${res.modelCount === 1 ? "model" : "models"}`,
        );
      } else {
        toast.error(
          `${prov.name}: ${res.error || "Unable to refresh models"}`,
        );
      }
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : `Failed to refresh ${prov.name}`,
      );
    }
  };

  const handleQuickProbe = (prov: ProviderConfig) => {
    setProbingId(prov.id);
    probeProvider.mutate(
      { providerId: prov.id },
      {
        onSuccess: (res) => {
          if (res.ok) {
            toast.success(
              `${prov.name} connected · ${res.latencyMs}ms · ${res.models.length} ${res.models.length === 1 ? "model" : "models"}`,
            );
          } else {
            toast.error(
              `${prov.name}: ${res.error || "Connection check failed"}`,
            );
          }
        },
        onError: (err) => toast.error(err.message),
        onSettled: () =>
          setProbingId((cur) => (cur === prov.id ? null : cur)),
      },
    );
  };

  const handleDelete = (prov: ProviderConfig) => {
    deleteProvider.mutate(prov.id, {
      onSuccess: () => toast.success(`Removed ${prov.name}`),
      onError: (err) => toast.error(err.message),
    });
  };

  return (
    <SettingsSection
      title="Your connections"
      description="Subscriptions and API keys your threads run on. A subscription found on your computer is used only after you connect it, and only for you."
    >
      <SettingsCard>
        {/* Card header row */}
        <div className="flex items-center justify-between gap-3 px-4 py-3">
          <span className="text-caption font-medium text-muted-foreground-1 tabular-nums">
            {totalConnections === 0
              ? "No active connections"
              : `${totalConnections} ${totalConnections === 1 ? "connection" : "connections"}`}
          </span>
          <button
            type="button"
            onClick={() => openAddSheet()}
            className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-lg bg-secondary/75 px-2.5 text-caption font-medium text-foreground transition-colors hover:bg-secondary"
          >
            <Plus className="size-3.5 text-muted-foreground-1" />
            <span>Add connection</span>
          </button>
        </div>

        {/* Column header bar (subscriptions quota metrics align under these columns) */}
        {(visibleSubs.length > 0 || customProviders.length > 0) &&
          !isLoading && (
            <div className="hidden grid-cols-[minmax(0,1fr)_80px_80px_58px_104px] items-center gap-2.5 px-4 py-2 text-micro font-medium text-muted-foreground-3 sm:grid">
              <span>Account</span>
              <span>5h left</span>
              <span>7d left</span>
              <span>Refreshes</span>
              <span className="sr-only">Actions</span>
            </div>
          )}

        {/* Loading skeleton */}
        {isLoading ? (
          Array.from({ length: 2 }, (_, i) => (
            <div key={i} className="flex items-center gap-3 px-4 py-3.5">
              <Skeleton className="size-9 rounded-xl" />
              <div className="flex flex-1 flex-col gap-1.5">
                <Skeleton className="h-3.5 w-28" />
                <Skeleton className="h-3 w-44" />
              </div>
            </div>
          ))
        ) : (
          <>
            {/* Subscription / Discovered rows */}
            {visibleSubs.map((sub) => (
              <SubscriptionConnectionRow
                key={`sub:${sub.key}`}
                sub={sub}
                highlighted={highlightKey === sub.key}
                foundOn={foundOnLabel(sub, nodeNames)}
                expanded={Boolean(expandedKeys[`sub:${sub.key}`])}
                refreshing={
                  discoverProviders.isPending || probeQuotas.isPending
                }
                disconnecting={disconnectingId === sub.key}
                reconnecting={reconnectingId === sub.key}
                onToggleExpand={() => toggleExpanded(`sub:${sub.key}`)}
                onManage={() => openAddSheet(sub.key)}
                onRefresh={() => void handleRefreshSubscription(sub)}
                onDisconnect={() => void handleDisconnectSubscription(sub)}
                onReconnect={() => void handleReconnectSubscription(sub)}
              />
            ))}

            {/* Subscriptions signed in on the web (user-level, stored encrypted on the server) */}
            <WebConnectionList className="px-4" />

            {/* Configured API Key & Custom Endpoint rows */}
            {customProviders.map((prov) => (
              <ProviderConnectionRow
                key={`prov:${prov.id}`}
                provider={prov}
                expanded={Boolean(expandedKeys[`prov:${prov.id}`])}
                toggling={togglingId === prov.id}
                probing={probingId === prov.id}
                refreshing={refreshingId === prov.id}
                deleting={deleteProvider.isPending}
                onToggleExpand={() => toggleExpanded(`prov:${prov.id}`)}
                onToggleEnabled={(next) => handleToggleEnabled(prov, next)}
                onRefresh={() => void handleRefreshCustomProvider(prov)}
                onProbe={() => handleQuickProbe(prov)}
                onEdit={() => openEditSheet(prov)}
                onDelete={() => handleDelete(prov)}
              />
            ))}

            {/* Quiet add CTA footer when zero active connections exist */}
            {totalConnections === 0 && (
              <div className="flex items-center justify-between gap-3 px-4 py-3">
                <span className="text-caption text-muted-foreground-2">
                  Sign in to Codex or Claude on the web, or connect an API key or custom endpoint.
                </span>
                <button
                  type="button"
                  onClick={() => openAddSheet()}
                  className="inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-lg bg-foreground px-3 text-caption font-medium text-background transition-colors hover:bg-foreground/90"
                >
                  <Plus className="size-3" />
                  <span>Add connection</span>
                </button>
              </div>
            )}
          </>
        )}
      </SettingsCard>

      <AddConnectionSheet
        open={sheetOpen}
        onOpenChange={(next) => {
          setSheetOpen(next);
          if (!next) {
            setEditingProvider(null);
            setInitialPresetId(null);
          }
        }}
        editingProvider={editingProvider}
        initialPresetId={initialPresetId}
        subscriptions={subscriptions}
        magpieReachable={Boolean(gatewayQuery.data?.magpieReachable)}
        magpieUrl={gatewayQuery.data?.magpieUrl}
        disconnectedProviders={disconnectedKeys}
      />
    </SettingsSection>
  );
}

function QuotaCell({
  window,
}: {
  window?: QuotaWindow;
}): React.JSX.Element {
  if (!window) {
    return <span className="text-caption text-muted-foreground-3">—</span>;
  }
  const left = Math.round(Math.max(0, Math.min(100, window.leftPercent)));
  const reset = formatResetTime(window.resetsAt);

  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <span className="inline-flex cursor-default items-center gap-1.5 text-caption tabular-nums" />
        }
      >
        <QuotaSegments percent={left} />
        <span
          className={cn(
            "w-8 text-right",
            left === 0 ? "text-destructive" : "text-foreground",
          )}
        >
          {left}%
        </span>
      </TooltipTrigger>
      <TooltipContent>
        {window.label}: {left}% left
        {reset ? ` · resets ${reset}` : ""}
        {window.status ? ` · ${window.status}` : ""}
      </TooltipContent>
    </Tooltip>
  );
}

function SubscriptionConnectionRow({
  sub,
  highlighted = false,
  foundOn,
  expanded,
  refreshing,
  disconnecting,
  reconnecting,
  onToggleExpand,
  onManage,
  onRefresh,
  onDisconnect,
  onReconnect,
}: {
  sub: SubscriptionView;
  /** Arrived here from a "Connect" deep link: scroll to the row and tint it briefly. */
  highlighted?: boolean;
  foundOn?: string;
  expanded: boolean;
  refreshing: boolean;
  disconnecting: boolean;
  reconnecting: boolean;
  onToggleExpand: () => void;
  onManage: () => void;
  onRefresh: () => void;
  onDisconnect: () => void;
  onReconnect: () => void;
}): React.JSX.Element {
  const disconnected = Boolean(sub.disconnected);
  const found = !disconnected && Boolean(sub.found);
  const connected =
    !disconnected &&
    !found &&
    (sub.authState === "subscription" || sub.authState === "api_key");
  const signedOut = !disconnected && !found && sub.authState === "signed_out";
  const setup = subscriptionSetupState(sub);
  const { title, subtitle } = formatSubscriptionHeading(sub, foundOn);
  const stateLabel =
    setup === "found"
      ? `Found on ${foundOn ?? "this computer"}`
      : setup === "connected"
        ? "Connected"
        : setup === "signed_out"
          ? "Signed out"
          : setup === "off"
            ? "Off"
            : "Not connected";
  const win5h = findQuotaWindow(sub.windows, "5h");
  const win7d = findQuotaWindow(sub.windows, "7d");
  const refreshIso =
    win5h?.resetsAt ||
    win7d?.resetsAt ||
    sub.windows.find((w) => w.resetsAt)?.resetsAt;
  const refreshLabel = formatResetTime(refreshIso);

  const hasDetails =
    connected &&
    (sub.sources.length > 0 ||
      sub.windows.length > 0 ||
      Boolean(sub.balance) ||
      Boolean(sub.updatedAt));

  const rowRef = React.useRef<HTMLDivElement>(null);
  React.useEffect(() => {
    if (highlighted) rowRef.current?.scrollIntoView({ behavior: "smooth", block: "center" });
  }, [highlighted]);

  return (
    <div ref={rowRef} data-slot="subscription-row" data-highlighted={highlighted || undefined}>
      <div
        data-on={highlighted || undefined}
        className="flex flex-col gap-2 px-4 py-3.5 transition-colors duration-700 hover:bg-card-hover/50 data-[on]:bg-secondary/70 sm:grid sm:grid-cols-[minmax(0,1fr)_80px_80px_58px_104px] sm:items-center sm:gap-2.5">
        {/* Account */}
        <div className="flex min-w-0 items-center gap-3">
          <span
            className={cn(
              "flex size-9 shrink-0 items-center justify-center rounded-xl bg-secondary/70 transition-opacity",
              !connected && "opacity-50",
            )}
          >
            <ProviderLogo provider={sub.logo} size={16} mono />
          </span>
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span
              className={cn(
                "truncate text-label font-medium",
                connected || found ? "text-foreground" : "text-muted-foreground-1",
              )}
            >
              {title}
            </span>
            <SetupState
              size="micro"
              state={setup}
              label={stateLabel}
              detail={setup === "connected" || setup === "found" ? subtitle : undefined}
            />
          </div>

          {/* Mobile right actions */}
          <div className="flex shrink-0 items-center gap-1.5 sm:hidden">
            {disconnected ? (
              <button
                type="button"
                disabled={reconnecting}
                onClick={onReconnect}
                className="inline-flex h-7 cursor-pointer items-center gap-1 rounded-lg bg-foreground px-2.5 text-micro font-medium text-background transition-colors hover:bg-foreground/90 disabled:opacity-50"
              >
                {reconnecting && <DotGridLoader size={9} />}
                <span>{reconnecting ? "…" : "Connect"}</span>
              </button>
            ) : connected ? (
              <>
                <DropdownMenu>
                  <DropdownMenuTrigger
                    render={
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-xs"
                        aria-label={`Actions for ${sub.label}`}
                      />
                    }
                  >
                    <MoreHorizontal className="size-3.5 text-muted-foreground-2" />
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end" className="w-44">
                    <DropdownMenuItem disabled={refreshing} onClick={onRefresh}>
                      <RefreshCw className="size-3.5 text-muted-foreground-2" />
                      <span>Refresh status</span>
                    </DropdownMenuItem>
                    <DropdownMenuItem onClick={onManage}>
                      <SlidersHorizontal className="size-3.5 text-muted-foreground-2" />
                      <span>Manage</span>
                    </DropdownMenuItem>
                    <DropdownMenuSeparator />
                    <DropdownMenuItem
                      variant="destructive"
                      disabled={disconnecting}
                      onClick={onDisconnect}
                    >
                      <Unplug className="size-3.5" />
                      <span>
                        {disconnecting ? "Disconnecting…" : "Disconnect"}
                      </span>
                    </DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
                {hasDetails && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label={expanded ? "Collapse details" : "Expand details"}
                    aria-expanded={expanded}
                    onClick={onToggleExpand}
                  >
                    <ChevronDown
                      className={cn(
                        "size-3.5 text-muted-foreground-2 transition-transform duration-150",
                        expanded && "rotate-180",
                      )}
                    />
                  </Button>
                )}
              </>
            ) : (
              <button
                type="button"
                disabled={found && reconnecting}
                onClick={found ? onReconnect : onManage}
                className="inline-flex h-7 cursor-pointer items-center gap-1 rounded-lg bg-secondary/75 px-2.5 text-micro font-medium text-foreground transition-colors hover:bg-secondary disabled:opacity-50"
              >
                {found && reconnecting && <DotGridLoader size={9} />}
                {signedOut ? "Sign in" : "Connect"}
              </button>
            )}
          </div>
        </div>

        {/* Desktop quota columns */}
        <div className="hidden sm:flex sm:items-center">
          <QuotaCell window={connected ? win5h : undefined} />
        </div>
        <div className="hidden sm:flex sm:items-center">
          <QuotaCell window={connected ? win7d : undefined} />
        </div>
        <div className="hidden sm:flex sm:items-center">
          <span className="text-caption text-muted-foreground-2 tabular-nums">
            {connected && refreshLabel ? refreshLabel : "—"}
          </span>
        </div>

        {/* Desktop trailing actions */}
        <div className="hidden sm:flex sm:items-center sm:justify-end sm:gap-1.5">
          {disconnected ? (
            <button
              type="button"
              disabled={reconnecting}
              onClick={onReconnect}
              className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-lg bg-foreground px-2.5 text-caption font-medium text-background transition-colors hover:bg-foreground/90 disabled:pointer-events-none disabled:opacity-50"
            >
              {reconnecting && <DotGridLoader size={10} />}
              <span>{reconnecting ? "…" : "Connect"}</span>
            </button>
          ) : connected ? (
            <>
              <DropdownMenu>
                <DropdownMenuTrigger
                  render={
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-xs"
                      aria-label={`Actions for ${sub.label}`}
                    />
                  }
                >
                  <MoreHorizontal className="size-3.5 text-muted-foreground-2" />
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end" className="w-44">
                  <DropdownMenuItem disabled={refreshing} onClick={onRefresh}>
                    <RefreshCw className="size-3.5 text-muted-foreground-2" />
                    <span>Refresh status</span>
                  </DropdownMenuItem>
                  <DropdownMenuItem onClick={onManage}>
                    <SlidersHorizontal className="size-3.5 text-muted-foreground-2" />
                    <span>Manage</span>
                  </DropdownMenuItem>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem
                    variant="destructive"
                    disabled={disconnecting}
                    onClick={onDisconnect}
                  >
                    <Unplug className="size-3.5" />
                    <span>
                      {disconnecting ? "Disconnecting…" : "Disconnect"}
                    </span>
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
              {hasDetails ? (
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  aria-label={expanded ? "Collapse details" : "Expand details"}
                  aria-expanded={expanded}
                  onClick={onToggleExpand}
                >
                  <ChevronDown
                    className={cn(
                      "size-3.5 text-muted-foreground-2 transition-transform duration-150",
                      expanded && "rotate-180",
                    )}
                  />
                </Button>
              ) : (
                <span className="size-6 shrink-0" aria-hidden="true" />
              )}
            </>
          ) : (
            <button
              type="button"
              disabled={found && reconnecting}
              onClick={found ? onReconnect : onManage}
              className={cn(
                "inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-lg px-3 text-caption font-medium transition-colors disabled:pointer-events-none disabled:opacity-50",
                found
                  ? "bg-foreground text-background hover:bg-foreground/90"
                  : "bg-secondary/75 text-foreground hover:bg-secondary",
              )}
            >
              {found && reconnecting && <DotGridLoader size={10} />}
              {signedOut ? "Sign in" : "Connect"}
            </button>
          )}
        </div>

        {/* Mobile compact quota strip */}
        {connected && (win5h || win7d) && (
          <div className="flex flex-wrap items-center gap-x-4 gap-y-1 pl-12 sm:hidden">
            {win5h && (
              <span className="inline-flex items-center gap-1.5 text-caption">
                <span className="text-muted-foreground-3">5h</span>
                <QuotaCell window={win5h} />
              </span>
            )}
            {win7d && (
              <span className="inline-flex items-center gap-1.5 text-caption">
                <span className="text-muted-foreground-3">7d</span>
                <QuotaCell window={win7d} />
              </span>
            )}
            {refreshLabel && (
              <span className="text-micro text-muted-foreground-3 tabular-nums">
                resets {refreshLabel}
              </span>
            )}
          </div>
        )}
      </div>

      {/* Inline subscription detail drawer */}
      {expanded && hasDetails && (
        <div className="flex flex-col gap-2 border-t-[0.5px] border-border-1 px-4 py-3 text-caption sm:pl-[64px]">
          <div className="grid grid-cols-1 gap-x-6 gap-y-1.5 sm:grid-cols-2">
            {sub.sources.length > 0 && (
              <div className="flex items-baseline gap-2">
                <span className="text-muted-foreground-3">Source</span>
                <span className="text-muted-foreground-1">
                  {sub.sources.map(sourceDisplayLabel).join(", ")}
                </span>
              </div>
            )}
            {sub.planTier && (
              <div className="flex items-baseline gap-2">
                <span className="text-muted-foreground-3">Plan</span>
                <span className="text-muted-foreground-1">
                  {formatPlanTierLabel(sub.planTier)}
                </span>
              </div>
            )}
            {sub.balance && (
              <div className="flex items-baseline gap-2">
                <span className="text-muted-foreground-3">Balance</span>
                <span className="font-mono text-muted-foreground-1">
                  {sub.balance}
                </span>
              </div>
            )}
            {sub.updatedAt && (
              <div className="flex items-baseline gap-2">
                <span className="text-muted-foreground-3">Updated</span>
                <span className="text-muted-foreground-1">
                  {formatRelativeTimeAgo(sub.updatedAt)}
                </span>
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  );
}

function ProviderConnectionRow({
  provider,
  expanded,
  toggling,
  probing,
  refreshing,
  deleting,
  onToggleExpand,
  onToggleEnabled,
  onRefresh,
  onProbe,
  onEdit,
  onDelete,
}: {
  provider: ProviderConfig;
  expanded: boolean;
  toggling: boolean;
  probing: boolean;
  refreshing: boolean;
  deleting: boolean;
  onToggleExpand: () => void;
  onToggleEnabled: (enabled: boolean) => void;
  onRefresh: () => void;
  onProbe: () => void;
  onEdit: () => void;
  onDelete: () => void;
}): React.JSX.Element {
  const headerKeys = React.useMemo(
    () => Object.keys(provider.headers ?? {}).sort(),
    [provider.headers],
  );
  const models = provider.models ?? [];
  // TON-126: a shared (workspace) connection is changed by admins only; members use it.
  const { canChange } = useCanChangeWorkspaceConfig();
  const locked = provider.scope === "workspace" && !canChange;

  return (
    <div>
      <div className="flex items-center justify-between gap-3 px-4 py-3.5 transition-colors hover:bg-card-hover/50">
        {/* Left identity */}
        <div className="flex min-w-0 flex-1 items-center gap-3">
          <span
            className={cn(
              "flex size-9 shrink-0 items-center justify-center rounded-xl bg-secondary/70 transition-opacity",
              !provider.enabled && "opacity-45",
            )}
          >
            <ProviderLogo provider={provider.kind} size={16} mono />
          </span>
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <div className="flex items-center gap-2">
              <span
                className={cn(
                  "truncate text-label font-medium",
                  provider.enabled
                    ? "text-foreground"
                    : "text-muted-foreground-2",
                )}
              >
                {provider.name}
              </span>
              {!provider.enabled && (
                <ConnectionStatusPill
                  tone="disconnected"
                  label="Off"
                  className="px-2 py-px text-[10.5px]"
                />
              )}
            </div>
            <span className="truncate text-caption text-muted-foreground-2">
              {formatProviderSubtitle(provider)}
            </span>
          </div>
        </div>

        {/* Right aligned controls: Switch, ... Menu, Expand chevron */}
        <div className="flex shrink-0 items-center justify-end gap-1.5 sm:w-[104px]">
          <Switch
            size="sm"
            checked={provider.enabled}
            disabled={toggling || locked}
            title={locked ? ADMIN_ONLY_HINT : undefined}
            aria-label={`${provider.enabled ? "Disable" : "Enable"} ${provider.name}`}
            onCheckedChange={(checked) => onToggleEnabled(Boolean(checked))}
          />

          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  aria-label={`Actions for ${provider.name}`}
                />
              }
            >
              <MoreHorizontal className="size-3.5 text-muted-foreground-2" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-44">
              <DropdownMenuItem disabled={refreshing} onClick={onRefresh}>
                <RefreshCw
                  className={cn(
                    "size-3.5 text-muted-foreground-2",
                    refreshing && "animate-spin",
                  )}
                />
                <span>{refreshing ? "Refreshing…" : "Refresh models"}</span>
              </DropdownMenuItem>
              <DropdownMenuItem disabled={probing} onClick={onProbe}>
                <Activity className="size-3.5 text-muted-foreground-2" />
                <span>{probing ? "Checking…" : "Check connection"}</span>
              </DropdownMenuItem>
              {locked ? (
                <>
                  <DropdownMenuSeparator />
                  <div className="px-2 py-1.5 text-caption text-muted-foreground-3">{ADMIN_ONLY_HINT}</div>
                </>
              ) : (
                <>
                  <DropdownMenuItem onClick={onEdit}>
                    <Pencil className="size-3.5 text-muted-foreground-2" />
                    <span>Edit</span>
                  </DropdownMenuItem>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem
                    variant="destructive"
                    disabled={deleting}
                    onClick={onDelete}
                  >
                    <Trash2 className="size-3.5" />
                    <span>Remove</span>
                  </DropdownMenuItem>
                </>
              )}
            </DropdownMenuContent>
          </DropdownMenu>

          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label={
              expanded
                ? `Hide details for ${provider.name}`
                : `Show details for ${provider.name}`
            }
            aria-expanded={expanded}
            onClick={onToggleExpand}
          >
            <ChevronDown
              className={cn(
                "size-3.5 text-muted-foreground-2 transition-transform duration-150",
                expanded && "rotate-180",
              )}
            />
          </Button>
        </div>
      </div>

      {/* Expandable detail drawer */}
      {expanded && (
        <div className="flex flex-col gap-3 border-t-[0.5px] border-border-1 px-4 py-3 text-caption sm:pl-[64px]">
          <div className="grid grid-cols-1 gap-x-6 gap-y-1.5 sm:grid-cols-2">
            <div className="flex min-w-0 items-baseline gap-2">
              <span className="shrink-0 text-muted-foreground-3">Endpoint</span>
              <code className="truncate font-mono text-micro text-muted-foreground-1">
                {provider.baseUrl || "—"}
              </code>
            </div>
            <div className="flex min-w-0 items-baseline gap-2">
              <span className="shrink-0 text-muted-foreground-3">Format</span>
              <span className="truncate text-muted-foreground-1">
                {wireApiLabel(provider.wireApi)}
              </span>
            </div>
            <div className="flex min-w-0 items-baseline gap-2">
              <span className="shrink-0 text-muted-foreground-3">API key</span>
              <span className="truncate font-mono text-micro text-muted-foreground-1">
                {provider.apiKeyHint
                  ? provider.apiKeyHint
                  : provider.hasApiKey
                    ? "Configured"
                    : "None"}
              </span>
            </div>
            {headerKeys.length > 0 && (
              <div className="flex min-w-0 items-baseline gap-2">
                <span className="shrink-0 text-muted-foreground-3">
                  Headers
                </span>
                <span className="truncate font-mono text-micro text-muted-foreground-1">
                  {headerKeys.join(", ")}
                </span>
              </div>
            )}
          </div>

          <div className="flex flex-col gap-1.5">
            <span className="text-micro text-muted-foreground-3">
              Served models ({models.length})
            </span>
            {models.length === 0 ? (
              <span className="text-micro text-muted-foreground-3">
                No models selected. Edit this connection to select or add models.
              </span>
            ) : (
              <div className="flex flex-wrap gap-1.5">
                {models.map((mid) => (
                  <ModelName
                    key={mid}
                    name={mid}
                    size={11}
                    className="gap-1 rounded-md bg-secondary/60 px-2 py-0.5 font-mono text-micro text-muted-foreground-1"
                  />
                ))}
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
