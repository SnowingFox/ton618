import * as React from "react";
import {
  ArrowLeft,
  ArrowRight,
  Check,
  ChevronDown,
  Download,
  ExternalLink,
  FolderGit2,
  GitPullRequest,
  KeyRound,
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
  useApi,
  useAuthMe,
  canChangeWorkspaceConfig,
  useAuthProviders,
  useBillingAccount,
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
  useDesktopDownloadInfo,
} from "@ton618/core";
import { hasIncludedPlan, paidPlansAvailable as paidPlansAvailableFor } from "../billing/billing-checkout-model";
import {
  Button,
  ClaudeCodeLogo,
  CodexLogo,
  DotGridLoader,
  GitHubLogo,
  IconTile,
  Input,
  Label,
  MagpieLogo,
  OptionCard,
  Pill,
  SegmentedControl,
  SegmentedControlItem,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SelectionIndicator,
  SetupRow,
  SetupState,
  Skeleton,
  Switch,
  buttonVariants,
  cn,
  toast,
} from "@ton618/ui";
import { BillingIntervalToggle } from "../billing/billing-shared";
import { Disclosure, OtherWayRow } from "../common/disclosure";
import { ClaudeWebSignIn, CodexWebSignIn } from "../settings/models/web-sign-in";
import { resolveOnboardingSources } from "./onboarding-sources-model";
import { OnboardingDeviceStep } from "./onboarding-device-step";
import { MagpieOnboardingRow } from "./magpie-onboarding-row";
import { MagpieGuideHost } from "../setup/magpie-guide";
import { openMagpieGuide, useSetupState } from "../setup/use-setup-state";
import {
  BARE_PANEL_CLASS,
  BareRouteBackdrop,
  BareRouteTopBar,
  StepHeader,
} from "./bare-route-chrome";

/**
 * Steps (TON-196 added Device after Profile). Named so a renumbering never misses one; the
 * devtool's step buttons and `?step=` deep links use these numbers.
 */
