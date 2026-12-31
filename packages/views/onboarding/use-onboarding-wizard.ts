import * as React from "react";
import { useSignOut } from "../settings/use-sign-out";
import { useNavigate } from "react-router-dom";
import {
  useApi,
  useAuthMe,
  useAuthProviders,
  useBillingAccount,
  useBillingPlans,
  useCheckoutPlan,
  useCompleteOnboarding,
  useCodeProvider,
  useConnectGitHubIntegration,
  useCore,
  useCreateProvider,
  useGitHubIntegration,
  usePlatform,
  useThemeStore,
  type BillingPlan,
  type OnboardingCompleteInput,
  useDesktopDownloadInfo,
} from "@ton618/core";
import {
  hasIncludedPlan,
  paidPlansAvailable as paidPlansAvailableFor,
} from "../billing/billing-checkout-model";
import { useDeviceSessionKey } from "../machines/device-pairing";
import { toast } from "@ton618/ui";
import { resolveOnboardingSources } from "./onboarding-sources-model";
import { useSetupState } from "../setup/use-setup-state";
import { takeAfterOnboarding } from "./after-onboarding";
import {
  BYOK_OPTIONS,
  ONBOARDING_STEPS,
  clearOnboardingDraft,
  isValidEmail,
  loadOnboardingDraft,
  saveOnboardingDraft,
  type LocalAuthProbeState,
} from "./onboarding-model";
import { isStillReading, readerMovesTo, type OnboardingReader } from "./onboarding-reader";
import { ownStepId } from "./onboarding-steps";
import { useOnboardingPosition, type OnboardingVisit } from "./use-onboarding-position";

export type OnboardingWizard = ReturnType<typeof useOnboardingWizard>;

