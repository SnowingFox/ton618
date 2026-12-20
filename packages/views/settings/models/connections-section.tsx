import * as React from "react";
import { Plus } from "lucide-react";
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
  type ProviderConfig,
} from "@ton618/core";
import {
  Button,
  Pressable,
  SettingsCard,
  SettingsSection,
  Skeleton,
  toast,
} from "@ton618/ui";
import { AddConnectionSheet } from "./add-connection-sheet";
import { foundOnLabel } from "./connection-row-format";
import {
  connectDeepLinkTarget,
  extractDisconnectedProviderKeys,
  mergeSubscriptions,
  type SubscriptionView,
} from "./model-catalog";
import { ProviderConnectionRow } from "./provider-connection-row";
import { SubscriptionConnectionRow } from "./subscription-connection-row";
import { useProviderActions } from "./use-provider-actions";
import { WebConnectionList } from "./web-sign-in";

export { foundOnLabel };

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
          <Pressable
            type="button"
            onClick={() => openAddSheet()}
            className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-lg bg-secondary/75 px-2.5 text-caption font-medium text-foreground transition-colors hover:bg-secondary"
          >
            <Plus className="size-3.5 text-muted-foreground-1" />
            <span>Add connection</span>
          </Pressable>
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
              <Skeleton className="mx-2.5 size-4 rounded-[4px]" />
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
                <Button
                  type="button"
                  onClick={() => openAddSheet()}
                  variant="outline"
                  size="sm"
                >
                  <Plus />
                  <span>Add connection</span>
                </Button>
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
