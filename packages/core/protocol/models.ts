import type { EffortLevel, HarnessId } from "./blocks";

export type ModelRouteKind =
  | "subscription"
  | "magpie"
  | "byok"
  | "builtin"
  | "official";

export interface ModelPricing {
  inputPer1M?: number;
  outputPer1M?: number;
  cacheReadPer1M?: number;
  cacheWritePer1M?: number;
}

export interface ModelCatalogEntry {
  id: string;
  key: string;
  name: string;
  provider: string;
  routeId: string;
  routeKind: ModelRouteKind;
  routeLabel: string;
  harnesses: HarnessId[];
  contextWindow: number;
  maxOutputTokens?: number;
  efforts: EffortLevel[];
  supportsFast?: boolean;
  pricing?: ModelPricing;
  featured?: boolean;
  badge?: string;
  providerModelId?: string;
  older?: boolean;
}

export interface QuotaWindow {
  id: string;
  label: string;
  windowMinutes?: number;
  usedPercent: number;
  leftPercent: number;
  resetsAt?: string;
  status?: string;
  limitedModel?: string;
}

export type QuotaSource = "magpie" | "cli" | "live";

export type QuotaAuthState =
  | "subscription"
  | "api_key"
  | "signed_out"
  | "missing"
  | "unknown";

export interface QuotaStatus {
  targetId: string;
  nodeId: string;
  provider: string;
  source: QuotaSource;
  authState: QuotaAuthState;
  planTier?: string;
  accountLabel?: string;
  balance?: string;
  windows: QuotaWindow[];
  probedAt?: string;
  updatedAt: string;
}

export interface FavoriteModelSlot {
  modelKey: string;
  routeId: string;
  effort?: EffortLevel;
  fastMode?: boolean;
}
