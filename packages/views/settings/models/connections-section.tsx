import * as React from "react";
import {
  Activity,
  ChevronDown,
  MoreHorizontal,
  Pencil,
  Plus,
  Trash2,
} from "lucide-react";
import {
  useDeleteProvider,
  useGatewayStatus,
  useProbeProvider,
  useProviders,
  useQuotas,
  useUpdateProvider,
  type ProviderConfig,
  type QuotaWindow,
} from "@ton618/core";
import {
  Button,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  ProviderLogo,
  QuotaSegments,
  SettingsCard,
  SettingsSection,
  Skeleton,
  Switch,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  formatResetTime,
  toast,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../../common/format";
import { StatusDot } from "../settings-page-header";
import { AddConnectionSheet } from "./add-connection-sheet";
import {
  describeSubscription,
  exhaustedUntil,
  mergeSubscriptions,
  type SubscriptionView,
} from "./model-catalog";
import { formatHostFromUrl, wireApiLabel } from "./provider-presets";

function findQuotaWindow(
  windows: readonly QuotaWindow[],
  target: "5h" | "7d",
): QuotaWindow | undefined {
  if (target === "5h") {
    return windows.find(
      (w) =>
        w.id === "5h" ||
        w.windowMinutes === 300 ||
        /\b5h\b|5\s*hour/i.test(w.label),
    );
  }
  return windows.find(
    (w) =>
      w.id === "7d" ||
      w.windowMinutes === 10080 ||
      /\b7d\b|7\s*day/i.test(w.label),
  );
}

function formatPlanTierLabel(planTier?: string): string {
  const trimmed = planTier?.trim();
  if (!trimmed) return "";
  const capitalized =
    trimmed.charAt(0).toUpperCase() + trimmed.slice(1);
  return /plan$/i.test(capitalized) ? capitalized : `${capitalized} plan`;
}

function formatSubscriptionHeading(sub: SubscriptionView): {
  title: string;
  subtitle: string;
} {
  const until = exhaustedUntil(sub.windows);
  const hasRealAccount =
    Boolean(sub.accountLabel) &&
    sub.accountLabel!.trim().toLowerCase() !== "default";

  if (hasRealAccount) {
    const subParts: string[] = [sub.label];
    if (until) {
      subParts.push(`Used up until ${until}`);
    } else if (sub.planTier) {
      subParts.push(formatPlanTierLabel(sub.planTier));
    } else if (sub.authState === "api_key") {
      subParts.push("API key");
    } else if (sub.authState === "subscription") {
      subParts.push("Subscription");
    }
    if (sub.balance) subParts.push(sub.balance);
    return {
      title: sub.accountLabel!,
      subtitle: subParts.join(" · "),
    };
  }

  return {
    title: sub.label,
    subtitle: until ? `Used up until ${until}` : describeSubscription(sub),
  };
}

function formatProviderSubtitle(prov: ProviderConfig): string {
  const parts: string[] = [];
  const modelCount = prov.models?.length ?? 0;
  if (modelCount > 0) {
    parts.push(`Serves ${modelCount} ${modelCount === 1 ? "model" : "models"}`);
  }
  const host = formatHostFromUrl(prov.baseUrl);
  if (host) {
    parts.push(host);
  }
  if (prov.apiKeyHint) {
    parts.push(`key ${prov.apiKeyHint}`);
  } else if (prov.hasApiKey) {
    parts.push("key configured");
  }
  if (parts.length === 0) {
    parts.push(prov.kind || "Custom endpoint");
  }
  return parts.join(" · ");
}

function sourceDisplayLabel(src: string): string {
  switch (src) {
    case "magpie":
      return "Magpie gateway";
    case "cli":
      return "Local CLI";
    case "live":
      return "Live probe";
    default:
      return src;
  }
}

export function ConnectionsSection(): React.JSX.Element {
  const quotasQuery = useQuotas();
  const providersQuery = useProviders();
  const gatewayQuery = useGatewayStatus();
  const updateProvider = useUpdateProvider();
  const deleteProvider = useDeleteProvider();
  const probeProvider = useProbeProvider();

  const [sheetOpen, setSheetOpen] = React.useState(false);
  const [editingProvider, setEditingProvider] =
    React.useState<ProviderConfig | null>(null);
  const [expandedKeys, setExpandedKeys] = React.useState<
    Record<string, boolean>
  >({});
  const [togglingId, setTogglingId] = React.useState<string | null>(null);
  const [probingId, setProbingId] = React.useState<string | null>(null);

  const subscriptions = React.useMemo(
    () => mergeSubscriptions(quotasQuery.data ?? []),
    [quotasQuery.data],
  );

  const connectedSubs = React.useMemo(
    () =>
      subscriptions.filter(
        (s) => s.authState === "subscription" || s.authState === "api_key",
      ),
    [subscriptions],
  );

  const customProviders = React.useMemo(
    () =>
      (providersQuery.data ?? []).filter(
        (p) =>
          p.routeKind === "byok" || (!p.discovered && p.routeKind !== "magpie"),
      ),
    [providersQuery.data],
  );

  const totalConnections = connectedSubs.length + customProviders.length;
  const isLoading = quotasQuery.isLoading && providersQuery.isLoading;

  // When nothing is connected yet, display quiet sign-in hint rows for Claude / Codex.
  const visibleSubs =
    connectedSubs.length > 0
      ? connectedSubs
      : customProviders.length === 0
        ? subscriptions
        : [];

  const toggleExpanded = (key: string) => {
    setExpandedKeys((prev) => ({ ...prev, [key]: !prev[key] }));
  };

  const openAddSheet = () => {
    setEditingProvider(null);
    setSheetOpen(true);
  };

  const openEditSheet = (prov: ProviderConfig) => {
    setEditingProvider(prov);
    setSheetOpen(true);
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
      description="Signed-in subscriptions, local gateways, and API keys available across your workspace."
    >
      <SettingsCard>
        {/* Card header row */}
        <div className="flex items-center justify-between gap-3 px-4 py-2.5">
          <span className="text-caption font-medium text-muted-foreground-1 tabular-nums">
            {totalConnections === 0
              ? "No connections"
              : `${totalConnections} ${totalConnections === 1 ? "connection" : "connections"}`}
          </span>
          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  aria-label="Add connection"
                  onClick={openAddSheet}
                />
              }
            >
              <Plus className="size-3.5" />
            </TooltipTrigger>
            <TooltipContent>Add connection</TooltipContent>
          </Tooltip>
        </div>

        {/* Column header bar (subscriptions quota metrics align under these columns) */}
        {(visibleSubs.length > 0 || customProviders.length > 0) &&
          !isLoading && (
            <div className="hidden grid-cols-[minmax(0,1fr)_80px_80px_58px_88px] items-center gap-2.5 bg-section/45 px-4 py-1.5 text-micro font-medium text-muted-foreground-3 sm:grid">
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
            <div key={i} className="flex items-center gap-3 px-4 py-3">
              <Skeleton className="size-8 rounded-lg" />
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
                expanded={Boolean(expandedKeys[`sub:${sub.key}`])}
                onToggleExpand={() => toggleExpanded(`sub:${sub.key}`)}
              />
            ))}

            {/* Configured API Key & Custom Endpoint rows */}
            {customProviders.map((prov) => (
              <ProviderConnectionRow
                key={`prov:${prov.id}`}
                provider={prov}
                expanded={Boolean(expandedKeys[`prov:${prov.id}`])}
                toggling={togglingId === prov.id}
                probing={probingId === prov.id}
                deleting={deleteProvider.isPending}
                onToggleExpand={() => toggleExpanded(`prov:${prov.id}`)}
                onToggleEnabled={(next) => handleToggleEnabled(prov, next)}
                onProbe={() => handleQuickProbe(prov)}
                onEdit={() => openEditSheet(prov)}
                onDelete={() => handleDelete(prov)}
              />
            ))}

            {/* Quiet add CTA footer when zero active connections exist */}
            {totalConnections === 0 && (
              <div className="flex items-center justify-between gap-3 bg-section/25 px-4 py-2.5">
                <span className="text-caption text-muted-foreground-2">
                  Sign in via CLI or connect an API key or custom endpoint.
                </span>
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  onClick={openAddSheet}
                >
                  <Plus className="size-3" />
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
          if (!next) setEditingProvider(null);
        }}
        editingProvider={editingProvider}
        subscriptions={subscriptions}
        magpieReachable={Boolean(gatewayQuery.data?.magpieReachable)}
      />
    </SettingsSection>
  );
}

