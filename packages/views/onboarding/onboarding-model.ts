import {
  registerClientStateResetListener,
  type LocalAuthProbeResult,
  type LocalDiscoveryResult,
  type LocalMCPCandidate,
  type LocalSkillCandidate,
  type ProviderKind,
  type ProviderWireApi,
} from "@ton618/core";
import type { OnboardingReader } from "./onboarding-reader";

/**
 * The wizard's own steps (TON-196 added Device after Profile) and their numbers in `?step=`: the devtool and older links
 * use them. A number keeps its step when another package adds one in between (onboardingSteps), so it isn't the n of
 * "Step n of N".
 */
export const ONBOARDING_STEPS = {
  workspace: 1,
  profile: 2,
  device: 3,
  models: 4,
  github: 5,
  plan: 6,
} as const;

export type OnboardingStepId = keyof typeof ONBOARDING_STEPS;

/** How many steps the wizard has by itself. */
export const TOTAL_STEPS = 6;

export const STEP_NAMES = [
  "Workspace",
  "Profile",
  "Device",
  "Models",
  "Essentials",
  "Plan",
] as const;

/** Level-2 group inside the wizard panel: hairline outline, divided rows, inherits the panel surface. */
export const ONBOARDING_GROUP_CLASS =
  "flex flex-col divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-border-2";

const DRAFT_STORAGE_KEY = "ton618.onboardingDraft";

export interface OnboardingDraft {
  workspaceKind: "personal" | "team";
  workspaceName: string;
  defaultThreadVisibility: "workspace" | "private";
  displayName: string;
  inviteEmails: string[];
}

export interface LocalAuthProbeState {
  loading: boolean;
  result: LocalAuthProbeResult | null;
  relayOnline: boolean;
  enrollingRelay: boolean;
}

export interface ByokPresetOption {
  id: string;
  label: string;
  kind: ProviderKind;
  baseUrl: string;
  wireApi: ProviderWireApi;
  placeholder: string;
}

export const BYOK_OPTIONS: readonly ByokPresetOption[] = [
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

export interface PlanTierSpec {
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

export const PLAN_TIERS: readonly PlanTierSpec[] = [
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

export interface GroupedImportSource {
  source: string;
  skills: LocalSkillCandidate[];
  mcps: LocalMCPCandidate[];
}

export function formatMaxSize(raw: string | undefined, fallback: string): string {
  const val = raw?.trim();
  if (!val) return fallback;
  return val.charAt(0).toUpperCase() + val.slice(1);
}

/** 30000 → "30k", 150000 → "150k", 1500 → "1.5k". */
export function formatCompactCount(n: number): string {
  if (n >= 1_000_000) return `${Number((n / 1_000_000).toFixed(1))}M`;
  if (n >= 1_000) return `${Number((n / 1_000).toFixed(1))}k`;
  return String(n);
}

/** Whose draft it is: one person's, for one workspace. */
type DraftOwner = Pick<OnboardingReader, "userId" | "workspaceId">;

/** The draft of `owner`; nothing when it is somebody else's, or another workspace's. */
export function loadOnboardingDraft(owner: DraftOwner): Partial<OnboardingDraft> {
  try {
    const raw = sessionStorage.getItem(DRAFT_STORAGE_KEY);
    if (!raw) return {};
    const saved = JSON.parse(raw) as Partial<OnboardingDraft> & { owner?: DraftOwner };
    const theirs = saved.owner?.userId === owner.userId && saved.owner?.workspaceId === owner.workspaceId;
    return theirs ? saved : {};
  } catch {
    return {};
  }
}

export function saveOnboardingDraft({ userId, workspaceId }: DraftOwner, draft: OnboardingDraft): void {
  try {
    sessionStorage.setItem(DRAFT_STORAGE_KEY, JSON.stringify({ ...draft, owner: { userId, workspaceId } }));
  } catch {
    // Ignore storage failures.
  }
}

export function clearOnboardingDraft(): void {
  try {
    sessionStorage.removeItem(DRAFT_STORAGE_KEY);
  } catch {
    // Ignore storage failures.
  }
}

registerClientStateResetListener((scope) => {
  if (scope === "auth") clearOnboardingDraft();
});

export function getInitials(name: string, email?: string): string {
  const source = name.trim() || email?.split("@")[0] || "T";
  const parts = source.split(/[\s._-]+/).filter(Boolean);
  if (parts.length >= 2) {
    return `${parts[0]![0] ?? ""}${parts[1]![0] ?? ""}`.toUpperCase();
  }
  return source.slice(0, 2).toUpperCase();
}

export function sourceDisplayName(source: string): string {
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

export function isValidEmail(raw: string): boolean {
  return /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(raw.trim());
}

export function groupLocalImportSources(
  discovery: LocalDiscoveryResult | null,
): GroupedImportSource[] {
  if (!discovery) return [];
  const groups = new Map<string, GroupedImportSource>();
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
}
