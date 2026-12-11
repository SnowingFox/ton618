import * as React from "react";
import {
  ArrowLeft,
  ArrowRight,
  Check,
  ChevronDown,
  ChevronUp,
  Download,
  ExternalLink,
  FolderGit2,
  GitPullRequest,
  KeyRound,
  Laptop,
  LogOut,
  Monitor,
  Moon,
  Plug,
  RefreshCw,
  ShieldCheck,
  Sparkles,
  Sun,
  User,
  Users,
  X,
} from "lucide-react";
import { useLocation, useNavigate } from "react-router-dom";
import {
  resolveThemeMode,
  useApi,
  useAuthMe,
  useAuthProviders,
  useBillingPlans,
  useCheckoutPlan,
  useCompleteOnboarding,
  useConnectGitHubIntegration,
  useCore,
  useCreateProvider,
  useDiscoverLocalSkillsAndMCP,
  useGitHubIntegration,
  useImportMCPServers,
  useImportWorkspaceSkills,
  useLogout,
  usePlatform,
  useThemeStore,
  type BillingPlan,
  type LocalAuthProbeResult,
  type LocalDiscoveryResult,
  type LocalMCPCandidate,
  type LocalSkillCandidate,
  type OnboardingCompleteInput,
  type ProviderKind,
  type ProviderWireApi,
  type ThemeMode,
} from "@ton618/core";
import {
  Badge,
  BayerDitherCanvas,
  Button,
  ClaudeCodeLogo,
  CodexLogo,
  DotGridLoader,
  GitHubLogo,
  Input,
  Label,
  MagpieLogo,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Skeleton,
  Switch,
  Ton618Mark,
  buttonVariants,
  cn,
  toast,
} from "@ton618/ui";

const TOTAL_STEPS = 6;
const DRAFT_STORAGE_KEY = "ton618.onboardingDraft";
const DESKTOP_DOWNLOAD_URL = "https://github.com/SnowingFox/ton618/releases";

interface OnboardingDraft {
  workspaceKind: "personal" | "team";
  workspaceName: string;
  defaultThreadVisibility: "workspace" | "private";
  displayName: string;
  inviteEmails: string[];
}

interface ByokPresetOption {
  id: string;
  label: string;
  kind: ProviderKind;
  baseUrl: string;
  wireApi: ProviderWireApi;
  placeholder: string;
}

const BYOK_OPTIONS: readonly ByokPresetOption[] = [
  {
    id: "anthropic",
    label: "Anthropic",
    kind: "anthropic",
    baseUrl: "https://api.anthropic.com",
    wireApi: "anthropic_messages",
    placeholder: "sk-ant-…",
  },
  {
    id: "openai",
    label: "OpenAI",
    kind: "openai",
    baseUrl: "https://api.openai.com/v1",
    wireApi: "responses",
    placeholder: "sk-…",
  },
  {
    id: "openrouter",
    label: "OpenRouter",
    kind: "openrouter",
    baseUrl: "https://openrouter.ai/api/v1",
    wireApi: "chat_completions",
    placeholder: "sk-or-…",
  },
  {
    id: "google",
    label: "Google Gemini",
    kind: "google",
    baseUrl: "https://generativelanguage.googleapis.com/v1beta/openai",
    wireApi: "chat_completions",
    placeholder: "AIza…",
  },
  {
    id: "deepseek",
    label: "DeepSeek",
    kind: "deepseek",
    baseUrl: "https://api.deepseek.com/v1",
    wireApi: "chat_completions",
    placeholder: "sk-…",
  },
];

interface PlanTierSpec {
  id: "lite" | "pro" | "max";
  name: string;
  monthlyUsd: number;
  annualMonthlyUsd: number;
  includedMachineMinutes: number;
  includedModelUsd: number;
  concurrentRamLabel: string;
  maxSizeFallback: string;
  popular?: boolean;
}

const PLAN_TIERS: readonly PlanTierSpec[] = [
  {
    id: "lite",
    name: "Lite",
    monthlyUsd: 20,
    annualMonthlyUsd: 16,
    includedMachineMinutes: 30_000,
    includedModelUsd: 20,
    concurrentRamLabel: "128 GB",
    maxSizeFallback: "Large",
  },
  {
    id: "pro",
    name: "Pro",
    monthlyUsd: 100,
    annualMonthlyUsd: 80,
    includedMachineMinutes: 150_000,
    includedModelUsd: 100,
    concurrentRamLabel: "512 GB",
    maxSizeFallback: "Ultra",
    popular: true,
  },
  {
    id: "max",
    name: "Max",
    monthlyUsd: 200,
    annualMonthlyUsd: 160,
    includedMachineMinutes: 300_000,
    includedModelUsd: 200,
    concurrentRamLabel: "1 TB",
    maxSizeFallback: "Hyper",
  },
];

function formatMaxSize(raw: string | undefined, fallback: string): string {
  const val = raw?.trim();
  if (!val) return fallback;
  return val.charAt(0).toUpperCase() + val.slice(1);
}

function loadDraft(): Partial<OnboardingDraft> {
  try {
    const raw = sessionStorage.getItem(DRAFT_STORAGE_KEY);
    if (!raw) return {};
    return JSON.parse(raw) as Partial<OnboardingDraft>;
  } catch {
    return {};
  }
}

function saveDraft(draft: OnboardingDraft): void {
  try {
    sessionStorage.setItem(DRAFT_STORAGE_KEY, JSON.stringify(draft));
  } catch {
    // Ignore storage failures.
  }
}

function clearDraft(): void {
  try {
    sessionStorage.removeItem(DRAFT_STORAGE_KEY);
  } catch {
    // Ignore storage failures.
  }
}

function getInitials(name: string, email?: string): string {
  const source = name.trim() || email?.split("@")[0] || "T";
  const parts = source.split(/[\s._-]+/).filter(Boolean);
  if (parts.length >= 2) {
    return `${parts[0]![0] ?? ""}${parts[1]![0] ?? ""}`.toUpperCase();
  }
  return source.slice(0, 2).toUpperCase();
}

function sourceDisplayName(source: string): string {
  switch (source) {
    case "claude-code":
      return "Claude Code (~/.claude)";
    case "codex":
      return "Codex (~/.codex)";
    case "agents":
      return "Agents (~/.agents)";
    default:
      return source || "Local";
  }
}

function isValidEmail(raw: string): boolean {
  return /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(raw.trim());
}

/**
 * /onboarding: 6-step monochrome TON 618 onboarding wizard covering Workspace,
 * Profile, Subscriptions/BYOK, Local Skills & MCP import, GitHub & essentials, and Plan.
 */