function QuotaCell({
  window,
}: {
  window?: QuotaWindow;
}): React.JSX.Element {
  if (!window) {
    return <span className="text-caption text-muted-foreground-3">—</span>;
  }
  const left = Math.round(Math.max(0, Math.min(100, window.leftPercent)));
  const reset = formatResetTime(window.resetsAt);

  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <span className="inline-flex cursor-default items-center gap-1.5 text-caption tabular-nums" />
        }
      >
        <QuotaSegments percent={left} />
        <span
          className={cn(
            "w-8 text-right",
            left === 0 ? "text-destructive" : "text-foreground",
          )}
        >
          {left}%
        </span>
      </TooltipTrigger>
      <TooltipContent>
        {window.label}: {left}% left
        {reset ? ` · resets ${reset}` : ""}
        {window.status ? ` · ${window.status}` : ""}
      </TooltipContent>
    </Tooltip>
  );
}

function SubscriptionConnectionRow({
  sub,
  expanded,
  onToggleExpand,
}: {
  sub: SubscriptionView;
  expanded: boolean;
  onToggleExpand: () => void;
}): React.JSX.Element {
  const connected =
    sub.authState === "subscription" || sub.authState === "api_key";
  const { title, subtitle } = formatSubscriptionHeading(sub);
  const win5h = findQuotaWindow(sub.windows, "5h");
  const win7d = findQuotaWindow(sub.windows, "7d");
  const refreshIso =
    win5h?.resetsAt ||
    win7d?.resetsAt ||
    sub.windows.find((w) => w.resetsAt)?.resetsAt;
  const refreshLabel = formatResetTime(refreshIso);

  const hasDetails =
    connected &&
    (sub.sources.length > 0 ||
      sub.windows.length > 0 ||
      Boolean(sub.balance) ||
      Boolean(sub.updatedAt));

  return (
    <div>
      <div className="flex flex-col gap-2 px-4 py-3 transition-colors hover:bg-card-hover/50 sm:grid sm:grid-cols-[minmax(0,1fr)_80px_80px_58px_88px] sm:items-center sm:gap-2.5">
        {/* Account */}
        <div className="flex min-w-0 items-center gap-3">
          <span
            className={cn(
              "flex size-8 shrink-0 items-center justify-center rounded-lg border border-border-1 bg-section",
              !connected && "opacity-55",
            )}
          >
            <ProviderLogo provider={sub.logo} size={16} mono />
          </span>
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span
              className={cn(
                "truncate text-label font-medium",
                connected ? "text-foreground" : "text-muted-foreground-1",
              )}
            >
              {title}
            </span>
            <span className="truncate text-caption text-muted-foreground-2">
              {subtitle}
            </span>
          </div>

          {/* Mobile right status */}
          <div className="flex shrink-0 items-center gap-1.5 sm:hidden">
            <StatusDot tone={connected ? "ok" : "off"} />
            {hasDetails && (
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label={expanded ? "Collapse details" : "Expand details"}
                aria-expanded={expanded}
                onClick={onToggleExpand}
              >
                <ChevronDown
                  className={cn(
                    "size-3.5 text-muted-foreground-2 transition-transform duration-150",
                    expanded && "rotate-180",
                  )}
                />
              </Button>
            )}
          </div>
        </div>

        {/* Desktop quota columns */}
        <div className="hidden sm:flex sm:items-center">
          <QuotaCell window={win5h} />
        </div>
        <div className="hidden sm:flex sm:items-center">
          <QuotaCell window={win7d} />
        </div>
        <div className="hidden sm:flex sm:items-center">
          <span className="text-caption text-muted-foreground-2 tabular-nums">
            {refreshLabel || "—"}
          </span>
        </div>

        {/* Desktop trailing status + expand */}
        <div className="hidden sm:flex sm:items-center sm:justify-end sm:gap-2">
          <Tooltip>
            <TooltipTrigger
              render={
                <span className="inline-flex size-6 items-center justify-center" />
              }
            >
              <StatusDot tone={connected ? "ok" : "off"} />
            </TooltipTrigger>
            <TooltipContent>
              {connected ? "Connected" : "Not connected"}
            </TooltipContent>
          </Tooltip>
          {hasDetails ? (
            <Button
              type="button"
              variant="ghost"
              size="icon-xs"
              aria-label={expanded ? "Collapse details" : "Expand details"}
              aria-expanded={expanded}
              onClick={onToggleExpand}
            >
              <ChevronDown
                className={cn(
                  "size-3.5 text-muted-foreground-2 transition-transform duration-150",
                  expanded && "rotate-180",
                )}
              />
            </Button>
          ) : (
            <span className="size-6 shrink-0" aria-hidden="true" />
          )}
        </div>

        {/* Mobile compact quota strip */}
        {(win5h || win7d) && (
          <div className="flex flex-wrap items-center gap-x-4 gap-y-1 pl-11 sm:hidden">
            {win5h && (
              <span className="inline-flex items-center gap-1.5 text-caption">
                <span className="text-muted-foreground-3">5h</span>
                <QuotaCell window={win5h} />
              </span>
            )}
            {win7d && (
              <span className="inline-flex items-center gap-1.5 text-caption">
                <span className="text-muted-foreground-3">7d</span>
                <QuotaCell window={win7d} />
              </span>
            )}
            {refreshLabel && (
              <span className="text-micro text-muted-foreground-3 tabular-nums">
                resets {refreshLabel}
              </span>
            )}
          </div>
        )}
      </div>

      {/* Inline subscription detail drawer */}
      {expanded && hasDetails && (
        <div className="flex flex-col gap-2 border-t border-border-1/70 bg-section/40 px-4 py-3 text-caption sm:pl-[60px]">
          <div className="grid grid-cols-1 gap-x-6 gap-y-1.5 sm:grid-cols-2">
            {sub.sources.length > 0 && (
              <div className="flex items-baseline gap-2">
                <span className="text-muted-foreground-3">Source</span>
                <span className="text-muted-foreground-1">
                  {sub.sources.map(sourceDisplayLabel).join(", ")}
                </span>
              </div>
            )}
            {sub.planTier && (
              <div className="flex items-baseline gap-2">
                <span className="text-muted-foreground-3">Plan</span>
                <span className="text-muted-foreground-1">
                  {formatPlanTierLabel(sub.planTier)}
                </span>
              </div>
            )}
            {sub.balance && (
              <div className="flex items-baseline gap-2">
                <span className="text-muted-foreground-3">Balance</span>
                <span className="font-mono text-muted-foreground-1">
                  {sub.balance}
                </span>
              </div>
            )}
            {sub.updatedAt && (
              <div className="flex items-baseline gap-2">
                <span className="text-muted-foreground-3">Updated</span>
                <span className="text-muted-foreground-1">
                  {formatRelativeTimeAgo(sub.updatedAt)}
                </span>
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  );
}

function ProviderConnectionRow({
  provider,
  expanded,
  toggling,
  probing,
  deleting,
  onToggleExpand,
  onToggleEnabled,
  onProbe,
  onEdit,
  onDelete,
}: {
  provider: ProviderConfig;
  expanded: boolean;
  toggling: boolean;
  probing: boolean;
  deleting: boolean;
  onToggleExpand: () => void;
  onToggleEnabled: (enabled: boolean) => void;
  onProbe: () => void;
  onEdit: () => void;
  onDelete: () => void;
}): React.JSX.Element {
  const headerKeys = React.useMemo(
    () => Object.keys(provider.headers ?? {}).sort(),
    [provider.headers],
  );
  const models = provider.models ?? [];

  return (
    <div>
      <div className="flex items-center justify-between gap-3 px-4 py-3 transition-colors hover:bg-card-hover/50">
        {/* Left identity */}
        <div className="flex min-w-0 flex-1 items-center gap-3">
          <span
            className={cn(
              "flex size-8 shrink-0 items-center justify-center rounded-lg border border-border-1 bg-section transition-opacity",
              !provider.enabled && "opacity-45",
            )}
          >
            <ProviderLogo provider={provider.kind} size={16} mono />
          </span>
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <div className="flex items-center gap-2">
              <span
                className={cn(
                  "truncate text-label font-medium",
                  provider.enabled
                    ? "text-foreground"
                    : "text-muted-foreground-2",
                )}
              >
                {provider.name}
              </span>
              {!provider.enabled && (
                <span className="shrink-0 rounded border border-border-1 bg-section px-1.5 py-px text-[10px] font-medium text-muted-foreground-3">
                  Disabled
                </span>
              )}
            </div>
            <span className="truncate text-caption text-muted-foreground-2">
              {formatProviderSubtitle(provider)}
            </span>
          </div>
        </div>

        {/* Right aligned controls: Switch, ... Menu, Expand chevron */}
        <div className="flex shrink-0 items-center justify-end gap-1.5 sm:w-[104px]">
          <Switch
            size="sm"
            checked={provider.enabled}
            disabled={toggling}
            aria-label={`${provider.enabled ? "Disable" : "Enable"} ${provider.name}`}
            onCheckedChange={(checked) => onToggleEnabled(Boolean(checked))}
          />

          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  aria-label={`Actions for ${provider.name}`}
                />
              }
            >
              <MoreHorizontal className="size-3.5 text-muted-foreground-2" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-44">
              <DropdownMenuItem disabled={probing} onClick={onProbe}>
                <Activity className="size-3.5 text-muted-foreground-2" />
                <span>{probing ? "Checking…" : "Check connection"}</span>
              </DropdownMenuItem>
              <DropdownMenuItem onClick={onEdit}>
                <Pencil className="size-3.5 text-muted-foreground-2" />
                <span>Edit</span>
              </DropdownMenuItem>
              <DropdownMenuSeparator />
              <DropdownMenuItem
                variant="destructive"
                disabled={deleting}
                onClick={onDelete}
              >
                <Trash2 className="size-3.5" />
                <span>Remove</span>
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>

          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label={
              expanded
                ? `Hide details for ${provider.name}`
                : `Show details for ${provider.name}`
            }
            aria-expanded={expanded}
            onClick={onToggleExpand}
          >
            <ChevronDown
              className={cn(
                "size-3.5 text-muted-foreground-2 transition-transform duration-150",
                expanded && "rotate-180",
              )}
            />
          </Button>
        </div>
      </div>

      {/* Expandable detail drawer */}
      {expanded && (
        <div className="flex flex-col gap-3 border-t border-border-1/70 bg-section/40 px-4 py-3 text-caption sm:pl-[60px]">
          <div className="grid grid-cols-1 gap-x-6 gap-y-1.5 sm:grid-cols-2">
            <div className="flex min-w-0 items-baseline gap-2">
              <span className="shrink-0 text-muted-foreground-3">Endpoint</span>
              <code className="truncate font-mono text-micro text-muted-foreground-1">
                {provider.baseUrl || "—"}
              </code>
            </div>
            <div className="flex min-w-0 items-baseline gap-2">
              <span className="shrink-0 text-muted-foreground-3">Format</span>
              <span className="truncate text-muted-foreground-1">
                {wireApiLabel(provider.wireApi)}
              </span>
            </div>
            <div className="flex min-w-0 items-baseline gap-2">
              <span className="shrink-0 text-muted-foreground-3">API key</span>
              <span className="truncate font-mono text-micro text-muted-foreground-1">
                {provider.apiKeyHint
                  ? provider.apiKeyHint
                  : provider.hasApiKey
                    ? "Configured"
                    : "None"}
              </span>
            </div>
            {headerKeys.length > 0 && (
              <div className="flex min-w-0 items-baseline gap-2">
                <span className="shrink-0 text-muted-foreground-3">
                  Headers
                </span>
                <span className="truncate font-mono text-micro text-muted-foreground-1">
                  {headerKeys.join(", ")}
                </span>
              </div>
            )}
          </div>

          <div className="flex flex-col gap-1.5">
            <span className="text-micro text-muted-foreground-3">
              Served models ({models.length})
            </span>
            {models.length === 0 ? (
              <span className="text-micro text-muted-foreground-3">
                No models selected. Edit this connection to select or add models.
              </span>
            ) : (
              <div className="flex flex-wrap gap-1.5">
                {models.map((mid) => (
                  <span
                    key={mid}
                    className="rounded-md border border-border-1 bg-card px-2 py-0.5 font-mono text-micro text-muted-foreground-1"
                  >
                    {mid}
                  </span>
                ))}
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
