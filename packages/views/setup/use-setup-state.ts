/**
 * Live inputs for "Finish setting up" and the Magpie card (TON-196). Every query here is one the
 * shell already keeps warm (devices, quotas, models, my threads, gateway status), so the card
 * costs no extra round trips after the first paint.
 */
import * as React from "react";
import {
  useAuthMe,
  useAuthProviders,
  useDevices,
  useGatewayStatus,
  useGitHubIntegration,
  useModels,
  usePreferences,
  useQuotas,
  useThreads,
  useUpdatePreferences,
  type DismissibleCard,
} from "@ton618/core";
import { SIDEBAR_MY_THREADS_PARAMS } from "../shell/sidebar-params";
import { resolveSetupCard, type SetupCard } from "./setup-card-model";
import { useSetupItems } from "./setup-items";
import {
  hasUsableDevice,
  magpieAvailable,
  needsOwnGitHub,
  resolveSetupProgress,
  subscriptionReady,
  type SetupProgress,
} from "./setup-progress";

export interface SetupState {
  progress: SetupProgress;
  /** Every request behind `progress` has an answer or has failed. */
  settled: boolean;
  hasDevice: boolean;
  magpieFound: boolean;
  subscriptionReady: boolean;
  localMode: boolean;
  /** Show "Connect your GitHub" alone (see needsOwnGitHub). */
  needsOwnGitHub: boolean;
}

export function useSetupState(options?: { enabled?: boolean }): SetupState {
  const enabled = options?.enabled ?? true;
  const me = useAuthMe({ enabled });
  const providers = useAuthProviders({ enabled, retry: false });
  const localMode = Boolean(providers.data?.localMode);
  const github = useGitHubIntegration({ enabled, retry: false });
  const devices = useDevices({ enabled });
  const quotas = useQuotas({ enabled });
  const models = useModels({ enabled });
  // Magpie reachability: the sidebar only needs it eventually (a minute); the guide sheet asks
  // every few seconds while it waits for Magpie.
  const gateway = useGatewayStatus({ enabled, retry: false, refetchInterval: 60_000, staleTime: 30_000 });
  const myThreads = useThreads(SIDEBAR_MY_THREADS_PARAMS, { enabled });

  // errorUpdatedAt, not isError: a failed request is "pending" again while it is repeated.
  const settled = [github, devices, quotas, models, gateway, myThreads].every((q) => Boolean(q.data) || q.errorUpdatedAt > 0);

  return React.useMemo(() => {
    const subscription = {
      gateway: gateway.data,
      quotas: quotas.data,
      models: models.data,
    };
    const userId = me.data?.userId;
    const progress = resolveSetupProgress(
      {
        github: github.data,
        githubUnavailable: github.isError,
        devices: devices.data,
        userId,
        subscription,
        myThreads: myThreads.data,
        localMode,
      },
      {
        github: Boolean(github.data),
        devices: Boolean(devices.data),
        subscription: Boolean(quotas.data && models.data) && (Boolean(gateway.data) || gateway.isError),
        threads: Boolean(myThreads.data),
      },
    );
    return {
      progress,
      settled,
      hasDevice: localMode || hasUsableDevice(devices.data, userId),
      magpieFound: magpieAvailable(subscription),
      subscriptionReady: subscriptionReady(subscription),
      localMode,
      needsOwnGitHub: needsOwnGitHub(github.data),
    };
  }, [
    me.data?.userId,
    github.data,
    github.isError,
    devices.data,
    quotas.data,
    models.data,
    gateway.data,
    gateway.isError,
    myThreads.data,
    localMode,
    settled,
  ]);
}

/** The card with the added items, for this person. */
export function useSetupCard(forced = false): { card: SetupCard; setup: SetupState; dismissed: DismissedCards; ownGitHub: boolean } {
  const setup = useSetupState();
  const items = useSetupItems();
  const dismissed = useDismissedCards();
  const ownGitHub = !forced && dismissed.loaded && setup.needsOwnGitHub && !dismissed.isDismissed("connect-github");
  const card = resolveSetupCard({
    progress: setup.progress,
    settled: setup.settled,
    items,
    closedKnown: dismissed.loaded,
    closed: dismissed.isDismissed("finish-setup"),
    forced,
    ownGitHub,
  });
  return { card, setup, dismissed, ownGitHub };
}

export interface DismissedCards {
  loaded: boolean;
  isDismissed: (card: DismissibleCard) => boolean;
  dismiss: (card: DismissibleCard) => void;
  restore: (card: DismissibleCard) => void;
}

/**
 * Cards this person closed, kept server-side per person (user_preferences.dismissed_cards), so a
 * dismissal follows them to the desktop app. Until preferences load, nothing counts as closed
 * but nothing is shown either (`loaded` false).
 */
export function useDismissedCards(): DismissedCards {
  const prefs = usePreferences();
  const update = useUpdatePreferences();
  const mutate = update.mutate;
  const list = prefs.data?.dismissedCards ?? [];
  const key = list.join(",");
  return React.useMemo(() => {
    const current = key ? (key.split(",") as DismissibleCard[]) : [];
    return {
      loaded: Boolean(prefs.data) || prefs.isError,
      isDismissed: (card) => current.includes(card),
      dismiss: (card) => {
        if (!current.includes(card)) mutate({ dismissedCards: [...current, card] });
      },
      restore: (card) => {
        if (current.includes(card)) mutate({ dismissedCards: current.filter((c) => c !== card) });
      },
    };
  }, [key, prefs.data, prefs.isError, mutate]);
}

/** Opens the Finish setting up steps from anywhere (the avatar menu). */
export const OPEN_SETUP_CHECKLIST_EVENT = "ton618:open-setup-checklist";

export function openSetupChecklist(): void {
  if (typeof window !== "undefined") window.dispatchEvent(new Event(OPEN_SETUP_CHECKLIST_EVENT));
}

/** Opens the Magpie guide sheet from anywhere (onboarding, the checklist, the card). */
export const OPEN_MAGPIE_GUIDE_EVENT = "ton618:open-magpie-guide";

export function openMagpieGuide(): void {
  if (typeof window !== "undefined") window.dispatchEvent(new Event(OPEN_MAGPIE_GUIDE_EVENT));
}
