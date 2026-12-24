import * as React from "react";
import { Plus } from "lucide-react";
import {
  sameScope,
  useCanChangeWorkspaceConfig,
  useDeleteProvider,
  useDiscoverProviders,
  useGatewayStatus,
  useModelConnections,
  useSubscriptionComputers,
  useNodes,
  useProbeProvider,
  useProbeQuotas,
  useProviders,
  useQuotas,
  useUpdateProvider,
  type ProviderConfig,
} from "@ton618/core";
import { Button, Skeleton } from "@ton618/ui";
import { connectionNotices } from "./connection-notices";
import { ListGroup } from "../../common/scoped-list";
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
import { PersonalRelay } from "./gateway-section";
import { WebConnectionList } from "./web-sign-in";
import { ComputerConnection, computerRows } from "./computer-sign-in";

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

  const { canChange } = useCanChangeWorkspaceConfig();
  const [editor, setEditor] = React.useState<{
    scope: "personal" | "workspace";
    provider?: ProviderConfig;
    presetId?: string;
  } | null>(null);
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

  const nodesQuery = useNodes();
  const nodeNames = React.useMemo(() => {
    const map = new Map<string, { name: string; embedded: boolean }>();
    for (const n of nodesQuery.data ?? []) map.set(n.id, { name: n.name || n.hostname, embedded: n.embedded });
    return map;
  }, [nodesQuery.data]);

  const webConnections = useModelConnections();
  const computerQuery = useSubscriptionComputers();
  const computers = computerRows(computerQuery.data);
  const webSignedIn = React.useMemo(
    () => new Set((webConnections.data ?? []).map((c) => c.provider as string)),
    [webConnections.data],
  );

  // Connected, explicitly disconnected, and CLIs that are installed but signed out (TON-130:
  // shown as "Signed out" with a quiet Sign in, unless a web sign-in already covers them).
  const visibleSubs = React.useMemo(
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

  const configured = (providersQuery.data ?? []).filter((p) => !p.discovered);
  const personal = configured.filter((p) => p.scope === "personal");
  const shared = configured.filter((p) => p.scope !== "personal");
  const isLoading = quotasQuery.isLoading || providersQuery.isLoading || webConnections.isLoading || computerQuery.isLoading;
  const webCount = webConnections.data?.length ?? 0;
  const personalCount = visibleSubs.length + computers.length + webCount + personal.length;

  const toggleExpanded = (key: string) => {
    setExpandedKeys((prev) => ({ ...prev, [key]: !prev[key] }));
  };

  const openAddSheet = (presetId?: string, group: "personal" | "workspace" = "personal") => {
    setEditor({ scope: group, presetId });
  };

  // `?connect=<provider>` (a thread's "Connect Claude", a picker row): when this user's login
  // was found on a device, the fix is one Connect on that row (TON-146 R1), so point at it;
  // otherwise open the sign-in sheet. Waits for quotas so it never guesses.
  const [highlightKey, setHighlightKey] = React.useState<string | null>(null);
  React.useEffect(() => {
    if (!connectTarget || quotasQuery.isLoading || computerQuery.isLoading) return;
    if (!(connectTarget === "codex" && computers.some((row) => row.provider === "chatgpt")) && connectDeepLinkTarget(subscriptions, connectTarget) === "found_row") {
      const key = connectTarget;
      setHighlightKey(key);
      window.setTimeout(() => setHighlightKey((cur) => (cur === key ? null : cur)), 2400);
    } else {
      openAddSheet(connectTarget);
    }
    onConnectHandled?.();
    // Only when the deep link changes (or quotas first arrive for it).
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [connectTarget, quotasQuery.isLoading, computerQuery.isLoading]);

  const openEditSheet = (prov: ProviderConfig) => {
    setEditor({ scope: prov.scope === "personal" ? "personal" : "workspace", provider: prov });
  };

  // Keep the starting snapshot stable during background refetches, but discard
  // the draft immediately if the connection or the right to edit it disappears.
  const editing = editor?.provider;
  const allowed = editor && (editor.scope === "personal" || canChange) &&
    (!editing || configured.some((p) => p.id === editing.id && p.scope === editing.scope));
  if (editor && !allowed) setEditor(null);

  const sameReader = sameScope();
  const notices = connectionNotices(sameReader);
  const handleRefreshSubscription = async (sub: SubscriptionView) => {
    try {
      await Promise.all([
        discoverProviders.mutateAsync(undefined),
        probeQuotas.mutateAsync(undefined),
      ]);
      notices.success(`Refreshed ${sub.label}`);
    } catch (err) {
      notices.error(
        err instanceof Error ? err.message : `Failed to refresh ${sub.label}`,
      );
    }
  };

  const handleDisconnectSubscription = async (sub: SubscriptionView) => {
    try {
      await disconnectProvider(sub.key);
      notices.success(`Disconnected ${sub.label}`);
    } catch (err) {
      notices.error(
        err instanceof Error
          ? err.message
          : `Failed to disconnect ${sub.label}`,
      );
    }
  };

  const handleReconnectSubscription = async (sub: SubscriptionView) => {
    try {
      await reconnectProvider(sub.key);
      if (!sameReader()) return;
      await probeQuotas.mutateAsync(undefined).catch(() => {});
      notices.success(`Connected ${sub.label}`);
    } catch (err) {
      notices.error(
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
          notices.success(
            saved.enabled
              ? `Enabled ${saved.name}`
              : `Disabled ${saved.name}`,
          );
        },
        onError: (err) => notices.error(err.message),
        onSettled: () =>
          setTogglingId((cur) => (cur === prov.id ? null : cur)),
      },
    );
  };

  const handleRefreshCustomProvider = async (prov: ProviderConfig) => {
    try {
      const res = await refreshProvider(prov.id);
      if (res.ok) {
        notices.success(
          `Refreshed ${prov.name} · ${res.modelCount} ${res.modelCount === 1 ? "model" : "models"}`,
        );
      } else {
        notices.error(
          `${prov.name}: ${res.error || "Unable to refresh models"}`,
        );
      }
    } catch (err) {
      notices.error(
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
            notices.success(
              `${prov.name} connected · ${res.latencyMs}ms · ${res.models.length} ${res.models.length === 1 ? "model" : "models"}`,
            );
          } else {
            notices.error(
              `${prov.name}: ${res.error || "Connection check failed"}`,
            );
          }
        },
        onError: (err) => notices.error(err.message),
        onSettled: () =>
          setProbingId((cur) => (cur === prov.id ? null : cur)),
      },
    );
  };

  const handleDelete = (prov: ProviderConfig) => {
    deleteProvider.mutate(prov.id, {
      onSuccess: () => notices.success(`Removed ${prov.name}`),
      onError: (err) => notices.error(err.message),
    });
  };

  const providerRow = (prov: ProviderConfig) => (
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
  );

  const addButton = (group: "personal" | "workspace") => (
    <Button
      variant="ghost"
      size="icon-sm"
      className="mr-1 text-muted-foreground-1"
      aria-label={group === "personal" ? "Add personal connection" : "Add workspace endpoint"}
      onClick={() => openAddSheet(undefined, group)}
    >
      <Plus />
    </Button>
  );

  return (
    <div className="flex flex-col gap-3">
      <ListGroup
        title="Your models"
        count={isLoading ? undefined : personalCount}
        action={addButton("personal")}
        showEmpty
      >
        {isLoading ? <ConnectionSkeleton /> : (
          <>
            {visibleSubs.length > 0 && (
              <div className="hidden grid-cols-[minmax(0,1fr)_80px_80px_58px_104px] items-center gap-2.5 px-3 pt-2 text-micro text-muted-foreground-2 sm:grid">
                <span>Account</span>
                <span>5h left</span>
                <span>7d left</span>
                <span>Refreshes</span>
              </div>
            )}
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

            {computers.map(({ device, provider }) => (
              <ComputerConnection key={`${provider}:${device.id}`} provider={provider} device={device} />
            ))}
            <WebConnectionList className="px-3" />

            {personal.map(providerRow)}
            {!personalCount && (
              <p className="px-3 py-4 text-caption text-muted-foreground-2">
                Connect your subscription, Magpie or an API endpoint to use your own models.
              </p>
            )}
          </>
        )}
        <PersonalRelay />
      </ListGroup>
      <ListGroup
        title="Workspace models"
        count={providersQuery.isLoading ? undefined : shared.length}
        action={canChange && addButton("workspace")}
        showEmpty
      >
        {!canChange && !providersQuery.isLoading && shared.length > 0 && (
          <p className="px-3 pt-2 text-caption text-muted-foreground-2">Only admins can change workspace models.</p>
        )}
        {providersQuery.isLoading ? <ConnectionSkeleton /> : shared.length ? shared.map(providerRow) : (
          <p className="px-3 py-4 text-caption text-muted-foreground-2">
            {canChange ? "Add an endpoint for everyone in this workspace." : "No workspace models yet. An admin can add an endpoint here."}
          </p>
        )}
      </ListGroup>

      <AddConnectionSheet
        key={editor?.scope ?? "personal"}
        scope={editor?.scope}
        open={Boolean(allowed)}
        onOpenChange={(next) => { if (!next) setEditor(null); }}
        editingProvider={editor?.provider}
        initialPresetId={editor?.presetId}
        subscriptions={subscriptions}
        magpieReachable={Boolean(gatewayQuery.data?.magpieReachable)}
        magpieUrl={gatewayQuery.data?.magpieUrl}
        disconnectedProviders={disconnectedKeys}
      />
    </div>
  );
}

function ConnectionSkeleton() {
  return [0, 1].map((i) => (
    <div key={i} className="flex items-center gap-3 px-3 py-2.5">
      <Skeleton className="size-6 rounded-md" />
      <div className="flex flex-1 flex-col gap-1.5">
        <Skeleton className="h-3.5 w-28" />
        <Skeleton className="h-3 w-44" />
      </div>
    </div>
  ));
}