export const ONBOARDING_STEPS = {
  workspace: 1,
  profile: 2,
  device: 3,
  models: 4,
  skills: 5,
  github: 6,
  plan: 7,
} as const;
const S = ONBOARDING_STEPS;
const TOTAL_STEPS = 7;
const DRAFT_STORAGE_KEY = "ton618.onboardingDraft";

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
  // This server's download page (TON-190): its own hosted build or its GitHub release.
  const desktopDownloadUrl = useDesktopDownloadInfo().data?.pageUrl;
  const api = useApi();
  const platform = usePlatform();
  const { queryClient } = useCore();
  const location = useLocation();
  const navigate = useNavigate();

  const authMe = useAuthMe();
  const providers = useAuthProviders({ retry: false });
  const billingPlans = useBillingPlans({ retry: false });
  const billing = useBillingAccount({ retry: false });
  const included = hasIncludedPlan(billing.data);
  const official = billing.data?.officialRoutes !== false;
  const logout = useLogout();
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

  // Step 4 (Models): local subscriptions probe & inline BYOK state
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
  const [discoveryAttempted, setDiscoveryAttempted] = React.useState(false);
  const [selectedSkills, setSelectedSkills] = React.useState<Record<string, boolean>>({});
  const [selectedMcps, setSelectedMcps] = React.useState<Record<string, boolean>>({});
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

  // Step 3: a device connected or was added here (Skip becomes Continue).
  const [deviceAdded, setDeviceAdded] = React.useState(false);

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
    if (step === S.skills && !discoveryAttempted) {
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
  }, [step, canAdvance, goNext]);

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
    if (!paidPlansAvailable) return;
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

  // Models step on the web: Codex and Claude sign in on the web (Magpie and CLI logins need the
  // desktop app, under "Other ways").
  const subscriptionRows = React.useMemo(
    () => [
      {
        id: "claude" as const,
        name: "Claude Code",
        subtitle: "Claude Pro / Max subscription",
        logo: <ClaudeCodeLogo mono className="size-4 text-foreground" />,
      },
      {
        id: "codex" as const,
        name: "Codex",
        subtitle: "ChatGPT Plus / Pro subscription",
        logo: <CodexLogo className="size-4 text-foreground" />,
      },
    ],
    [],
  );

  // Magpie (TON-196): found when the relay already sees it on one of this person's devices, or
  // the desktop probe finds it running on this computer once this computer is added.
  const magpieSetup = useSetupState({ enabled: step === S.models });
  const magpieFound =
    magpieSetup.magpieFound || (Boolean(probeState.result?.magpie.reachable) && probeState.relayOnline);

  const desktopSources = React.useMemo(
    () =>
      resolveOnboardingSources(probeState.result, {
        computerAdded: probeState.relayOnline,
        connected: connectedSources,
        connecting: connectingSources,
      }),
    [probeState.result, probeState.relayOnline, connectedSources, connectingSources],
  );

  // Skills step: candidates grouped by source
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
  const githubIntegration = useGitHubIntegration({ enabled: step === S.github, retry: false });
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

  const stepName = STEP_NAMES[step - 1] ?? "";

  return (
    <div className="relative flex min-h-dvh w-full flex-col overflow-x-hidden bg-bg text-foreground">
      {/* Quiet monochrome Bayer dither backdrop; the centre stays clear so the panel leads */}
      <BareRouteBackdrop />

      {/* Top bar */}
      <BareRouteTopBar onSignOut={handleSignOut} signingOut={logout.isPending} />
      {/* The Magpie guide sheet (the shell isn't mounted on this bare route). */}
      <MagpieGuideHost />

      {/* Main centered wizard panel */}
      <main className="relative z-10 flex flex-1 flex-col items-center justify-center px-3 pt-2 pb-8 sm:px-4 sm:py-10">
        <div
          className={cn(
            BARE_PANEL_CLASS,
            "transition-[max-width] duration-200",
            step === S.plan ? "max-w-[880px]" : "max-w-[560px]",
          )}
        >
          {/* Step progress: integrated into the panel header */}
          <div className="flex items-center justify-between gap-4 px-5 pt-5 sm:px-7 sm:pt-6">
            <span className="min-w-0 truncate text-micro font-medium text-muted-foreground-2 tabular-nums">
              Step {step} of {TOTAL_STEPS}
              <span className="px-1.5 text-muted-foreground-3">·</span>
              <span className="text-muted-foreground-1">{stepName}</span>
            </span>
            <div
              role="group"
              aria-label={`Step ${step} of ${TOTAL_STEPS}`}
              className="flex shrink-0 items-center gap-1"
            >
              {Array.from({ length: TOTAL_STEPS }, (_, idx) => {
                const s = idx + 1;
                const isCurrent = s === step;
                const isDone = s < step;
                return (
                  <Button variant="ghost"
                    key={s}
                    type="button"
                    aria-label={`Go to step ${s}`}
                    aria-current={isCurrent ? "step" : undefined}
                    disabled={s > step && !canAdvance}
                    onClick={() => {
                      if (s <= step || canAdvance) setStep(s);
                    }}
                    className="group/seg flex h-4 cursor-pointer items-center outline-none disabled:cursor-default"
                  >
                    <span
                      className={cn(
                        "h-1 rounded-full transition-[width,background-color] duration-200",
                        isCurrent
                          ? "w-6 bg-foreground"
                          : isDone
                            ? "w-3.5 bg-foreground/40 group-hover/seg:bg-foreground/70"
                            : "w-3.5 bg-border-2",
                        "group-focus-visible/seg:ring-2 group-focus-visible/seg:ring-ring/30",
                      )}
                    />
                  </Button>
                );
              })}
            </div>
          </div>

          <div className="flex flex-col gap-6 px-5 pt-4 pb-6 sm:px-7 sm:pb-7">
            {/* STEP 1: Workspace */}
            {step === 1 && (
              <div className="flex flex-col gap-5">
                <StepHeader
                  title="Who is this workspace for?"
                  description="You can invite people later either way."
                />

                <div
                  role="radiogroup"
                  aria-label="Workspace kind"
                  className="grid grid-cols-1 gap-3 sm:grid-cols-2"
                >
                  {(
                    [
                      {
                        id: "personal" as const,
                        label: "Just me",
                        desc: "Your repos, your plan",
                        Icon: User,
                      },
                      {
                        id: "team" as const,
                        label: "My team",
                        desc: "Shared threads, Cloud and reviews",
                        Icon: Users,
                      },
                    ] as const
                  ).map((opt) => {
                    const active = workspaceKind === opt.id;
                    return (
                      <OptionCard
                        key={opt.id}
                        selected={active}
                        onClick={() => setWorkspaceKind(opt.id)}
                        className="flex flex-col gap-4 p-4"
                      >
                        <div className="flex items-start justify-between">
                          <IconTile>
                            <opt.Icon />
                          </IconTile>
                          <SelectionIndicator checked={active} />
                        </div>
                        <div className="flex flex-col gap-0.5">
                          <span className="text-label font-medium text-foreground">
                            {opt.label}
                          </span>
                          <span className="text-caption text-muted-foreground-2">
                            {opt.desc}
                          </span>
                        </div>
                      </OptionCard>
                    );
                  })}
                </div>

                {workspaceKind === "team" && (
                  <div className="flex flex-col gap-4 border-t-[0.5px] border-border-1 pt-5">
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

                    <div className="flex flex-col gap-1.5">
                      <span className="text-caption text-muted-foreground-1">
                        Default thread visibility
                      </span>
                      <div
                        role="radiogroup"
                        aria-label="Default thread visibility"
                        className="grid grid-cols-1 gap-2 sm:grid-cols-2"
                      >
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
                            <OptionCard
                              key={opt.id}
                              selected={active}
                              onClick={() => setDefaultThreadVisibility(opt.id)}
                              className="flex items-center justify-between gap-3 px-3 py-2.5"
                            >
                              <div className="flex min-w-0 flex-col gap-0.5">
                                <span className="text-caption font-medium text-foreground">
                                  {opt.label}
                                </span>
                                <span className="text-micro text-muted-foreground-2">
                                  {opt.desc}
                                </span>
                              </div>
                              <SelectionIndicator checked={active} />
                            </OptionCard>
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
                <StepHeader
                  title="What should we call you?"
                  description="Used on shared threads, commits, and workspace invitations."
                />

                <div className="flex items-center gap-3.5 rounded-[var(--radius-card)] bg-section px-4 py-3.5">
                  {authMe.data?.avatarUrl ? (
                    <img
                      src={authMe.data.avatarUrl}
                      alt=""
                      className="size-11 shrink-0 rounded-full object-cover ring-[0.5px] ring-border-2"
                    />
                  ) : (
                    <div className="flex size-11 shrink-0 items-center justify-center rounded-full bg-card text-label font-semibold text-foreground shadow-plate ring-[0.5px] ring-border-2">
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

                <div className="flex flex-col gap-4">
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

            {/* STEP 3: Set up a device (TON-196), optional */}
            {step === S.device && (
              <div className="flex flex-col gap-5">
                <StepHeader
                  title="Set up a device"
                  description="Run threads on your own computer or server, with the tools and logins already there. Optional: Cloud works without one."
                />
                <OnboardingDeviceStep onAdded={() => setDeviceAdded(true)} />
              </div>
            )}

            {/* STEP 4: Model subscriptions */}
            {step === S.models && (
              <div className="flex flex-col gap-5">
                <StepHeader
                  title="Bring a model subscription"
                  description="Use plans you already pay for. Magpie relays them from your device; nothing is billed by us."
                  action={
                    platform.isDesktop && platform.probeLocalAuth ? (
                      <Button
                        type="button"
                        variant="ghost"
                        size="xs"
                        disabled={probeState.loading}
                        onClick={() => void runLocalAuthProbe()}
                        className="text-muted-foreground-1"
                      >
                        <RefreshCw className="size-3.5" />
                        <span>Rescan</span>
                      </Button>
                    ) : undefined
                  }
                />

                {/* Subscription & local relay list. Magpie leads (owner, TON-196): one local relay for
                    every plan; Claude Code and Codex follow, unchanged. */}
                <div className={GROUP_CLASS}>
                  <MagpieOnboardingRow
                    found={magpieFound}
                    onSetUp={() => openMagpieGuide()}
                  />
                  {probeState.loading
                    ? [0, 1].map((idx) => (
                        <div
                          key={idx}
                          aria-hidden="true"
                          className="flex items-center justify-between gap-3 px-4 py-3"
                        >
                          <div className="flex items-center gap-3">
                            <Skeleton className="size-8 rounded-md" />
                            <div className="flex flex-col gap-0.5">
                              <div className="flex h-[18px] items-center">
                                <Skeleton className="h-3.5 w-28 rounded-[3px]" />
                              </div>
                              <div className="flex h-4 items-center">
                                <Skeleton className="h-3 w-44 rounded-[3px]" />
                              </div>
                            </div>
                          </div>
                          <Skeleton className="h-5 w-20 rounded-full" />
                        </div>
                      ))
                    : platform.isDesktop
                      ? desktopSources.filter((row) => row.id !== "magpie").map((row) => (
                          <SetupRow
                            key={row.id}
                            icon={
                              row.id === "magpie" ? (
                                <MagpieLogo className="size-4 text-foreground" />
                              ) : row.id === "claude" ? (
                                <ClaudeCodeLogo mono className="size-4 text-foreground" />
                              ) : (
                                <CodexLogo className="size-4 text-foreground" />
                              )
                            }
                            title={row.name}
                            state={row.state}
                            stateLabel={row.label}
                            stateDetail={row.detail}
                            action={
                              row.action === "connect" ? (
                                <Button variant="outline"
                                  type="button"
                                  size="xs"
                                  onClick={() =>
                                    void handleConnectSource(row.id as "claude" | "codex", row.name)
                                  }
                                >
                                  Connect
                                </Button>
                              ) : row.action === "add_computer" ? (
                                <Button
                                  type="button"
                                  variant="outline"
                                  size="xs"
                                  disabled={probeState.enrollingRelay || !platform.desktopAuth}
                                  onClick={() => void handleEnrollRelay()}
                                >
                                  {probeState.enrollingRelay ? (
                                    <DotGridLoader size={10} label="Adding" />
                                  ) : null}
                                  <span>{platform.os === "macos" ? "Add this Mac" : "Add this computer"}</span>
                                </Button>
                              ) : null
                            }
                          />
                        ))
                      : subscriptionRows.map((row) => (
                          <div key={row.id} className="flex flex-col">
                            <div className="flex items-center justify-between gap-3 px-4 py-3">
                              <div className="flex min-w-0 items-center gap-3">
                                <IconTile>{row.logo}</IconTile>
                                <div className="flex min-w-0 flex-col gap-0.5">
                                  <span className="truncate text-label font-medium text-foreground">
                                    {row.name}
                                  </span>
                                  <span className="line-clamp-2 text-caption text-muted-foreground-2 sm:line-clamp-1">
                                    {row.subtitle}
                                  </span>
                                </div>
                              </div>
                            </div>
                            <div className="px-4 pb-3.5 pl-[60px]">
                              {row.id === "codex" ? <CodexWebSignIn /> : <ClaudeWebSignIn />}
                            </div>
                          </div>
                        ))}
                </div>

                {!platform.isDesktop && (
                  <Disclosure label="Other ways">
                    <div className="flex flex-col divide-y divide-border-1">
                      <OtherWayRow
                        title="Use CLI logins from your computer"
                        detail={
                          <>
                            Sign in with <code className="font-mono">claude login</code> or{" "}
                            <code className="font-mono">codex login</code>, then connect TON 618
                            Desktop to relay them. They stay on your machine.
                          </>
                        }
                        action={
                          <a
                            href={desktopDownloadUrl}
                            target="_blank"
                            rel="noreferrer"
                            className={buttonVariants({ variant: "outline", size: "xs" })}
                          >
                            <Download className="size-3" />
                            <span>Get Desktop</span>
                          </a>
                        }
                      />

                    </div>
                  </Disclosure>
                )}

                {/* Inline quick-expand BYOK */}
                <div className={GROUP_CLASS}>
                  <Button variant="ghost"
                    type="button"
                    aria-expanded={byokOpen}
                    onClick={() => setByokOpen((v) => !v)}
                    className="flex w-full cursor-pointer items-center justify-between gap-3 px-4 py-3 text-left transition-colors outline-none hover:bg-secondary/35 focus-visible:bg-secondary/35"
                  >
                    <div className="flex min-w-0 items-center gap-3">
                      <IconTile>
                        <KeyRound />
                      </IconTile>
                      <div className="flex min-w-0 flex-col gap-0.5">
                        <span className="text-label font-medium text-foreground">
                          Add an API key (BYOK)
                        </span>
                        <span className="line-clamp-2 text-caption text-muted-foreground-2 sm:truncate">
                          {savedByokLabels.length > 0
                            ? `Added: ${savedByokLabels.join(", ")}`
                            : "Anthropic, OpenAI, OpenRouter, Gemini or DeepSeek"}
                        </span>
                      </div>
                    </div>
                    <ChevronDown
                      className={cn(
                        "size-4 shrink-0 text-muted-foreground-2 transition-transform duration-200",
                        byokOpen && "rotate-180",
                      )}
                    />
                  </Button>

                  {byokOpen && (
                    <form
                      onSubmit={handleSaveByok}
                      className="flex flex-col gap-3 bg-section px-4 py-3.5"
                    >
                      <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                        <div className="flex flex-col gap-1.5">
                          <Label htmlFor="ob-byok-provider" className="text-caption text-muted-foreground-1">
                            Provider
                          </Label>
                          <Select
                            value={byokPresetId}
                            onValueChange={(v) => {
                              if (v) setByokPresetId(v);
                            }}
                          >
                            <SelectTrigger id="ob-byok-provider" className="w-full">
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

                        <div className="flex flex-col gap-1.5">
                          <Label htmlFor="ob-byok-scope" className="text-caption text-muted-foreground-1">
                            Scope
                          </Label>
                          <Select
                            value={byokScope}
                            onValueChange={(v) => {
                              if (v === "personal" || v === "workspace") setByokScope(v);
                            }}
                          >
                            <SelectTrigger id="ob-byok-scope" className="w-full">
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

                      <div className="flex flex-col gap-1.5">
                        <Label htmlFor="ob-byok-key" className="text-caption text-muted-foreground-1">
                          API key
                        </Label>
                        <div className="flex gap-2">
                          <Input
                            id="ob-byok-key"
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
                            variant="outline"
                            disabled={createProvider.isPending || !byokApiKey.trim()}
                          >
                            {createProvider.isPending ? "Saving…" : "Save key"}
                          </Button>
                        </div>
                      </div>
                    </form>
                  )}
                </div>
              </div>
            )}

            {/* STEP 5: Local Skills & MCP Import */}
            {step === S.skills && (
              <div className="flex flex-col gap-5">
                <StepHeader
                  title="Import your local Skills & MCP"
                  description={
                    <>
                      Bring skills and MCP servers from{" "}
                      <code className="font-mono text-foreground">~/.claude</code>,{" "}
                      <code className="font-mono text-foreground">~/.codex</code>, and{" "}
                      <code className="font-mono text-foreground">~/.agents</code>.
                    </>
                  }
                  action={
                    !discovery?.desktopRequired ? (
                      <Button
                        type="button"
                        variant="ghost"
                        size="xs"
                        disabled={discoverLocal.isPending}
                        onClick={runLocalDiscovery}
                        className="text-muted-foreground-1"
                      >
                        <RefreshCw className="size-3.5" />
                        <span>Rescan</span>
                      </Button>
                    ) : undefined
                  }
                />

                {discoverLocal.isPending ? (
                  <div className={cn(GROUP_CLASS, "divide-y-0")}>
                    <div className="flex items-center gap-2 bg-section px-4 py-2.5 text-caption text-muted-foreground-1">
                      <DotGridLoader size={12} label="Scanning local directories" />
                      <span className="ton-shimmer">
                        Scanning ~/.claude, ~/.codex, and ~/.agents…
                      </span>
                    </div>
                    <div className="flex flex-col gap-2 p-4" aria-hidden="true">
                      <Skeleton className="h-10 w-full rounded-md" />
                      <Skeleton className="h-10 w-full rounded-md" />
                      <Skeleton className="h-10 w-full rounded-md" />
                    </div>
                  </div>
                ) : discovery?.desktopRequired ? (
                  <div className="flex flex-col gap-3 rounded-[var(--radius-card)] bg-section p-4">
                    <div className="flex items-center justify-between gap-3">
                      <div className="flex min-w-0 items-center gap-3">
                        <IconTile className="bg-card shadow-plate ring-[0.5px] ring-border-2">
                          <Sparkles />
                        </IconTile>
                        <span className="text-label font-medium text-foreground">
                          Optional: import local skills from the desktop app
                        </span>
                      </div>
                    </div>
                    <p className="text-caption leading-relaxed text-muted-foreground-2">
                      Import your{" "}
                      <code className="font-mono text-foreground">~/.claude</code>,{" "}
                      <code className="font-mono text-foreground">~/.codex</code>, and{" "}
                      <code className="font-mono text-foreground">~/.agents</code> skills and
                      MCP servers anytime from TON 618 Desktop or{" "}
                      <span className="font-medium text-foreground">
                        Settings → Instructions &amp; MCP
                      </span>
                      .
                    </p>
                  </div>
                ) : groupedImportSources.length === 0 ? (
                  <div className="flex flex-col items-center gap-2 rounded-[var(--radius-card)] bg-section px-4 py-8 text-center">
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
                  <div className="flex flex-col gap-3">
                    {/* Scope selector */}
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="text-caption text-muted-foreground-1">Import scope</span>
                      <SegmentedControl aria-label="Import scope">
                        {(
                          [
                            { id: "workspace" as const, label: "Share with workspace" },
                            { id: "personal" as const, label: "Personal only" },
                          ] as const
                        ).map((opt) => (
                          <SegmentedControlItem
                            key={opt.id}
                            active={importScope === opt.id}
                            disabled={opt.id === "workspace" && !canShareImport}
                            onClick={() => setImportScope(opt.id)}
                          >
                            {opt.label}
                          </SegmentedControlItem>
                        ))}
                      </SegmentedControl>
                    </div>

                    {/* Selectable grouped checklist */}
                    <div className={cn(GROUP_CLASS, "max-h-[280px] overflow-y-auto")}>
                      {groupedImportSources.map((group) => (
                        <div key={group.source} className="flex flex-col">
                          <div className="sticky top-0 z-[1] bg-card">
                            <div className="flex items-center justify-between bg-section px-4 py-1.5 text-micro font-medium text-muted-foreground-2">
                              <span>{sourceDisplayName(group.source)}</span>
                              <span className="tabular-nums">
                                {group.skills.length + group.mcps.length}
                              </span>
                            </div>
                          </div>
                          <div className="divide-y-[0.5px] divide-border-1">
                            {group.skills.map((sk) => {
                              const key = `${sk.source}:${sk.name}`;
                              const checked = Boolean(selectedSkills[key]);
                              return (
                                <label
                                  key={`sk-${key}`}
                                  className="flex cursor-pointer items-start gap-3 px-4 py-2.5 transition-colors hover:bg-secondary/35"
                                >
                                  <Input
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
                                    <div className="flex min-w-0 items-center gap-2">
                                      <span className="truncate text-caption font-medium text-foreground">
                                        {sk.name}
                                      </span>
                                      <Pill tone="outline" size="sm" className="font-mono">
                                        SKILL
                                      </Pill>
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
                                  className="flex cursor-pointer items-start gap-3 px-4 py-2.5 transition-colors hover:bg-secondary/35"
                                >
                                  <Input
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
                                    <div className="flex min-w-0 items-center gap-2">
                                      <Plug className="size-3 shrink-0 text-muted-foreground-2" />
                                      <span className="truncate text-caption font-medium text-foreground">
                                        {srv.name}
                                      </span>
                                      <Pill tone="neutral" size="sm" className="font-mono">
                                        MCP · {srv.transport || "stdio"}
                                      </Pill>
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
                      Imported skills and MCP servers sync to every Cloud sandbox.
                    </p>

                    {importDone && (
                      <div className="flex items-center gap-2 rounded-[var(--radius-card)] bg-section px-3 py-2 text-caption text-foreground">
                        <Check className="size-3.5 shrink-0 text-muted-foreground-1" />
                        <span>
                          Imported {importDone.skills} skills and {importDone.mcps} MCP servers.
                        </span>
                      </div>
                    )}
                  </div>
                )}
              </div>
            )}

            {/* STEP 6: Connect GitHub & essentials */}
            {step === S.github && (
              <div className="flex flex-col gap-5">
                <StepHeader
                  title="Connect GitHub & essentials"
                  description="Give cloud agents scoped repository access and tune your workspace defaults."
                />

                {/* GitHub card */}
                <div className={GROUP_CLASS}>
                  <div className="flex items-center justify-between gap-3 px-4 py-3">
                    <div className="flex min-w-0 items-center gap-3">
                      <IconTile>
                        <GitHubLogo />
                      </IconTile>
                      <div className="flex min-w-0 flex-col gap-0.5">
                        <span className="text-label font-medium text-foreground">GitHub</span>
                        <span className="truncate text-caption text-muted-foreground-2">
                          Repository access for cloud agents
                        </span>
                      </div>
                    </div>
                    {githubConnected ? (
                      <Pill tone="success">
                        <Check />
                        <span>Connected · @{githubLogin}</span>
                      </Pill>
                    ) : githubAvailable ? (
                      <a
                        href={githubConnectHref}
                        onClick={startGitHubConnect}
                        aria-busy={connectGitHub.isPending || undefined}
                        target={isGithubExternalInstall ? "_blank" : undefined}
                        rel={isGithubExternalInstall ? "noreferrer" : undefined}
                        className={buttonVariants({ variant: "outline", size: "sm" })}
                      >
                        <GitHubLogo className="size-3.5" />
                        <span>Connect GitHub</span>
                        {isGithubExternalInstall && <ExternalLink className="size-3" />}
                      </a>
                    ) : (
                      <Pill tone="neutral">Not configured</Pill>
                    )}
                  </div>

                  <ul className="flex flex-col gap-2 bg-section px-4 py-3">
                    <li className="flex items-center gap-2.5 text-caption text-muted-foreground-1">
                      <FolderGit2 className="size-3.5 shrink-0 text-muted-foreground-2" />
                      <span>Only the repositories you pick</span>
                    </li>
                    <li className="flex items-center gap-2.5 text-caption text-muted-foreground-1">
                      <GitPullRequest className="size-3.5 shrink-0 text-muted-foreground-2" />
                      <span>Changes arrive as pull requests</span>
                    </li>
                    <li className="flex items-center gap-2.5 text-caption text-muted-foreground-1">
                      <ShieldCheck className="size-3.5 shrink-0 text-muted-foreground-2" />
                      <span>No token on the machine</span>
                    </li>
                  </ul>
                </div>

                {/* Recommended controls */}
                <div className={GROUP_CLASS}>
                  {/* Theme */}
                  <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-4 py-3">
                    <div className="flex min-w-0 flex-col gap-0.5">
                      <span className="text-label font-medium text-foreground">Theme</span>
                      <span className="text-caption text-muted-foreground-2">
                        Applied live to this workspace
                      </span>
                    </div>
                    <SegmentedControl aria-label="Theme">
                      {(
                        [
                          { id: "light" as ThemeMode, label: "Light", icon: Sun },
                          { id: "dark" as ThemeMode, label: "Dark", icon: Moon },
                          { id: "system" as ThemeMode, label: "System", icon: Monitor },
                        ] as const
                      ).map((opt) => {
                        const Icon = opt.icon;
                        return (
                          <SegmentedControlItem
                            key={opt.id}
                            active={themeMode === opt.id}
                            onClick={() => setThemeMode(opt.id)}
                            className="px-2"
                          >
                            <Icon className="size-3" />
                            <span>{opt.label}</span>
                          </SegmentedControlItem>
                        );
                      })}
                    </SegmentedControl>
                  </div>

                  {/* Surface grain */}
                  <div className="flex items-center justify-between gap-4 px-4 py-3">
                    <div className="flex min-w-0 flex-col gap-0.5">
                      <span className="text-label font-medium text-foreground">
                        Paper grain
                      </span>
                      <span className="text-caption text-muted-foreground-2">
                        A subtle film texture over the workspace
                      </span>
                    </div>
                    <Switch
                      size="sm"
                      checked={bgEffect === "grain"}
                      onCheckedChange={(checked) =>
                        setBgEffect(checked ? "grain" : "none")
                      }
                    />
                  </div>

                  {/* Invite teammates (team workspaces) */}
                  {workspaceKind === "team" && (
                    <div className="flex flex-col gap-2.5 px-4 py-3">
                      <div className="flex flex-col gap-0.5">
                        <span className="text-label font-medium text-foreground">
                          Invite teammates
                        </span>
                        <span className="text-caption text-muted-foreground-2">
                          Press Enter or comma to add emails. Invites go out when setup finishes.
                        </span>
                      </div>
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
                      {inviteEmails.length > 0 && (
                        <div className="flex flex-wrap gap-1.5">
                          {inviteEmails.map((em) => (
                            <Pill key={em} tone="neutral" className="pr-1 text-foreground">
                              <span>{em}</span>
                              <Button variant="ghost"
                                type="button"
                                aria-label={`Remove ${em}`}
                                onClick={() =>
                                  setInviteEmails((prev) => prev.filter((x) => x !== em))
                                }
                                className="flex size-3.5 cursor-pointer items-center justify-center rounded-full text-muted-foreground-2 transition-colors hover:bg-secondary-hover hover:text-foreground"
                              >
                                <X className="size-2.5" />
                              </Button>
                            </Pill>
                          ))}
                        </div>
                      )}
                    </div>
                  )}

                  {/* Desktop app status (on the web it is optional: under Other ways below) */}
                  {platform.isDesktop && (
                    <div className="flex items-center justify-between gap-4 px-4 py-3">
                      <div className="flex min-w-0 flex-col gap-0.5">
                        <span className="text-label font-medium text-foreground">
                          {platform.os === "macos" ? "This Mac" : "This computer"}
                        </span>
                        <SetupState
                          size="micro"
                          state={probeState.relayOnline ? "connected" : "found"}
                          label={probeState.relayOnline ? "Added" : "Not added yet"}
                          detail={probeState.relayOnline ? "threads can run here" : undefined}
                        />
                      </div>
                    </div>
                  )}
                </div>

                {!platform.isDesktop && (
                  <Disclosure label="Other ways">
                    <OtherWayRow
                      title="Desktop app"
                      detail="Optional: run threads on your own computer and relay your Magpie."
                      action={
                        <a
                          href={desktopDownloadUrl}
                          target="_blank"
                          rel="noreferrer"
                          className={buttonVariants({ variant: "outline", size: "xs" })}
                        >
                          <Download className="size-3" />
                          <span>Download</span>
                        </a>
                      }
                    />
                  </Disclosure>
                )}
              </div>
            )}

            {/* STEP 7: Pick a plan */}
            {step === S.plan && billing.isLoading && (
              <div className="flex flex-col gap-5" aria-hidden="true">
                <div className="flex flex-col gap-2">
                  <Skeleton className="h-5 w-36 rounded-[3px]" />
                  <Skeleton className="h-4 w-72 rounded-[3px]" />
                </div>
                <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
                  {[0, 1, 2].map((i) => (
                    <Skeleton key={i} className="h-[248px] w-full rounded-[var(--radius-card)]" />
                  ))}
                </div>
              </div>
            )}
            {step === S.plan && !billing.isLoading && included && (
              <StepHeader
                title={`${billing.data?.plan.name ?? "Plan"} included`}
                description="Your workspace plan is included on this server."
              />
            )}
            {step === S.plan && !billing.isLoading && !included && (
              <div className="flex flex-col gap-5">
                <StepHeader
                  title="Pick a plan"
                  description={official ? "Machine minutes and model credits. Change or cancel anytime." : "Machine minutes. Change or cancel anytime."}
                  action={<BillingIntervalToggle value={interval} onChange={setInterval} />}
                />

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
                          "relative flex min-w-0 flex-col justify-between gap-5 rounded-[var(--radius-card)] border-[0.5px] p-4 transition-[border-color,box-shadow]",
                          tier.popular
                            ? "border-ring/40 bg-card"
                            : "border-border-2",
                        )}
                      >
                        <div className="flex flex-col gap-4">
                          <div className="flex h-5 items-center justify-between gap-2">
                            <span className="text-label font-semibold text-foreground">
                              {tier.name}
                            </span>
                            {tier.popular && (
                              <Pill tone="neutral">Recommended</Pill>
                            )}
                          </div>

                          <div className="flex items-baseline gap-1 tabular-nums">
                            <span className="text-display-sm font-semibold tracking-[-0.03em] text-foreground">
                              ${priceUsd}
                            </span>
                            <span className="text-caption text-muted-foreground-2">/ mo</span>
                            {interval === "annual" && (
                              <span className="ml-auto text-caption text-muted-foreground-3 line-through">
                                ${tier.monthlyUsd}
                              </span>
                            )}
                          </div>

                          <dl className="flex flex-col gap-2 border-t-[0.5px] border-border-1 pt-3.5 text-caption">
                            <PlanSpecRow
                              label="Machine minutes"
                              value={`${formatCompactCount(tier.includedMachineMinutes)} / mo`}
                            />
                            {official && <PlanSpecRow label="Model credits" value={`$${tier.includedModelUsd}`} />}
                            <PlanSpecRow label="Concurrent RAM" value={tier.concurrentRamLabel} />
                            <PlanSpecRow label="Max machine size" value={maxSize} />
                          </dl>
                        </div>

                        <Button
                          type="button"
                          variant={tier.popular && paidPlansAvailable ? "default" : "outline"}
                          className="w-full"
                          disabled={Boolean(submittingPlan) || !paidPlansAvailable}
                          onClick={() => void handleSelectPlan(tier.id)}
                        >
                          {!paidPlansAvailable ? (
                            <span>Not available yet</span>
                          ) : isBusy ? (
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

                <p className="text-center text-caption text-muted-foreground-2">
                  {paidPlansAvailable
                    ? "Cloud runs on a plan or a credit balance. The Free plan keeps your subscriptions and keys on devices you connect."
                    : "Payments aren’t set up on this server yet, so paid plans aren’t available. Continue on Free with your own subscriptions and keys."}
                </p>
              </div>
            )}
          </div>

          {/* Footer actions */}
          <div className="flex items-center justify-between gap-2 border-t-[0.5px] border-border-1 px-5 py-3.5 sm:px-7">
            <div>
              {step > 1 && (
                <Button
                  type="button"
                  variant="ghost"
                  disabled={Boolean(submittingPlan)}
                  onClick={goBack}
                  className="-ml-2.5 text-muted-foreground-1 hover:text-foreground"
                >
                  <ArrowLeft className="size-3.5" />
                  <span className="max-sm:sr-only">Back</span>
                </Button>
              )}
            </div>

            <div className="ml-auto flex min-w-0 items-center justify-end gap-1.5">
              {step === S.device && !deviceAdded && (
                <Button
                  type="button"
                  variant="ghost"
                  onClick={goNext}
                  className="text-muted-foreground-1 hover:text-foreground"
                >
                  Skip for now
                </Button>
              )}
              {step === S.device && deviceAdded && (
                <Button type="button" variant="outline" onClick={goNext}>
                  <span>Continue</span>
                  <ArrowRight className="size-3.5" />
                </Button>
              )}

              {step === S.models && (
                <Button
                  type="button"
                  variant="ghost"
                  onClick={goNext}
                  className="text-muted-foreground-1 hover:text-foreground"
                >
                  <span>
                    Skip{official && <span className="max-sm:hidden">, use TON 618 credits</span>}
                  </span>
                </Button>
              )}

              {step === S.skills && (
                <>
                  <Button
                    type="button"
                    variant="ghost"
                    onClick={goNext}
                    className="text-muted-foreground-1 hover:text-foreground"
                  >
                    Skip for now
                  </Button>
                  {!discovery?.desktopRequired && totalSelectedImport > 0 ? (
                    <Button
                      type="button"
                      variant="plate"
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
                    <Button type="button" variant="outline" onClick={goNext}>
                      <span>Continue</span>
                      <ArrowRight className="size-3.5" />
                    </Button>
                  )}
                </>
              )}

              {step === S.plan && (
                <Button
                  type="button"
                  variant="ghost"
                  disabled={Boolean(submittingPlan) || billing.isLoading}
                  onClick={() => void handleFinishFree()}
                  className="-mr-2.5 text-muted-foreground-1 hover:text-foreground"
                >
                  {submittingPlan === "free" ? (
                    <>
                      <DotGridLoader size={12} label="Finishing" />
                      <span>Finishing…</span>
                    </>
                  ) : included ? (
                    <span>Finish setup</span>
                  ) : (
                    <span>
                      Skip for now<span className="max-sm:hidden">, stay on Free</span>
                    </span>
                  )}
                </Button>
              )}

              {step !== S.skills && step !== S.plan && step !== S.device && (
                <Button
                  type="button"
                  variant="outline"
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
      </main>
    </div>
  );
}

const STEP_NAMES = [
  "Workspace",
  "Profile",
  "Device",
  "Models",
  "Skills & MCP",
  "GitHub & essentials",
  "Plan",
] as const;

/** Level-2 group inside the wizard panel: hairline outline, divided rows, inherits the panel surface. */
const GROUP_CLASS =
  "flex flex-col divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-border-2";

/** 30000 → "30k", 150000 → "150k", 1500 → "1.5k". */
function formatCompactCount(n: number): string {
  if (n >= 1_000_000) return `${Number((n / 1_000_000).toFixed(1))}M`;
  if (n >= 1_000) return `${Number((n / 1_000).toFixed(1))}k`;
  return String(n);
}

function PlanSpecRow({ label, value }: { label: string; value: string }): React.JSX.Element {
  return (
    <div className="flex items-baseline justify-between gap-3">
      <dt className="min-w-0 truncate text-muted-foreground-2">{label}</dt>
      <dd className="shrink-0 font-medium text-foreground tabular-nums">{value}</dd>
    </div>
  );
}
