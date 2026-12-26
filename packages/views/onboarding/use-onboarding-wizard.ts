import * as React from "react";
import { useSignOut } from "../settings/use-sign-out";
import { useLocation, useNavigate } from "react-router-dom";
import {
  useApi,
  useAuthMe,
  canChangeWorkspaceConfig,
  useAuthProviders,
  useBillingAccount,
  useBillingPlans,
  useBootstrap,
  useCheckoutPlan,
  useCompleteOnboarding,
  useCodeProvider,
  useConnectGitHubIntegration,
  useCore,
  useCreateProvider,
  useDiscoverLocalSkillsAndMCP,
  useGitHubIntegration,
  useImportMCPServers,
  useImportWorkspaceSkills,
  usePlatform,
  useThemeStore,
  type BillingPlan,
  type LocalDiscoveryResult,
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
import {
  BYOK_OPTIONS,
  ONBOARDING_STEPS,
  STEP_NAMES,
  TOTAL_STEPS,
  nextStep,
  onboardingSteps,
  clearOnboardingDraft,
  groupLocalImportSources,
  isValidEmail,
  loadOnboardingDraft,
  saveOnboardingDraft,
  type LocalAuthProbeState,
} from "./onboarding-model";

const S = ONBOARDING_STEPS;

export function useOnboardingWizard() {
  // This server's download page (TON-190): its own hosted build or its GitHub release.
  const desktopDownloadUrl = useDesktopDownloadInfo().data?.pageUrl;
  const api = useApi();
  const platform = usePlatform();
  const { queryClient } = useCore();
  const location = useLocation();
  const navigate = useNavigate();

  const authMe = useAuthMe();
  const providers = useAuthProviders({ retry: false });
  const bootstrap = useBootstrap();
  const billingPlans = useBillingPlans({ retry: false });
  const billing = useBillingAccount({ retry: false });
  const included = hasIncludedPlan(billing.data);
  const official = billing.data?.officialRoutes !== false;
  // Whoever signs in next may be past onboarding: they don't come back here.
  const { signOut: handleSignOut, pending: signingOut } = useSignOut({ returnHere: false, onSignedOut: clearOnboardingDraft });
  const completeOnboarding = useCompleteOnboarding();
  const checkoutPlan = useCheckoutPlan();
  // TON-106: without a payment provider, paid plans can't be bought here (checkout is 503).
  const paidPlansAvailable = !included && paidPlansAvailableFor(providers.data);
  const createProvider = useCreateProvider();
  const discoverLocal = useDiscoverLocalSkillsAndMCP();
  const importSkills = useImportWorkspaceSkills();
  const importMcps = useImportMCPServers();

  const themeMode = useThemeStore((s) => s.mode);
  const setThemeMode = useThemeStore((s) => s.setMode);
  const bgEffect = useThemeStore((s) => s.bgEffect);
  const setBgEffect = useThemeStore((s) => s.setBgEffect);

  const initialStep = React.useMemo(() => {
    const raw = Number(new URLSearchParams(location.search).get("step"));
    if (Number.isInteger(raw) && raw >= 1 && raw <= TOTAL_STEPS) return raw;
    return 1;
  }, [location.search]);

  const initialDraft = React.useMemo(() => loadOnboardingDraft(), []);

  const [chosenStep, setStep] = React.useState<number>(initialStep);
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

  // Step 5 (Skills): local Skills & MCP import state
  const [discovery, setDiscovery] = React.useState<LocalDiscoveryResult | null>(null);
  const discoveryAttempted = React.useRef(false);
  const [selectedSkills, setSelectedSkills] = React.useState<Record<string, boolean>>({});
  const [selectedMcps, setSelectedMcps] = React.useState<Record<string, boolean>>({});
  const steps = onboardingSteps({
    // Only the desktop app and a local server can read somebody's folders. Nothing is read before the step is open; when it
    // turns out then that it can't be, the next step comes.
    skills: discovery ? !discovery.desktopRequired : platform.isDesktop || bootstrap.data?.authMode !== "jwt",
    plan: paidPlansAvailable,
  });
  // Until this is known the number of steps isn't said, so it doesn't change under somebody's eyes.
  const stepsKnown = !bootstrap.isPending && !providers.isPending && !billing.isPending;
  // A step that isn't there (an older address, or an answer that came later) leads to the next one.
  const step = steps.includes(chosenStep) ? chosenStep : nextStep(steps, chosenStep, 1);
  const lastStep = step === steps[steps.length - 1];
  // TON-126: sharing into the active workspace needs owner/admin there (an invited member
  // onboards into the team they joined); everyone else imports to their personal library.
  const canShareImport = canChangeWorkspaceConfig(authMe.data);
  const [importScope, setImportScope] = React.useState<"workspace" | "personal">(
    workspaceKind === "team" && canShareImport ? "workspace" : "personal",
  );
  const [importDone, setImportDone] = React.useState<{
    skills: number;
    mcps: number;
  } | null>(null);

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

  // Step 7: Billing plan state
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

  // Keep draft persisted across OAuth redirects (e.g. GitHub link on Step 6)
  React.useEffect(() => {
    saveOnboardingDraft({
      workspaceKind,
      workspaceName,
      defaultThreadVisibility,
      displayName,
      inviteEmails,
    });
  }, [workspaceKind, workspaceName, defaultThreadVisibility, displayName, inviteEmails]);

  // Sync default import scope with workspace kind before user touches it
  React.useEffect(() => {
    if (!discoveryAttempted) {
      setImportScope(workspaceKind === "team" && canShareImport ? "workspace" : "personal");
    }
  }, [workspaceKind, discoveryAttempted, canShareImport]);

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
    if (step === S.models && !probedRef.current && platform.isDesktop && platform.probeLocalAuth) {
      probedRef.current = true;
      void runLocalAuthProbe();
    }
  }, [step, platform.isDesktop, platform.probeLocalAuth, runLocalAuthProbe]);

  // Skills step: discover local skills & MCP servers
  const discoverMutateRef = React.useRef(discoverLocal.mutate);
  discoverMutateRef.current = discoverLocal.mutate;

  const runLocalDiscovery = React.useCallback(() => {
    setImportDone(null);
    discoverMutateRef.current(undefined, {
      onSuccess: (res) => {
        setDiscovery(res);
        const skillMap: Record<string, boolean> = {};
        for (const sk of res.skills) {
          skillMap[`${sk.source}:${sk.name}`] = true;
        }
        const mcpMap: Record<string, boolean> = {};
        for (const srv of res.mcpServers) {
          mcpMap[`${srv.source}:${srv.name}`] = true;
        }
        setSelectedSkills(skillMap);
        setSelectedMcps(mcpMap);
      },
      onError: () => {
        setDiscovery({ desktopRequired: !platform.isDesktop, skills: [], mcpServers: [] });
      },
    });
  }, [platform.isDesktop]);

  React.useEffect(() => {
    if (step !== S.skills || discoveryAttempted.current) return;
    discoveryAttempted.current = true;
    runLocalDiscovery();
  }, [step, runLocalDiscovery]);

  const canAdvance = React.useMemo(() => {
    if (step === 1 && workspaceKind === "team") {
      return workspaceName.trim().length > 0;
    }
    if (step === 2) {
      return displayName.trim().length > 0;
    }
    return true;
  }, [step, workspaceKind, workspaceName, displayName]);

  const goNext = React.useCallback(() => {
    if (!canAdvance) return;
    setStep(nextStep(steps, step, 1));
  }, [canAdvance, steps, step]);

  const goBack = React.useCallback(() => {
    setStep(nextStep(steps, step, -1));
  }, [steps, step]);

  // Keyboard Enter navigation (respects inputs that consume Enter, dialogs, or plan cards)
  React.useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== "Enter" || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return;
      if (lastStep) return;
      // The device step has its own forms (SSH host: Enter tests the connection); Continue
      // and Skip are explicit there.
      if (step === S.device) return;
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
  }, [step, lastStep, canAdvance, goNext]);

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

  const chosenSkills = React.useMemo(() => {
    if (!discovery) return [];
    return discovery.skills.filter((sk) => selectedSkills[`${sk.source}:${sk.name}`]);
  }, [discovery, selectedSkills]);

  const chosenMcps = React.useMemo(() => {
    if (!discovery) return [];
    return discovery.mcpServers.filter((srv) => selectedMcps[`${srv.source}:${srv.name}`]);
  }, [discovery, selectedMcps]);

  const totalSelectedImport = chosenSkills.length + chosenMcps.length;

  const handleImportSelected = async () => {
    if (totalSelectedImport === 0) return;
    try {
      const [skillsRes, mcpsRes] = await Promise.all([
        chosenSkills.length > 0
          ? importSkills.mutateAsync({ scope: importScope, skills: chosenSkills })
          : Promise.resolve({ imported: 0, skills: [] }),
        chosenMcps.length > 0
          ? importMcps.mutateAsync({ scope: importScope, servers: chosenMcps })
          : Promise.resolve({ imported: 0, servers: [] }),
      ]);
      setImportDone({ skills: skillsRes.imported, mcps: mcpsRes.imported });
      toast.success(
        `Imported ${skillsRes.imported} skill${skillsRes.imported === 1 ? "" : "s"} and ${mcpsRes.imported} MCP server${mcpsRes.imported === 1 ? "" : "s"}`,
      );
      setStep(S.github);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Import failed");
    }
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

  const handleFinishFree = async () => {
    setSubmittingPlan("free");
    try {
      await completeOnboarding.mutateAsync(buildOnboardingPayload());
      clearOnboardingDraft();
      toast.success("Workspace ready");
      navigate("/new", { replace: true });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Could not complete onboarding");
    } finally {
      setSubmittingPlan(null);
    }
  };

  const handleSelectPlan = async (planId: "lite" | "pro" | "max") => {
    if (!paidPlansAvailable) return;
    setSubmittingPlan(planId);
    try {
      await completeOnboarding.mutateAsync(buildOnboardingPayload());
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
      toast.success(`Switched to ${planId.toUpperCase()} plan`);
      navigate("/new", { replace: true });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Plan checkout failed");
    } finally {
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
  const magpieSetup = useSetupState({ enabled: step === S.models });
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

  const groupedImportSources = React.useMemo(
    () => groupLocalImportSources(discovery),
    [discovery],
  );

  // GitHub connects through Settings → Account → Integrations' flow: authorize the account, then
  // install the platform app (the server picks the next GitHub page and returns here).
  const host = useCodeProvider();
  const codeProvider = host.loading ? undefined : host.provider;
  const githubIntegration = useGitHubIntegration({ enabled: step === S.github && codeProvider?.id === "github", retry: false });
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
      { returnTo: `/onboarding?step=${S.github}`, intent: "install" },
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
    step,
    steps,
    stepsKnown,
    lastStep,
    setStep,
    stepName: step === S.github && codeProvider ? `${codeProvider.name} & essentials` : (STEP_NAMES[step - 1] ?? ""),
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
    discovering: discoverLocal.isPending,
    discovery,
    groupedImportSources,
    canShareImport,
    importScope,
    setImportScope,
    selectedSkills,
    setSelectedSkills,
    selectedMcps,
    setSelectedMcps,
    importDone,
    totalSelectedImport,
    importing: importSkills.isPending || importMcps.isPending,
    runLocalDiscovery,
    handleImportSelected,
    // Step 6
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
    // Step 7
    billingLoading: billing.isLoading,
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
