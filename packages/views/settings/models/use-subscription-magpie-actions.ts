import * as React from "react";
import {
  sameScope,
  useDiscoverProviders,
  useModels,
  useProbeQuotas,
} from "@ton618/core";
import { copyText } from "@ton618/ui";
import { connectionNotices } from "./connection-notices";
import type { SubscriptionView } from "./model-catalog";
import type { ProviderPreset } from "./provider-presets";
import { useProviderActions } from "./use-provider-actions";

export interface UseSubscriptionMagpieActionsParams {
  open: boolean;
  selectedPreset: ProviderPreset | null;
  subscriptions: readonly SubscriptionView[];
  magpieReachable: boolean;
  disconnectedProviders?: ReadonlySet<string>;
}

export function useSubscriptionMagpieActions({
  open,
  selectedPreset,
  subscriptions,
  magpieReachable,
  disconnectedProviders,
}: UseSubscriptionMagpieActionsParams) {
  const discoverProviders = useDiscoverProviders();
  const probeQuotas = useProbeQuotas();
  const modelsQuery = useModels({ enabled: open });
  const {
    refreshProvider,
    disconnectProvider,
    reconnectProvider,
    refreshingId,
    disconnectingId,
    reconnectingId,
  } = useProviderActions();

  const [subChecked, setSubChecked] = React.useState(false);
  const [copiedCmd, setCopiedCmd] = React.useState(false);
  // A Codex device code is on screen: the sheet shows only the code and its actions.
  const [signInPending, setSignInPending] = React.useState(false);

  const resetTransient = React.useCallback(() => {
    setSubChecked(false);
    setCopiedCmd(false);
    setSignInPending(false);
  }, []);

  const sameReader = sameScope();
  const notices = connectionNotices(sameReader);
  const handleSubscriptionCheck = async () => {
    try {
      await Promise.all([
        discoverProviders.mutateAsync(undefined),
        probeQuotas.mutateAsync(undefined),
      ]);
      if (!sameReader()) return;
      setSubChecked(true);
    } catch (err) {
      notices.error(err instanceof Error ? err.message : "Failed to check status");
    }
  };

  const handleDisconnectSubscription = async (key: string, label: string) => {
    try {
      await disconnectProvider(key);
      if (!sameReader()) return;
      setSubChecked(false);
      notices.success(`Disconnected ${label}`);
    } catch (err) {
      notices.error(
        err instanceof Error ? err.message : `Failed to disconnect ${label}`,
      );
    }
  };

  const handleReconnectSubscription = async (key: string, label: string) => {
    try {
      await reconnectProvider(key);
      if (!sameReader()) return;
      await probeQuotas.mutateAsync(undefined).catch(() => {});
      if (!sameReader()) return;
      setSubChecked(true);
      notices.success(`Reconnected ${label}`);
    } catch (err) {
      notices.error(
        err instanceof Error ? err.message : `Failed to reconnect ${label}`,
      );
    }
  };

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

  const handleCopyCli = async (cmd: string) => {
    if (await copyText(cmd)) {
      setCopiedCmd(true);
      window.setTimeout(() => setCopiedCmd(false), 1500);
    }
  };

  const subscriptionByKey = React.useMemo(() => {
    const map = new Map<string, SubscriptionView>();
    for (const sub of subscriptions) {
      map.set(sub.key, sub);
    }
    return map;
  }, [subscriptions]);

  const activeSubKey = selectedPreset?.subscriptionKey ?? "";
  const activeSubView = activeSubKey
    ? subscriptionByKey.get(activeSubKey)
    : undefined;
  const activeSubDisconnected = Boolean(
    activeSubView?.disconnected ||
      (activeSubKey && disconnectedProviders?.has(activeSubKey)),
  );
  const activeSubFound = !activeSubDisconnected && Boolean(activeSubView?.found);
  const activeSubConnected =
    !activeSubDisconnected &&
    !activeSubFound &&
    (activeSubView?.authState === "subscription" ||
      activeSubView?.authState === "api_key");

  const magpieDisconnected = Boolean(disconnectedProviders?.has("magpie"));
  const magpieModels = React.useMemo(
    () =>
      (modelsQuery.data ?? []).filter(
        (m) => m.routeId === "magpie",
      ),
    [modelsQuery.data],
  );
  const magpieConnected =
    !magpieDisconnected && (magpieReachable || magpieModels.length > 0);

  return {
    subscriptionByKey,
    activeSubKey,
    activeSubView,
    activeSubConnected,
    activeSubFound,
    activeSubDisconnected,
    subChecked,
    setSubChecked,
    subChecking: discoverProviders.isPending || probeQuotas.isPending,
    subDisconnecting: Boolean(activeSubKey && disconnectingId === activeSubKey),
    subReconnecting: Boolean(activeSubKey && reconnectingId === activeSubKey),
    copiedCmd,
    signInPending,
    setSignInPending,
    resetTransient,
    handleSubscriptionCheck,
    handleDisconnectSubscription,
    handleReconnectSubscription,
    handleCopyCli,
    magpieDisconnected,
    magpieConnected,
    magpieModels,
    magpieRefreshing: refreshingId === "magpie",
    magpieDisconnecting: disconnectingId === "magpie",
    magpieReconnecting: reconnectingId === "magpie",
    handleRefreshMagpie,
    handleDisconnectMagpie,
    handleReconnectMagpie,
  };
}