/** The page starts it anew for another `reader`. */
export function useOnboardingWizard(reader: OnboardingReader) {
  // This server's download page (TON-190): its own hosted build or its GitHub release.
  const desktopDownloadUrl = useDesktopDownloadInfo().data?.pageUrl;
  const api = useApi();
  const platform = usePlatform();
  const { queryClient } = useCore();
  const navigate = useNavigate();

  const authMe = useAuthMe();
  const providers = useAuthProviders({ retry: false });
  const billingPlans = useBillingPlans({ retry: false });
  const billing = useBillingAccount({ retry: false });
  const included = hasIncludedPlan(billing.data);
  const official = billing.data?.officialRoutes !== false;
  // Whoever signs in next may be past onboarding: they don't come back here.
  const { signOut: handleSignOut, pending: signingOut } = useSignOut({ returnHere: false, onSignedOut: clearOnboardingDraft });
  const completeOnboarding = useCompleteOnboarding({ beforeMove: (workspaceId) => readerMovesTo(reader, workspaceId) });
  const checkoutPlan = useCheckoutPlan();
  // TON-106: without a payment provider, paid plans can't be bought here (checkout is 503).
  const paidPlansAvailable = !included && paidPlansAvailableFor(providers.data);
  const createProvider = useCreateProvider();

  const themeMode = useThemeStore((s) => s.mode);
  const setThemeMode = useThemeStore((s) => s.setMode);
  const bgEffect = useThemeStore((s) => s.bgEffect);
  const setBgEffect = useThemeStore((s) => s.setBgEffect);

  const initialDraft = React.useMemo(() => loadOnboardingDraft(reader), [reader]);

  const position = useOnboardingPosition();
  const { visit, neighbour, isAt, goTo } = position;
  const current = visit.step;
  const stepId = ownStepId(current); // an added step has rules of its own
  const [workspaceKind, setWorkspaceKind] = React.useState<"personal" | "team">(
    initialDraft.workspaceKind ?? "personal",
  );
  const [workspaceName, setWorkspaceName] = React.useState<string>(
    initialDraft.workspaceName ?? "",
  );
  const [defaultThreadVisibility, setDefaultThreadVisibility] = React.useState<
    "workspace" | "private"
  >(initialDraft.defaultThreadVisibility ?? "workspace");
  const [displayName, setDisplayName] = React.useState<string>(
    initialDraft.displayName ?? "",
  );
  const [inviteEmails, setInviteEmails] = React.useState<string[]>(
    initialDraft.inviteEmails ?? [],
  );
  const [inviteInput, setInviteInput] = React.useState("");

  // Step 4 (Models): local subscriptions probe & inline BYOK state
  const [probeState, setProbeState] = React.useState<LocalAuthProbeState>({
    loading: false,
    result: null,
    relayOnline: false,
    enrollingRelay: false,
  });
  // TON-146 R1: CLI logins found here are used only after Connect (per user).
  const [connectedSources, setConnectedSources] = React.useState<ReadonlySet<string>>(new Set());
  const [connectingSources, setConnectingSources] = React.useState<ReadonlySet<string>>(new Set());
  const [byokOpen, setByokOpen] = React.useState(false);
  const [byokPresetId, setByokPresetId] = React.useState<string>("anthropic");
  const [byokApiKey, setByokApiKey] = React.useState("");
  const [byokScope, setByokScope] = React.useState<"personal" | "workspace">("personal");
  const [savedByokLabels, setSavedByokLabels] = React.useState<string[]>([]);

  // Step 3: a device connected or was added in the current workspace/identity session (Skip becomes Continue, L3).
  const deviceSession = useDeviceSessionKey();
  const [deviceAddedSession, setDeviceAddedSession] = React.useState<string | null>(null);
  const deviceAdded = deviceAddedSession === deviceSession;
  const setDeviceAdded = React.useCallback(
    (added: boolean) => setDeviceAddedSession(added ? deviceSession : null),
    [deviceSession],
  );
  React.useEffect(() => {
    setDeviceAddedSession((prev) => (prev && prev !== deviceSession ? null : prev));
  }, [deviceSession]);

  // Step 6: Billing plan state
  const [interval, setInterval] = React.useState<"monthly" | "annual">("monthly");
  const [submittingPlan, setSubmittingPlan] = React.useState<string | null>(null);

  // Hydrate displayName once authMe arrives if user hasn't typed anything yet
  const hydratedProfileRef = React.useRef(false);
  React.useEffect(() => {
    if (hydratedProfileRef.current || !authMe.data) return;
    hydratedProfileRef.current = true;
    if (!displayName && authMe.data.name) {
      setDisplayName(authMe.data.name);
    }
  }, [authMe.data, displayName]);

  // Keep the draft across redirects: GitHub's in Essentials, or the sign-in of an added step
  React.useEffect(() => {
    saveOnboardingDraft(reader, {
      workspaceKind,
      workspaceName,
      defaultThreadVisibility,
      displayName,
      inviteEmails,
    });
  }, [reader, workspaceKind, workspaceName, defaultThreadVisibility, displayName, inviteEmails]);

  // Models step: probe local desktop subscriptions
  const runLocalAuthProbe = React.useCallback(async () => {
    if (!platform.isDesktop || !platform.probeLocalAuth) return;
    setProbeState((prev) => ({ ...prev, loading: true }));
    try {
      const [probe, conn] = await Promise.all([
        platform.probeLocalAuth(),
        platform.desktopAuth?.getConnection().catch(() => null) ?? Promise.resolve(null),
      ]);
      setProbeState({
        loading: false,
        result: probe,
        relayOnline: Boolean(conn?.relayOnline),
        enrollingRelay: false,
      });
    } catch {
      setProbeState((prev) => ({ ...prev, loading: false }));
    }
  }, [platform]);

  const probedRef = React.useRef(false);
  React.useEffect(() => {
    if (stepId === "models" && !probedRef.current && platform.isDesktop && platform.probeLocalAuth) {
      probedRef.current = true;
      void runLocalAuthProbe();
    }
  }, [stepId, platform.isDesktop, platform.probeLocalAuth, runLocalAuthProbe]);

  const canAdvance = React.useMemo(() => {
    if (stepId === "workspace" && workspaceKind === "team") {
      return workspaceName.trim().length > 0;
    }
    if (stepId === "profile") {
      return displayName.trim().length > 0;
    }
    return true;
  }, [stepId, workspaceKind, workspaceName, displayName]);

  // Set once the wizard is finished or gone: a step may still hold its `onNext` then.
  const closedRef = React.useRef(false);
  React.useEffect(() => {
    closedRef.current = false;
    return () => {
      closedRef.current = true;
    };
  }, []);

  // What a step's `onNext` does. Read when it is called: a step may keep it while somebody signs in elsewhere.
  const nextRef = React.useRef<(from: OnboardingVisit) => void>(() => undefined);
  nextRef.current = (from) => {
    if (closedRef.current || !isStillReading(reader)) return;
    if (!isAt(from) || !canAdvance) return;
    const next = neighbour(from.step, 1);
    if (next) goTo(next);
    else void handleFinishFree();
  };
  const goNext = React.useCallback(() => nextRef.current(visit), [visit]);

  const goBack = React.useCallback(() => {
    const before = neighbour(current, -1);
    if (before) goTo(before);
  }, [current, neighbour, goTo]);

  const isLast = !neighbour(current, 1);

  // Keyboard Enter navigation (respects inputs that consume Enter, dialogs, or plan cards)
  React.useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== "Enter" || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return;
      if (isLast || stepId === "plan") return;
      // The device step has its own forms (SSH host: Enter tests the connection), and so may an added one;
      // Continue and Skip are explicit there.
      if (stepId === "device" || stepId === null) return;
      const target = e.target as HTMLElement | null;
      if (!target) return;
      if (target.dataset.onboardingEnter === "ignore") return;
      const tag = target.tagName.toLowerCase();
      if (tag === "textarea" || tag === "button" || tag === "a" || tag === "select") return;
      if (canAdvance) {
        e.preventDefault();
        goNext();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [current, stepId, isLast, canAdvance, goNext]);

  const handleEnrollRelay = async () => {
    if (!platform.desktopAuth) return;
    setProbeState((prev) => ({ ...prev, enrollingRelay: true }));
    try {
      const res = await platform.desktopAuth.enrollRelay();
      if (res.ok) {
        toast.success(platform.os === "macos" ? "Added this Mac" : "Added this computer");
        setProbeState((prev) => ({
          ...prev,
          relayOnline: true,
          enrollingRelay: false,
        }));
      } else {
        toast.error(res.error || "Couldn't add this computer");
        setProbeState((prev) => ({ ...prev, enrollingRelay: false }));
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Failed to enroll relay");
      setProbeState((prev) => ({ ...prev, enrollingRelay: false }));
    }
  };

  const handleConnectSource = async (id: "claude" | "codex", name: string) => {
    setConnectingSources((prev) => new Set(prev).add(id));
    try {
      await api.reconnectProvider(id);
      setConnectedSources((prev) => new Set(prev).add(id));
      void queryClient.invalidateQueries();
      toast.success(`Connected ${name}`);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : `Couldn't connect ${name}`);
    } finally {
      setConnectingSources((prev) => {
        const next = new Set(prev);
        next.delete(id);
        return next;
      });
    }
  };

  const handleSaveByok = (e: React.FormEvent) => {
    e.preventDefault();
    const preset = BYOK_OPTIONS.find((p) => p.id === byokPresetId) ?? BYOK_OPTIONS[0]!;
    const key = byokApiKey.trim();
    if (!key) {
      toast.error("Enter an API key first.");
      return;
    }
    createProvider.mutate(
      {
        name: preset.label,
        kind: preset.kind,
        routeKind: "byok",
        scope: byokScope,
        baseUrl: preset.baseUrl,
        wireApi: preset.wireApi,
        apiKey: key,
        enabled: true,
      },
      {
        onSuccess: () => {
          toast.success(`Saved ${preset.label} API key`);
          setSavedByokLabels((prev) =>
            prev.includes(preset.label) ? prev : [...prev, preset.label],
          );
          setByokApiKey("");
          setByokOpen(false);
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const commitInviteTokens = (raw: string) => {
    const pieces = raw
      .split(/[,\s]+/)
      .map((s) => s.trim().toLowerCase())
      .filter(Boolean);
    if (pieces.length === 0) return;
    const valid: string[] = [];
    const invalid: string[] = [];
    for (const p of pieces) {
      if (isValidEmail(p)) valid.push(p);
      else invalid.push(p);
    }
    if (valid.length > 0) {
      setInviteEmails((prev) => {
        const next = new Set(prev);
        for (const v of valid) next.add(v);
        return Array.from(next);
      });
    }
    if (invalid.length > 0) {
      toast.error(`Invalid email: ${invalid[0]}`);
      setInviteInput(invalid.join(", "));
    } else {
      setInviteInput("");
    }
  };

  const buildOnboardingPayload = (): OnboardingCompleteInput => ({
    workspaceKind,
    workspaceName: workspaceName.trim() || undefined,
    defaultThreadVisibility: workspaceKind === "team" ? defaultThreadVisibility : "workspace",
    allowPrivateThreads: true,
    displayName: displayName.trim() || authMe.data?.name || undefined,
    themeMode,
    bgEffect,
    inviteEmails:
      workspaceKind === "team" && inviteEmails.length > 0 ? inviteEmails : undefined,
  });

  const submittingRef = React.useRef(false);
  const handleFinishFree = async () => {
    if (submittingRef.current) return;
    submittingRef.current = true;
    setSubmittingPlan("free");
    try {
      await completeOnboarding.mutateAsync(buildOnboardingPayload());
      if (!isStillReading(reader)) return;
      closedRef.current = true;
      clearOnboardingDraft();
      toast.success("Workspace ready");
      navigate(takeAfterOnboarding(reader.userId), { replace: true });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Could not complete onboarding");
    } finally {
      submittingRef.current = false;
      setSubmittingPlan(null);
    }
  };

  const handleSelectPlan = async (planId: "lite" | "pro" | "max") => {
    if (!paidPlansAvailable || submittingRef.current) return;
    submittingRef.current = true;
    setSubmittingPlan(planId);
    try {
      await completeOnboarding.mutateAsync(buildOnboardingPayload());
      if (!isStillReading(reader)) return;
      clearOnboardingDraft();
      const checkout = await checkoutPlan.mutateAsync({
        planId,
        interval,
        returnUrl: "/new",
      });
      if (checkout.mode === "stripe" && checkout.checkoutUrl) {
        window.location.href = checkout.checkoutUrl;
        return;
      }
      closedRef.current = true;
      toast.success(`Switched to ${planId.toUpperCase()} plan`);
      navigate("/new", { replace: true });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Plan checkout failed");
    } finally {
      submittingRef.current = false;
      setSubmittingPlan(null);
    }
  };

  const serverPlansById = React.useMemo(() => {
    const map = new Map<string, BillingPlan>();
    for (const p of billingPlans.data ?? []) {
      map.set(p.id, p);
    }
    return map;
  }, [billingPlans.data]);

  // Magpie (TON-196): found when the relay already sees it on one of this person's devices, or
  // the desktop probe finds it running on this computer once this computer is added.
  const magpieSetup = useSetupState({ enabled: stepId === "models" });
  const magpieFound =
    magpieSetup.magpieFound ||
    (Boolean(probeState.result?.magpie.reachable) && probeState.relayOnline);

  const desktopSources = React.useMemo(
    () =>
      resolveOnboardingSources(probeState.result, {
        computerAdded: probeState.relayOnline,
        connected: connectedSources,
        connecting: connectingSources,
      }),
    [probeState.result, probeState.relayOnline, connectedSources, connectingSources],
  );

  // GitHub connects through Settings → Integrations' flow: authorize the account, then
  // install the platform app (the server picks the next GitHub page and returns here).
  const host = useCodeProvider();
  const codeProvider = host.loading ? undefined : host.provider;
  const githubIntegration = useGitHubIntegration({ enabled: stepId === "github" && codeProvider?.id === "github", retry: false });
  const connectGitHub = useConnectGitHubIntegration();
  const githubConnectHref = "/settings/account/integrations/github";
  const isGithubExternalInstall = false;
  const githubConnected =
    Boolean(githubIntegration.data?.account?.connected) &&
    (githubIntegration.data?.installations.length ?? 0) > 0;
  const githubLogin = githubIntegration.data?.account?.login ?? authMe.data?.githubLogin;
  const githubAvailable = githubIntegration.data
    ? githubIntegration.data.appConfigured
    : Boolean(providers.data?.installUrl || providers.data?.github);
  const startGitHubConnect = (e: React.MouseEvent<HTMLAnchorElement>) => {
    e.preventDefault();
    connectGitHub.mutate(
      { returnTo: `/onboarding?step=${ONBOARDING_STEPS.github}`, intent: "install" },
      {
        onSuccess: ({ url }) => {
          if (platform.isDesktop) {
            void platform.openExternal(url);
            toast.message("Continue on GitHub in your browser, then come back here.");
          } else {
            window.location.assign(url);
          }
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  return {
    current,
    stepId,
    stepNumber: position.number,
    totalSteps: position.total,
    stepPending: position.pending,
    isLast,
    goToStep: position.goToNumber,
    stepName: stepId === "github" && codeProvider ? `${codeProvider.name} & essentials` : current.name,
    canAdvance,
    goNext,
    goBack,
    handleSignOut,
    signingOut,
    platform,
    desktopDownloadUrl,
    authMe: authMe.data,
    // Step 1-2
    workspaceKind,
    setWorkspaceKind,
    workspaceName,
    setWorkspaceName,
    defaultThreadVisibility,
    setDefaultThreadVisibility,
    displayName,
    setDisplayName,
    // Step 3
    deviceAdded,
    setDeviceAdded,
    // Step 4
    magpieFound,
    probeState,
    desktopSources,
    runLocalAuthProbe,
    handleConnectSource,
    handleEnrollRelay,
    byokOpen,
    setByokOpen,
    byokPresetId,
    setByokPresetId,
    byokScope,
    setByokScope,
    byokApiKey,
    setByokApiKey,
    savedByokLabels,
    savingByok: createProvider.isPending,
    handleSaveByok,
    // Step 5
    codeProvider,
    githubConnected,
    githubAvailable,
    githubLogin,
    githubConnectHref,
    githubConnecting: connectGitHub.isPending,
    isGithubExternalInstall,
    startGitHubConnect,
    themeMode,
    setThemeMode,
    bgEffect,
    setBgEffect,
    inviteInput,
    setInviteInput,
    commitInviteTokens,
    inviteEmails,
    setInviteEmails,
    // Step 6
    billingLoading: billing.isLoading,
    included,
    includedPlanName: billing.data?.plan.name,
    official,
    paidPlansAvailable,
    interval,
    setInterval,
    serverPlansById,
    submittingPlan,
    handleFinishFree,
    handleSelectPlan,
  };
}