export function OnboardingPage(): React.JSX.Element {
  const api = useApi();
  const platform = usePlatform();
  const { queryClient } = useCore();
  const location = useLocation();
  const navigate = useNavigate();

  const authMe = useAuthMe();
  const providers = useAuthProviders({ retry: false });
  const billingPlans = useBillingPlans({ retry: false });
  const logout = useLogout();
  const completeOnboarding = useCompleteOnboarding();
  const checkoutPlan = useCheckoutPlan();
  const createProvider = useCreateProvider();
  const discoverLocal = useDiscoverLocalSkillsAndMCP();
  const importSkills = useImportWorkspaceSkills();
  const importMcps = useImportMCPServers();

  const themeMode = useThemeStore((s) => s.mode);
  const setThemeMode = useThemeStore((s) => s.setMode);
  const bgEffect = useThemeStore((s) => s.bgEffect);
  const setBgEffect = useThemeStore((s) => s.setBgEffect);
  const resolvedTheme = resolveThemeMode(themeMode);

  const initialStep = React.useMemo(() => {
    const raw = Number(new URLSearchParams(location.search).get("step"));
    if (Number.isInteger(raw) && raw >= 1 && raw <= TOTAL_STEPS) return raw;
    return 1;
  }, [location.search]);

  const initialDraft = React.useMemo(() => loadDraft(), []);

  const [step, setStep] = React.useState<number>(initialStep);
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

  // Step 3: Local subscriptions probe & inline BYOK state
  const [probeState, setProbeState] = React.useState<{
    loading: boolean;
    result: LocalAuthProbeResult | null;
    relayOnline: boolean;
    enrollingRelay: boolean;
  }>({
    loading: false,
    result: null,
    relayOnline: false,
    enrollingRelay: false,
  });
  const [byokOpen, setByokOpen] = React.useState(false);
  const [byokPresetId, setByokPresetId] = React.useState<string>("anthropic");
  const [byokApiKey, setByokApiKey] = React.useState("");
  const [byokScope, setByokScope] = React.useState<"personal" | "workspace">("personal");
  const [savedByokLabels, setSavedByokLabels] = React.useState<string[]>([]);

  // Step 4: Local Skills & MCP import state
  const [discovery, setDiscovery] = React.useState<LocalDiscoveryResult | null>(null);
  const [discoveryAttempted, setDiscoveryAttempted] = React.useState(false);
  const [selectedSkills, setSelectedSkills] = React.useState<Record<string, boolean>>({});
  const [selectedMcps, setSelectedMcps] = React.useState<Record<string, boolean>>({});
  const [importScope, setImportScope] = React.useState<"workspace" | "personal">(
    workspaceKind === "team" ? "workspace" : "personal",
  );
  const [importDone, setImportDone] = React.useState<{
    skills: number;
    mcps: number;
  } | null>(null);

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

  // Keep draft persisted across OAuth redirects (e.g. GitHub link on Step 5)
  React.useEffect(() => {
    saveDraft({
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
      setImportScope(workspaceKind === "team" ? "workspace" : "personal");
    }
  }, [workspaceKind, discoveryAttempted]);

  // Step 3: Probe local desktop subscriptions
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
    if (step === 3 && !probedRef.current && platform.isDesktop && platform.probeLocalAuth) {
      probedRef.current = true;
      void runLocalAuthProbe();
    }
  }, [step, platform.isDesktop, platform.probeLocalAuth, runLocalAuthProbe]);

  // Step 4: Discover local skills & MCP servers
  const discoverMutateRef = React.useRef(discoverLocal.mutate);
  discoverMutateRef.current = discoverLocal.mutate;

  const runLocalDiscovery = React.useCallback(() => {
    setDiscoveryAttempted(true);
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
    if (step === 4 && !discoveryAttempted) {
      runLocalDiscovery();
    }
  }, [step, discoveryAttempted, runLocalDiscovery]);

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
    setStep((s) => Math.min(TOTAL_STEPS, s + 1));
  }, [canAdvance]);

  const goBack = React.useCallback(() => {
    setStep((s) => Math.max(1, s - 1));
  }, []);

  // Keyboard Enter navigation (respects inputs that consume Enter, dialogs, or step 6 plan cards)
  React.useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== "Enter" || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return;
      if (step >= TOTAL_STEPS) return;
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
  }, [step, canAdvance, goNext]);

  const handleEnrollRelay = async () => {
    if (!platform.desktopAuth) return;
    setProbeState((prev) => ({ ...prev, enrollingRelay: true }));
    try {
      const res = await platform.desktopAuth.enrollRelay();
      if (res.ok) {
        toast.success("Connected local Magpie relay");
        setProbeState((prev) => ({
          ...prev,
          relayOnline: true,
          enrollingRelay: false,
        }));
      } else {
        toast.error(res.error || "Could not connect local relay");
        setProbeState((prev) => ({ ...prev, enrollingRelay: false }));
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Failed to enroll relay");
      setProbeState((prev) => ({ ...prev, enrollingRelay: false }));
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
    return discovery.skills.filter(
      (sk) => selectedSkills[`${sk.source}:${sk.name}`],
    );
  }, [discovery, selectedSkills]);

  const chosenMcps = React.useMemo(() => {
    if (!discovery) return [];
    return discovery.mcpServers.filter(
      (srv) => selectedMcps[`${srv.source}:${srv.name}`],
    );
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
      setStep(5);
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
    defaultThreadVisibility:
      workspaceKind === "team" ? defaultThreadVisibility : "workspace",
    allowPrivateThreads: true,
    displayName: displayName.trim() || authMe.data?.name || undefined,
    themeMode,
    bgEffect,
    inviteEmails:
      workspaceKind === "team" && inviteEmails.length > 0
        ? inviteEmails
        : undefined,
  });

  const handleFinishFree = async () => {
    setSubmittingPlan("free");
    try {
      await completeOnboarding.mutateAsync(buildOnboardingPayload());
      clearDraft();
      toast.success("Workspace ready");
      navigate("/new", { replace: true });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Could not complete onboarding");
    } finally {
      setSubmittingPlan(null);
    }
  };

  const handleSelectPlan = async (planId: "lite" | "pro" | "max") => {
    setSubmittingPlan(planId);
    try {
      await completeOnboarding.mutateAsync(buildOnboardingPayload());
      clearDraft();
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

  const handleSignOut = () => {
    logout.mutate(undefined, {
      onSettled: () => {
        clearDraft();
        queryClient.removeQueries({ queryKey: ["auth"] });
        navigate("/signin", { replace: true });
      },
    });
  };

  const serverPlansById = React.useMemo(() => {
    const map = new Map<string, BillingPlan>();
    for (const p of billingPlans.data ?? []) {
      map.set(p.id, p);
    }
    return map;
  }, [billingPlans.data]);

  // Step 3 rows sorted so detected desktop items float to the top
  const subscriptionRows = React.useMemo(() => {
    const p = probeState.result;
    const isDesktop = platform.isDesktop;

    const magpieDetected = Boolean(isDesktop && p?.magpie.reachable);
    const claudeDetected = Boolean(
      isDesktop &&
        (p?.claudeCode.login === "subscription" || p?.claudeCode.login === "api-key"),
    );
    const codexDetected = Boolean(
      isDesktop &&
        (p?.codex.login === "subscription" || p?.codex.login === "api-key"),
    );

    const rows = [
      {
        id: "magpie" as const,
        name: "Local Magpie",
        detected: magpieDetected,
        subtitle: !isDesktop
          ? "127.0.0.1:3425 · local gateway relay"
          : magpieDetected
            ? `Magpie running locally${p?.magpie.modelCount ? ` · ${p.magpie.modelCount} models` : ""}`
            : "Not detected on 127.0.0.1:3425",
        logo: <MagpieLogo className="size-4 text-foreground" />,
      },
      {
        id: "claude" as const,
        name: "Claude Code",
        detected: claudeDetected,
        subtitle: !isDesktop
          ? "Claude Pro / Max subscription"
          : claudeDetected
            ? `Signed in on this computer${p?.claudeCode.plan ? ` · ${p.claudeCode.plan}` : ""}`
            : "Not signed in — run `claude login` locally",
        logo: <ClaudeCodeLogo className="size-4 text-foreground" />,
      },
      {
        id: "codex" as const,
        name: "Codex",
        detected: codexDetected,
        subtitle: !isDesktop
          ? "ChatGPT Plus / Pro subscription"
          : codexDetected
            ? `Signed in on this computer${p?.codex.plan ? ` · ${p.codex.plan}` : ""}`
            : "Not signed in — run `codex login` locally",
        logo: <CodexLogo className="size-4 text-foreground" />,
      },
    ];

    if (isDesktop) {
      rows.sort((a, b) => Number(b.detected) - Number(a.detected));
    }
    return rows;
  }, [platform.isDesktop, probeState.result]);

  // Step 4 grouped candidates by source
  const groupedImportSources = React.useMemo(() => {
    if (!discovery) return [];
    const groups = new Map<
      string,
      { source: string; skills: LocalSkillCandidate[]; mcps: LocalMCPCandidate[] }
    >();
    const ensure = (source: string) => {
      const key = source || "local";
      let g = groups.get(key);
      if (!g) {
        g = { source: key, skills: [], mcps: [] };
        groups.set(key, g);
      }
      return g;
    };
    for (const sk of discovery.skills) ensure(sk.source).skills.push(sk);
    for (const srv of discovery.mcpServers) ensure(srv.source).mcps.push(srv);
    const order = ["claude-code", "codex", "agents"];
    return Array.from(groups.values()).sort((a, b) => {
      const ia = order.indexOf(a.source);
      const ib = order.indexOf(b.source);
      if (ia !== -1 || ib !== -1) {
        return (ia === -1 ? 99 : ia) - (ib === -1 ? 99 : ib);
      }
      return a.source.localeCompare(b.source);
    });
  }, [discovery]);

  // GitHub connects through Settings → Integrations' flow: authorize the account, then
  // install the platform app (the server picks the next GitHub page and returns here).
  const githubIntegration = useGitHubIntegration({ enabled: step === 5, retry: false });
  const connectGitHub = useConnectGitHubIntegration();
  const githubConnectHref = "/settings/integrations/github";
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
      { returnTo: "/onboarding?step=5", intent: "install" },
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

  return (
    <div className="relative flex min-h-dvh w-full flex-col overflow-x-hidden bg-bg text-foreground">
      {/* Subtle monochrome Bayer dither backdrop */}
      <BayerDitherCanvas
        from={0.2}
        to={0.0}
        slant={0.35}
        cell={3}
        className="inset-0 size-full text-foreground/[0.06]"
      />

      {/* Top bar */}
      <header className="relative z-10 flex h-14 shrink-0 items-center justify-between px-5 sm:px-8">
        <div className="inline-flex items-center gap-2 select-none">
          <Ton618Mark size={18} className="text-foreground" />
          <span className="text-label font-semibold tracking-[-0.03em] text-foreground">
            TON 618
          </span>
        </div>

        <div className="flex items-center gap-2">
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            onClick={() => setThemeMode(resolvedTheme === "dark" ? "light" : "dark")}
            aria-label={
              resolvedTheme === "dark" ? "Switch to light mode" : "Switch to dark mode"
            }
          >
            {resolvedTheme === "dark" ? (
              <Sun className="size-3.5" />
            ) : (
              <Moon className="size-3.5" />
            )}
          </Button>
          <Button
            type="button"
            variant="ghost"
            size="sm"
            disabled={logout.isPending}
            onClick={handleSignOut}
            className="text-muted-foreground-1"
          >
            <LogOut className="size-3.5" />
            <span>Sign out</span>
          </Button>
        </div>
      </header>

      {/* Main centered wizard card */}
      <main className="relative z-10 flex flex-1 flex-col items-center justify-center px-4 py-6 sm:py-10">
        <div
          className={cn(
            "flex w-full flex-col gap-6 rounded-[var(--radius-panel)] border-[0.5px] border-card-hairline bg-card p-6 shadow-sheet transition-[max-width] duration-200 sm:p-7",
            step === 6 ? "max-w-[820px]" : "max-w-[540px]",
          )}
        >
          {/* STEP 1: Workspace */}
          {step === 1 && (
            <div className="flex flex-col gap-5">
              <div className="flex flex-col gap-1">
                <h1 className="text-title-lg font-semibold tracking-[-0.025em] text-foreground">
                  Who is this workspace for?
                </h1>
                <p className="text-caption text-muted-foreground-2">
                  You can invite people later either way.
                </p>
              </div>

              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                <button
                  type="button"
                  onClick={() => setWorkspaceKind("personal")}
                  className={cn(
                    "flex cursor-pointer flex-col gap-3 rounded-[var(--radius-card)] border p-4 text-left transition-colors",
                    workspaceKind === "personal"
                      ? "border-foreground bg-secondary/45"
                      : "border-border-2 bg-section/40 hover:border-border-3 hover:bg-section",
                  )}
                >
                  <div className="flex items-center justify-between">
                    <span className="flex size-8 items-center justify-center rounded-md bg-card text-foreground shadow-plate ring-[0.5px] ring-border-2">
                      <User className="size-4" />
                    </span>
                    <RadioIndicator checked={workspaceKind === "personal"} />
                  </div>
                  <div className="flex flex-col gap-0.5">
                    <span className="text-label font-medium text-foreground">Just me</span>
                    <span className="text-caption text-muted-foreground-2">
                      Your repos, your plan
                    </span>
                  </div>
                </button>

                <button
                  type="button"
                  onClick={() => setWorkspaceKind("team")}
                  className={cn(
                    "flex cursor-pointer flex-col gap-3 rounded-[var(--radius-card)] border p-4 text-left transition-colors",
                    workspaceKind === "team"
                      ? "border-foreground bg-secondary/45"
                      : "border-border-2 bg-section/40 hover:border-border-3 hover:bg-section",
                  )}
                >
                  <div className="flex items-center justify-between">
                    <span className="flex size-8 items-center justify-center rounded-md bg-card text-foreground shadow-plate ring-[0.5px] ring-border-2">
                      <Users className="size-4" />
                    </span>
                    <RadioIndicator checked={workspaceKind === "team"} />
                  </div>
                  <div className="flex flex-col gap-0.5">
                    <span className="text-label font-medium text-foreground">My team</span>
                    <span className="text-caption text-muted-foreground-2">
                      Shared threads, cloud machines and reviews
                    </span>
                  </div>
                </button>
              </div>

              {workspaceKind === "team" && (
                <div className="flex flex-col gap-4 rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-section p-4">
                  <div className="flex flex-col gap-1.5">
                    <Label htmlFor="ob-ws-name" className="text-caption text-muted-foreground-1">
                      Workspace name
                    </Label>
                    <Input
                      id="ob-ws-name"
                      value={workspaceName}
                      onChange={(e) => setWorkspaceName(e.target.value)}
                      placeholder="Acme Engineering"
                      autoFocus
                    />
                  </div>

                  <div className="flex flex-col gap-2">
                    <span className="text-caption font-medium text-muted-foreground-1">
                      Default thread visibility
                    </span>
                    <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                      {(
                        [
                          {
                            id: "workspace" as const,
                            label: "Everyone in workspace",
                            desc: "Shared by default",
                          },
                          {
                            id: "private" as const,
                            label: "Private by default",
                            desc: "Only visible to creator",
                          },
                        ] as const
                      ).map((opt) => {
                        const active = defaultThreadVisibility === opt.id;
                        return (
                          <button
                            key={opt.id}
                            type="button"
                            onClick={() => setDefaultThreadVisibility(opt.id)}
                            className={cn(
                              "flex cursor-pointer items-center justify-between gap-2 rounded-md border px-3 py-2 text-left transition-colors",
                              active
                                ? "border-foreground bg-card shadow-plate"
                                : "border-border-2 bg-card/50 hover:border-border-3",
                            )}
                          >
                            <div className="flex min-w-0 flex-col">
                              <span className="text-caption font-medium text-foreground">
                                {opt.label}
                              </span>
                              <span className="text-micro text-muted-foreground-2">
                                {opt.desc}
                              </span>
                            </div>
                            <RadioIndicator checked={active} />
                          </button>
                        );
                      })}
                    </div>
                    <p className="text-micro text-muted-foreground-2">
                      Private threads are hidden even from workspace admins.
                    </p>
                  </div>
                </div>
              )}
            </div>
          )}

          {/* STEP 2: Profile */}
          {step === 2 && (
            <div className="flex flex-col gap-5">
              <div className="flex flex-col gap-1">
                <h1 className="text-title-lg font-semibold tracking-[-0.025em] text-foreground">
                  What should we call you?
                </h1>
                <p className="text-caption text-muted-foreground-2">
                  Used on shared threads, commits, and workspace invitations.
                </p>
              </div>

              <div className="flex items-center gap-4 rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-section p-4">
                {authMe.data?.avatarUrl ? (
                  <img
                    src={authMe.data.avatarUrl}
                    alt=""
                    className="size-12 shrink-0 rounded-full object-cover ring-[0.5px] ring-border-2"
                  />
                ) : (
                  <div className="flex size-12 shrink-0 items-center justify-center rounded-full bg-primary text-label font-semibold text-primary-foreground">
                    {getInitials(displayName, authMe.data?.email)}
                  </div>
                )}
                <div className="flex min-w-0 flex-col gap-0.5">
                  <span className="truncate text-label font-medium text-foreground">
                    {displayName.trim() || "Your name"}
                  </span>
                  <span className="truncate text-caption text-muted-foreground-2">
                    {authMe.data?.email ||
                      (authMe.data?.githubLogin ? `@${authMe.data.githubLogin}` : "Workspace member")}
                  </span>
                </div>
              </div>

              <div className="flex flex-col gap-3.5">
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="ob-display-name" className="text-caption text-muted-foreground-1">
                    Your name
                  </Label>
                  <Input
                    id="ob-display-name"
                    value={displayName}
                    onChange={(e) => setDisplayName(e.target.value)}
                    placeholder="Ada Lovelace"
                    autoFocus
                  />
                </div>

                {workspaceKind === "personal" && (
                  <div className="flex flex-col gap-1.5">
                    <Label htmlFor="ob-personal-ws" className="text-caption text-muted-foreground-1">
                      Workspace name{" "}
                      <span className="text-muted-foreground-3">(optional)</span>
                    </Label>
                    <Input
                      id="ob-personal-ws"
                      value={workspaceName}
                      onChange={(e) => setWorkspaceName(e.target.value)}
                      placeholder="Personal Workspace"
                    />
                  </div>
                )}
              </div>
            </div>
          )}

          {/* STEP 3: Model subscriptions */}
          {step === 3 && (
            <div className="flex flex-col gap-5">
              <div className="flex items-start justify-between gap-3">
                <div className="flex flex-col gap-1">
                  <h1 className="text-title-lg font-semibold tracking-[-0.025em] text-foreground">
                    Bring a model subscription
                  </h1>
                  <p className="text-caption text-muted-foreground-2">
                    TON 618 runs on plans you already pay for — personal subscriptions stay
                    strictly yours at $0 platform fee.
                  </p>
                </div>
                {platform.isDesktop && platform.probeLocalAuth && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="xs"
                    disabled={probeState.loading}
                    onClick={() => void runLocalAuthProbe()}
                    className="shrink-0"
                  >
                    <RefreshCw className="size-3.5" />
                    <span>Rescan</span>
                  </Button>
                )}
              </div>

              {/* Subscription & local relay list */}
              <div className="divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-section">
                {probeState.loading ? (
                  <div className="divide-y-[0.5px] divide-border-1" aria-hidden="true">
                    {[0, 1, 2].map((idx) => (
                      <div key={idx} className="flex items-center justify-between gap-3 px-4 py-3">
                        <div className="flex items-center gap-3">
                          <Skeleton className="size-7 rounded-md" />
                          <div className="flex flex-col gap-1">
                            <Skeleton className="h-3.5 w-28 rounded-[3px]" />
                            <Skeleton className="h-3 w-44 rounded-[3px]" />
                          </div>
                        </div>
                        <Skeleton className="h-6 w-20 rounded-full" />
                      </div>
                    ))}
                  </div>
                ) : (
                  subscriptionRows.map((row) => (
                    <div
                      key={row.id}
                      className="flex flex-wrap items-center justify-between gap-3 px-4 py-3"
                    >
                      <div className="flex min-w-0 items-center gap-3">
                        <span className="flex size-8 shrink-0 items-center justify-center rounded-md bg-card shadow-plate ring-[0.5px] ring-border-2">
                          {row.logo}
                        </span>
                        <div className="flex min-w-0 flex-col gap-0.5">
                          <div className="flex items-center gap-2">
                            <span className="text-label font-medium text-foreground">
                              {row.name}
                            </span>
                            {row.detected && (
                              <span className="inline-flex items-center gap-1 rounded-full bg-success/15 px-2 py-0.5 text-[10px] font-medium text-success">
                                <Check className="size-2.5" />
                                <span>Detected</span>
                              </span>
                            )}
                          </div>
                          <span className="truncate text-micro text-muted-foreground-2">
                            {row.subtitle}
                          </span>
                        </div>
                      </div>

                      <div className="shrink-0">
                        {!platform.isDesktop ? (
                          <Badge variant="secondary">Desktop only</Badge>
                        ) : row.id === "magpie" && row.detected ? (
                          probeState.relayOnline ? (
                            <span className="inline-flex items-center gap-1 rounded-full bg-success/15 px-2.5 py-1 text-micro font-medium text-success">
                              <Check className="size-3" />
                              <span>Connected</span>
                            </span>
                          ) : (
                            <Button
                              type="button"
                              variant="outline"
                              size="xs"
                              disabled={probeState.enrollingRelay || !platform.desktopAuth}
                              onClick={() => void handleEnrollRelay()}
                            >
                              {probeState.enrollingRelay ? (
                                <DotGridLoader size={10} label="Connecting" />
                              ) : null}
                              <span>Connect local Magpie relay</span>
                            </Button>
                          )
                        ) : row.detected ? (
                          <Badge variant="outline">Ready</Badge>
                        ) : (
                          <Badge variant="ghost">Not found</Badge>
                        )}
                      </div>
                    </div>
                  ))
                )}
              </div>

              {!platform.isDesktop && (
                <div className="flex flex-wrap items-center justify-between gap-3 rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-section/60 px-4 py-3 text-caption">
                  <div className="flex min-w-0 flex-1 items-start gap-2.5">
                    <Laptop className="mt-0.5 size-4 shrink-0 text-muted-foreground-1" />
                    <p className="text-muted-foreground-1">
                      Connect TON 618 Desktop to relay your local Magpie &amp; subscriptions
                      safely (never shared with anyone else).
                    </p>
                  </div>
                  <a
                    href={DESKTOP_DOWNLOAD_URL}
                    target="_blank"
                    rel="noreferrer"
                    className={buttonVariants({ variant: "outline", size: "xs" })}
                  >
                    <Download className="size-3" />
                    <span>Desktop app</span>
                  </a>
                </div>
              )}

              {/* Inline quick-expand BYOK */}
              <div className="overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-card">
                <button
                  type="button"
                  onClick={() => setByokOpen((v) => !v)}
                  className="flex w-full cursor-pointer items-center justify-between gap-3 px-4 py-3 text-left transition-colors hover:bg-section"
                >
                  <div className="flex items-center gap-2.5">
                    <KeyRound className="size-4 text-muted-foreground-1" />
                    <div className="flex flex-col">
                      <span className="text-label font-medium text-foreground">
                        Add API key (BYOK)
                      </span>
                      <span className="text-micro text-muted-foreground-2">
                        {savedByokLabels.length > 0
                          ? `Added: ${savedByokLabels.join(", ")}`
                          : "Bring your own Anthropic, OpenAI, OpenRouter, or Gemini key"}
                      </span>
                    </div>
                  </div>
                  {byokOpen ? (
                    <ChevronUp className="size-4 text-muted-foreground-2" />
                  ) : (
                    <ChevronDown className="size-4 text-muted-foreground-2" />
                  )}
                </button>

                {byokOpen && (
                  <form
                    onSubmit={handleSaveByok}
                    className="flex flex-col gap-3 border-t-[0.5px] border-border-1 bg-section/50 p-4"
                  >
                    <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                      <div className="flex flex-col gap-1">
                        <Label htmlFor="ob-byok-provider" className="text-micro text-muted-foreground-2">
                          Provider
                        </Label>
                        <Select
                          value={byokPresetId}
                          onValueChange={(v) => {
                            if (v) setByokPresetId(v);
                          }}
                        >
                          <SelectTrigger id="ob-byok-provider" size="sm" className="w-full">
                            <SelectValue>
                              {BYOK_OPTIONS.find((p) => p.id === byokPresetId)?.label}
                            </SelectValue>
                          </SelectTrigger>
                          <SelectContent>
                            {BYOK_OPTIONS.map((opt) => (
                              <SelectItem key={opt.id} value={opt.id}>
                                {opt.label}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      </div>

                      <div className="flex flex-col gap-1">
                        <Label htmlFor="ob-byok-scope" className="text-micro text-muted-foreground-2">
                          Scope
                        </Label>
                        <Select
                          value={byokScope}
                          onValueChange={(v) => {
                            if (v === "personal" || v === "workspace") setByokScope(v);
                          }}
                        >
                          <SelectTrigger id="ob-byok-scope" size="sm" className="w-full">
                            <SelectValue>
                              {byokScope === "personal" ? "Personal only" : "Share with workspace"}
                            </SelectValue>
                          </SelectTrigger>
                          <SelectContent>
                            <SelectItem value="personal">Personal only</SelectItem>
                            <SelectItem value="workspace">Share with workspace</SelectItem>
                          </SelectContent>
                        </Select>
                      </div>
                    </div>

                    <div className="flex gap-2">
                      <Input
                        type="password"
                        value={byokApiKey}
                        onChange={(e) => setByokApiKey(e.target.value)}
                        placeholder={
                          BYOK_OPTIONS.find((p) => p.id === byokPresetId)?.placeholder ?? "sk-…"
                        }
                        data-onboarding-enter="ignore"
                        className="font-mono"
                      />
                      <Button
                        type="submit"
                        size="default"
                        disabled={createProvider.isPending || !byokApiKey.trim()}
                      >
                        {createProvider.isPending ? "Saving…" : "Save key"}
                      </Button>
                    </div>
                  </form>
                )}
              </div>
            </div>
          )}

          {/* STEP 4: Local Skills & MCP Import */}
          {step === 4 && (
            <div className="flex flex-col gap-5">
              <div className="flex items-start justify-between gap-3">
                <div className="flex flex-col gap-1">
                  <h1 className="text-title-lg font-semibold tracking-[-0.025em] text-foreground">
                    Import your local Skills &amp; MCP
                  </h1>
                  <p className="text-caption text-muted-foreground-2">
                    Bring skills and MCP servers from{" "}
                    <code className="font-mono text-foreground">~/.claude</code>,{" "}
                    <code className="font-mono text-foreground">~/.codex</code>, and{" "}
                    <code className="font-mono text-foreground">~/.agents</code>.
                  </p>
                </div>
                {!discovery?.desktopRequired && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="xs"
                    disabled={discoverLocal.isPending}
                    onClick={runLocalDiscovery}
                    className="shrink-0"
                  >
                    <RefreshCw className="size-3.5" />
                    <span>Rescan</span>
                  </Button>
                )}
              </div>

              {discoverLocal.isPending ? (
                <div className="flex flex-col gap-3 rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-section p-4">
                  <div className="flex items-center gap-2 text-caption text-muted-foreground-1">
                    <DotGridLoader size={12} label="Scanning local directories" />
                    <span className="ton-shimmer">
                      Scanning ~/.claude, ~/.codex, and ~/.agents…
                    </span>
                  </div>
                  <div className="flex flex-col gap-2" aria-hidden="true">
                    <Skeleton className="h-10 w-full rounded-md" />
                    <Skeleton className="h-10 w-full rounded-md" />
                    <Skeleton className="h-10 w-full rounded-md" />
                  </div>
                </div>
              ) : discovery?.desktopRequired ? (
                <div className="flex flex-col gap-3 rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-section p-5">
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex items-center gap-2 text-label font-medium text-foreground">
                      <Sparkles className="size-4 text-muted-foreground-1" />
                      <span>Local skill &amp; MCP scanning</span>
                    </div>
                    <Badge variant="secondary">Desktop only</Badge>
                  </div>
                  <p className="text-caption leading-relaxed text-muted-foreground-2">
                    You can import your{" "}
                    <code className="font-mono text-foreground">~/.claude</code>,{" "}
                    <code className="font-mono text-foreground">~/.codex</code>, and{" "}
                    <code className="font-mono text-foreground">~/.agents</code> skills &amp;
                    MCP servers anytime from TON 618 Desktop or{" "}
                    <span className="font-medium text-foreground">
                      Settings → Instructions &amp; MCP
                    </span>
                    .
                  </p>
                </div>
              ) : groupedImportSources.length === 0 ? (
                <div className="flex flex-col items-center gap-2 rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-section px-4 py-8 text-center">
                  <Sparkles className="size-5 text-muted-foreground-3" />
                  <p className="text-label font-medium text-foreground">
                    No local skills or MCP servers found
                  </p>
                  <p className="max-w-sm text-caption text-muted-foreground-2">
                    Nothing was detected in ~/.claude, ~/.codex, or ~/.agents. You can
                    add or import them anytime in Settings → Instructions &amp; MCP.
                  </p>
                </div>
              ) : (
                <div className="flex flex-col gap-3.5">
                  {/* Scope selector + cloud sync explanation */}
                  <div className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-section px-3.5 py-2.5">
                    <span className="text-caption font-medium text-foreground">
                      Import scope
                    </span>
                    <div className="inline-flex rounded-md bg-secondary p-0.5">
                      {(
                        [
                          { id: "workspace" as const, label: "Share with workspace" },
                          { id: "personal" as const, label: "Personal only" },
                        ] as const
                      ).map((opt) => (
                        <button
                          key={opt.id}
                          type="button"
                          onClick={() => setImportScope(opt.id)}
                          className={cn(
                            "h-7 cursor-pointer rounded-[calc(var(--radius-button)-2px)] px-2.5 text-micro font-medium transition-colors",
                            importScope === opt.id
                              ? "bg-card text-foreground shadow-plate"
                              : "text-muted-foreground-1 hover:text-foreground",
                          )}
                        >
                          {opt.label}
                        </button>
                      ))}
                    </div>
                  </div>

                  {/* Selectable grouped checklist */}
                  <div className="max-h-[260px] divide-y-[0.5px] divide-border-1 overflow-y-auto rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-card">
                    {groupedImportSources.map((group) => (
                      <div key={group.source} className="flex flex-col">
                        <div className="flex items-center justify-between bg-section/80 px-3.5 py-1.5 text-micro font-medium text-muted-foreground-2">
                          <span>{sourceDisplayName(group.source)}</span>
                          <span className="font-mono tabular-nums">
                            {group.skills.length + group.mcps.length}
                          </span>
                        </div>
                        <div className="divide-y-[0.5px] divide-border-1">
                          {group.skills.map((sk) => {
                            const key = `${sk.source}:${sk.name}`;
                            const checked = Boolean(selectedSkills[key]);
                            return (
                              <label
                                key={`sk-${key}`}
                                className="flex cursor-pointer items-start gap-3 px-3.5 py-2.5 transition-colors hover:bg-section/50"
                              >
                                <input
                                  type="checkbox"
                                  checked={checked}
                                  onChange={(e) =>
                                    setSelectedSkills((prev) => ({
                                      ...prev,
                                      [key]: e.target.checked,
                                    }))
                                  }
                                  className="mt-0.5 size-3.5 shrink-0 accent-foreground"
                                />
                                <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                                  <div className="flex items-center gap-2">
                                    <span className="truncate text-caption font-medium text-foreground">
                                      {sk.name}
                                    </span>
                                    <Badge variant="outline" className="h-4 px-1.5 font-mono text-[10px]">
                                      SKILL
                                    </Badge>
                                  </div>
                                  {sk.description && (
                                    <span className="line-clamp-1 text-micro text-muted-foreground-2">
                                      {sk.description}
                                    </span>
                                  )}
                                </div>
                              </label>
                            );
                          })}
                          {group.mcps.map((srv) => {
                            const key = `${srv.source}:${srv.name}`;
                            const checked = Boolean(selectedMcps[key]);
                            return (
                              <label
                                key={`mcp-${key}`}
                                className="flex cursor-pointer items-start gap-3 px-3.5 py-2.5 transition-colors hover:bg-section/50"
                              >
                                <input
                                  type="checkbox"
                                  checked={checked}
                                  onChange={(e) =>
                                    setSelectedMcps((prev) => ({
                                      ...prev,
                                      [key]: e.target.checked,
                                    }))
                                  }
                                  className="mt-0.5 size-3.5 shrink-0 accent-foreground"
                                />
                                <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                                  <div className="flex items-center gap-2">
                                    <Plug className="size-3 shrink-0 text-muted-foreground-2" />
                                    <span className="truncate text-caption font-medium text-foreground">
                                      {srv.name}
                                    </span>
                                    <Badge variant="secondary" className="h-4 px-1.5 font-mono text-[10px]">
                                      MCP · {srv.transport || "stdio"}
                                    </Badge>
                                  </div>
                                  <span className="truncate font-mono text-micro text-muted-foreground-2">
                                    {srv.url ||
                                      `${srv.command ?? ""} ${(srv.args ?? []).join(" ")}`.trim()}
                                  </span>
                                </div>
                              </label>
                            );
                          })}
                        </div>
                      </div>
                    ))}
                  </div>

                  <p className="text-micro text-muted-foreground-2">
                    Imported skills and MCP servers automatically sync to every cloud machine
                    you start.
                  </p>

                  {importDone && (
                    <div className="flex items-center gap-2 rounded-md bg-success/12 px-3 py-2 text-caption text-success">
                      <Check className="size-3.5 shrink-0" />
                      <span>
                        Imported {importDone.skills} skills and {importDone.mcps} MCP servers.
                      </span>
                    </div>
                  )}
                </div>
              )}
            </div>
          )}

          {/* STEP 5: Connect GitHub & essentials */}
          {step === 5 && (
            <div className="flex flex-col gap-5">
              <div className="flex flex-col gap-1">
                <h1 className="text-title-lg font-semibold tracking-[-0.025em] text-foreground">
                  Connect GitHub &amp; essentials
                </h1>
                <p className="text-caption text-muted-foreground-2">
                  Give cloud agents scoped repository access and tune your workspace defaults.
                </p>
              </div>

              {/* GitHub card */}
              <div className="flex flex-col gap-3.5 rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-section p-4">
                <div className="flex items-center justify-between gap-3">
                  <div className="flex items-center gap-2.5">
                    <GitHubLogo className="size-5 text-foreground" />
                    <span className="text-label font-medium text-foreground">GitHub</span>
                  </div>
                  {githubConnected ? (
                    <span className="inline-flex items-center gap-1.5 rounded-full bg-success/15 px-2.5 py-0.5 text-micro font-medium text-success">
                      <Check className="size-3" />
                      <span>Connected · @{githubLogin}</span>
                    </span>
                  ) : githubAvailable ? (
                    <a
                      href={githubConnectHref}
                      onClick={startGitHubConnect}
                      aria-busy={connectGitHub.isPending || undefined}
                      target={isGithubExternalInstall ? "_blank" : undefined}
                      rel={isGithubExternalInstall ? "noreferrer" : undefined}
                      className={buttonVariants({ variant: "default", size: "sm" })}
                    >
                      <GitHubLogo className="size-3.5" />
                      <span>Connect GitHub</span>
                      {isGithubExternalInstall && <ExternalLink className="size-3" />}
                    </a>
                  ) : (
                    <Badge variant="secondary">Not configured</Badge>
                  )}
                </div>

                <div className="divide-y-[0.5px] divide-border-1 overflow-hidden rounded-md border-[0.5px] border-border-1 bg-card">
                  <div className="flex items-center gap-2.5 px-3 py-2 text-caption text-foreground">
                    <FolderGit2 className="size-3.5 shrink-0 text-muted-foreground-1" />
                    <span>Only the repositories you pick</span>
                  </div>
                  <div className="flex items-center gap-2.5 px-3 py-2 text-caption text-foreground">
                    <GitPullRequest className="size-3.5 shrink-0 text-muted-foreground-1" />
                    <span>Changes arrive as pull requests</span>
                  </div>
                  <div className="flex items-center gap-2.5 px-3 py-2 text-caption text-foreground">
                    <ShieldCheck className="size-3.5 shrink-0 text-muted-foreground-1" />
                    <span>No token on the machine</span>
                  </div>
                </div>
              </div>

              {/* Recommended controls */}
              <div className="divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-card">
                {/* Theme & surface */}
                <div className="flex flex-col gap-3 px-4 py-3">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex flex-col">
                      <span className="text-caption font-medium text-foreground">
                        Theme &amp; surface
                      </span>
                      <span className="text-micro text-muted-foreground-2">
                        Applied live to this workspace
                      </span>
                    </div>
                    <div className="inline-flex rounded-md bg-secondary p-0.5">
                      {(
                        [
                          { id: "light" as ThemeMode, label: "Light", icon: Sun },
                          { id: "dark" as ThemeMode, label: "Dark", icon: Moon },
                          { id: "system" as ThemeMode, label: "System", icon: Monitor },
                        ] as const
                      ).map((opt) => {
                        const Icon = opt.icon;
                        return (
                          <button
                            key={opt.id}
                            type="button"
                            onClick={() => setThemeMode(opt.id)}
                            className={cn(
                              "inline-flex h-7 cursor-pointer items-center gap-1 rounded-[calc(var(--radius-button)-2px)] px-2 text-micro font-medium transition-colors",
                              themeMode === opt.id
                                ? "bg-card text-foreground shadow-plate"
                                : "text-muted-foreground-1 hover:text-foreground",
                            )}
                          >
                            <Icon className="size-3" />
                            <span>{opt.label}</span>
                          </button>
                        );
                      })}
                    </div>
                  </div>
                  <div className="flex items-center justify-between border-t-[0.5px] border-border-1 pt-2.5">
                    <span className="text-caption text-muted-foreground-1">
                      Subtle paper / film grain
                    </span>
                    <Switch
                      size="sm"
                      checked={bgEffect === "grain"}
                      onCheckedChange={(checked) =>
                        setBgEffect(checked ? "grain" : "none")
                      }
                    />
                  </div>
                </div>

                {/* Invite teammates (team workspaces) */}
                {workspaceKind === "team" && (
                  <div className="flex flex-col gap-2.5 px-4 py-3">
                    <div className="flex flex-col">
                      <span className="text-caption font-medium text-foreground">
                        Invite teammates
                      </span>
                      <span className="text-micro text-muted-foreground-2">
                        Press Enter or comma to add emails. Sent when setup finishes.
                      </span>
                    </div>
                    <div className="flex gap-2">
                      <Input
                        type="text"
                        value={inviteInput}
                        data-onboarding-enter="ignore"
                        onChange={(e) => {
                          const val = e.target.value;
                          if (val.includes(",")) {
                            commitInviteTokens(val);
                          } else {
                            setInviteInput(val);
                          }
                        }}
                        onKeyDown={(e) => {
                          if (e.key === "Enter" || e.key === ",") {
                            e.preventDefault();
                            commitInviteTokens(inviteInput);
                          }
                        }}
                        onBlur={() => {
                          if (inviteInput.trim()) commitInviteTokens(inviteInput);
                        }}
                        placeholder="alex@acme.dev, sam@acme.dev"
                      />
                    </div>
                    {inviteEmails.length > 0 && (
                      <div className="flex flex-wrap gap-1.5">
                        {inviteEmails.map((em) => (
                          <span
                            key={em}
                            className="inline-flex items-center gap-1 rounded-full border-[0.5px] border-border-2 bg-secondary px-2.5 py-0.5 text-micro text-foreground"
                          >
                            <span>{em}</span>
                            <button
                              type="button"
                              aria-label={`Remove ${em}`}
                              onClick={() =>
                                setInviteEmails((prev) => prev.filter((x) => x !== em))
                              }
                              className="cursor-pointer text-muted-foreground-2 hover:text-foreground"
                            >
                              <X className="size-3" />
                            </button>
                          </span>
                        ))}
                      </div>
                    )}
                  </div>
                )}

                {/* Desktop app status */}
                <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3">
                  <div className="flex min-w-0 items-center gap-2.5">
                    <Laptop className="size-4 shrink-0 text-muted-foreground-1" />
                    <div className="flex min-w-0 flex-col">
                      <span className="text-caption font-medium text-foreground">
                        Desktop app
                      </span>
                      <span className="truncate text-micro text-muted-foreground-2">
                        {platform.isDesktop
                          ? "Local execution and model relay ready on this device"
                          : "Run threads locally & relay your Magpie"}
                      </span>
                    </div>
                  </div>
                  {platform.isDesktop ? (
                    <span className="inline-flex items-center gap-1 rounded-full bg-success/15 px-2.5 py-0.5 text-micro font-medium text-success">
                      <Check className="size-3" />
                      <span>Desktop relay ready</span>
                    </span>
                  ) : (
                    <a
                      href={DESKTOP_DOWNLOAD_URL}
                      target="_blank"
                      rel="noreferrer"
                      className={buttonVariants({ variant: "outline", size: "xs" })}
                    >
                      <Download className="size-3" />
                      <span>Download</span>
                    </a>
                  )}
                </div>
              </div>
            </div>
          )}

          {/* STEP 6: Pick a plan */}
          {step === 6 && (
            <div className="flex flex-col gap-5">
              <div className="flex flex-wrap items-end justify-between gap-3">
                <div className="flex flex-col gap-1">
                  <h1 className="text-title-lg font-semibold tracking-[-0.025em] text-foreground">
                    Pick a plan
                  </h1>
                  <p className="text-caption text-muted-foreground-2">
                    Cloud machine minutes plus included model credits — change or cancel anytime.
                  </p>
                </div>

                {/* Monthly / Annual toggle */}
                <div className="inline-flex rounded-md bg-secondary p-0.5">
                  <button
                    type="button"
                    onClick={() => setInterval("monthly")}
                    className={cn(
                      "h-7 cursor-pointer rounded-[calc(var(--radius-button)-2px)] px-3 text-caption font-medium transition-colors",
                      interval === "monthly"
                        ? "bg-card text-foreground shadow-plate"
                        : "text-muted-foreground-1 hover:text-foreground",
                    )}
                  >
                    Monthly
                  </button>
                  <button
                    type="button"
                    onClick={() => setInterval("annual")}
                    className={cn(
                      "inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-[calc(var(--radius-button)-2px)] px-3 text-caption font-medium transition-colors",
                      interval === "annual"
                        ? "bg-card text-foreground shadow-plate"
                        : "text-muted-foreground-1 hover:text-foreground",
                    )}
                  >
                    <span>Annual</span>
                    <span className="rounded-full bg-primary/10 px-1.5 py-0.5 font-mono text-[10px] text-foreground">
                      Save 20%
                    </span>
                  </button>
                </div>
              </div>

              <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
                {PLAN_TIERS.map((tier) => {
                  const serverPlan = serverPlansById.get(tier.id);
                  const maxSize = formatMaxSize(serverPlan?.maxSize, tier.maxSizeFallback);
                  const priceUsd =
                    interval === "annual" ? tier.annualMonthlyUsd : tier.monthlyUsd;
                  const isBusy = submittingPlan === tier.id;

                  return (
                    <div
                      key={tier.id}
                      className={cn(
                        "flex flex-col justify-between gap-5 rounded-[var(--radius-card)] border p-4 transition-colors",
                        tier.popular
                          ? "border-foreground bg-section/70 shadow-plate"
                          : "border-border-2 bg-card",
                      )}
                    >
                      <div className="flex flex-col gap-4">
                        <div className="flex items-center justify-between gap-2">
                          <span className="text-title-sm font-semibold text-foreground">
                            {tier.name}
                          </span>
                          {tier.popular && <Badge variant="default">Recommended</Badge>}
                        </div>

                        <div className="flex items-baseline gap-1">
                          <span className="font-mono text-display-sm font-semibold tracking-tight text-foreground tabular-nums">
                            ${priceUsd}
                          </span>
                          <span className="text-caption text-muted-foreground-2">/mo</span>
                          {interval === "annual" && (
                            <span className="ml-1 font-mono text-micro text-muted-foreground-3 line-through tabular-nums">
                              ${tier.monthlyUsd}
                            </span>
                          )}
                        </div>

                        <ul className="flex flex-col gap-2 border-t-[0.5px] border-border-1 pt-3 text-caption text-muted-foreground-1">
                          <li className="flex items-center justify-between gap-2">
                            <span>Machine minutes</span>
                            <span className="font-mono font-medium text-foreground tabular-nums">
                              {tier.includedMachineMinutes.toLocaleString()}
                            </span>
                          </li>
                          <li className="flex items-center justify-between gap-2">
                            <span>Model credits</span>
                            <span className="font-mono font-medium text-foreground tabular-nums">
                              ${tier.includedModelUsd}
                            </span>
                          </li>
                          <li className="flex items-center justify-between gap-2">
                            <span>Concurrent RAM</span>
                            <span className="font-mono font-medium text-foreground tabular-nums">
                              {tier.concurrentRamLabel}
                            </span>
                          </li>
                          <li className="flex items-center justify-between gap-2">
                            <span>Max machine size</span>
                            <span className="font-mono font-medium text-foreground tabular-nums">
                              {maxSize}
                            </span>
                          </li>
                        </ul>
                      </div>

                      <Button
                        type="button"
                        variant={tier.popular ? "default" : "outline"}
                        className="w-full"
                        disabled={Boolean(submittingPlan)}
                        onClick={() => void handleSelectPlan(tier.id)}
                      >
                        {isBusy ? (
                          <>
                            <DotGridLoader size={12} label={`Starting ${tier.name}`} />
                            <span>Starting {tier.name}…</span>
                          </>
                        ) : (
                          <span>Start {tier.name}</span>
                        )}
                      </Button>
                    </div>
                  );
                })}
              </div>

              <p className="text-center text-micro text-muted-foreground-2">
                Free plan runs locally with your subscriptions and keys; cloud machines require
                a plan or credit balance.
              </p>
            </div>
          )}

          {/* Footer actions */}
          <div className="flex flex-wrap items-center justify-between gap-3 border-t-[0.5px] border-border-1 pt-4">
            <div>
              {step > 1 && (
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  disabled={Boolean(submittingPlan)}
                  onClick={goBack}
                >
                  <ArrowLeft className="size-3.5" />
                  <span>Back</span>
                </Button>
              )}
            </div>

            <div className="flex flex-wrap items-center gap-2">
              {step === 3 && (
                <Button type="button" variant="ghost" size="sm" onClick={goNext}>
                  Skip — use TON 618 credits
                </Button>
              )}

              {step === 4 && (
                <>
                  <Button type="button" variant="ghost" size="sm" onClick={goNext}>
                    Skip for now
                  </Button>
                  {!discovery?.desktopRequired && totalSelectedImport > 0 ? (
                    <Button
                      type="button"
                      variant="default"
                      size="sm"
                      disabled={importSkills.isPending || importMcps.isPending}
                      onClick={() => void handleImportSelected()}
                    >
                      {importSkills.isPending || importMcps.isPending ? (
                        <>
                          <DotGridLoader size={12} label="Importing" />
                          <span>Importing…</span>
                        </>
                      ) : (
                        <>
                          <span>Import selected ({totalSelectedImport})</span>
                          <ArrowRight className="size-3.5" />
                        </>
                      )}
                    </Button>
                  ) : (
                    <Button type="button" variant="default" size="sm" onClick={goNext}>
                      <span>Continue</span>
                      <ArrowRight className="size-3.5" />
                    </Button>
                  )}
                </>
              )}

              {step === 6 && (
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  disabled={Boolean(submittingPlan)}
                  onClick={() => void handleFinishFree()}
                >
                  {submittingPlan === "free" ? (
                    <>
                      <DotGridLoader size={12} label="Finishing" />
                      <span>Finishing…</span>
                    </>
                  ) : (
                    <span>Skip for now (stay on Free)</span>
                  )}
                </Button>
              )}

              {step !== 4 && step !== 6 && (
                <Button
                  type="button"
                  variant="default"
                  size="sm"
                  disabled={!canAdvance}
                  onClick={goNext}
                >
                  <span>Continue</span>
                  <ArrowRight className="size-3.5" />
                </Button>
              )}
            </div>
          </div>
        </div>

        {/* 6-dot progress pill underneath */}
        <div
          aria-label={`Step ${step} of ${TOTAL_STEPS}`}
          className="mt-5 inline-flex items-center gap-3 rounded-full border-[0.5px] border-border-2 bg-card/85 px-3.5 py-1.5 shadow-plate backdrop-blur-sm"
        >
          <div className="flex items-center gap-1.5">
            {Array.from({ length: TOTAL_STEPS }, (_, idx) => {
              const s = idx + 1;
              const isCurrent = s === step;
              const isDone = s < step;
              return (
                <button
                  key={s}
                  type="button"
                  aria-label={`Go to step ${s}`}
                  disabled={s > step && !canAdvance}
                  onClick={() => {
                    if (s <= step || canAdvance) setStep(s);
                  }}
                  className={cn(
                    "h-1.5 cursor-pointer rounded-full transition-all disabled:cursor-default",
                    isCurrent
                      ? "w-5 bg-foreground"
                      : isDone
                        ? "w-1.5 bg-foreground/50 hover:bg-foreground/80"
                        : "w-1.5 bg-border-3",
                  )}
                />
              );
            })}
          </div>
          <span className="font-mono text-micro text-muted-foreground-2 tabular-nums">
            {step} / {TOTAL_STEPS}
          </span>
        </div>
      </main>
    </div>
  );
}

function RadioIndicator({ checked }: { checked: boolean }): React.JSX.Element {
  return (
    <span
      aria-hidden="true"
      className={cn(
        "flex size-4 shrink-0 items-center justify-center rounded-full border transition-colors",
        checked ? "border-foreground bg-foreground" : "border-border-3 bg-transparent",
      )}
    >
      {checked && <span className="size-1.5 rounded-full bg-primary-foreground" />}
    </span>
  );
}
