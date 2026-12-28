import * as React from "react";
import { ArrowDown, ArrowUp, MoreHorizontal, Pencil, Trash2, X } from "lucide-react";
import {
  useDeleteCloudService,
  useReorderCloudServices,
  useTestCloudService,
  useUpdateCloudService,
  type CloudProviderInfo,
  type CloudService,
  type CloudServiceTestResult,
  type CloudSize,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  SettingsCard,
  SettingsSection,
  Skeleton,
  Switch,
  cn,
  toast,
} from "@ton618/ui";
import { formatCloudCost, formatCloudSizeSpec } from "../cloud/cloud-model";
import { CopyableId } from "../cloud/cloud-state";
import { formatRelativeTimeAgo } from "../common/format";

const HEALTH: Record<string, { label: string; dot: string }> = {
  healthy: { label: "Healthy", dot: "bg-success/70" },
  unhealthy: { label: "Unhealthy", dot: "bg-destructive/60" },
  unknown: { label: "Not checked", dot: "bg-muted-foreground-3" },
  disabled: { label: "Disabled", dot: "bg-muted-foreground-3" },
  misconfigured: { label: "Misconfigured", dot: "bg-warning-fg/60" },
};

/** Single muted capability line for a cloud service row (UI-REVIEW B: dots are for health only). */
export function formatCapabilitySummary(caps: CloudProviderInfo): string {
  const items: string[] = [];
  if (caps.pty) items.push("PTY");
  if (caps.desktop) items.push("Desktop");
  if (caps.ports) items.push("Ports");
  if (caps.snapshots) items.push("Snapshots");
  if (caps.pause) items.push("Pause");
  if (caps.metrics) items.push("Metrics");
  if (caps.logs) items.push("Logs");
  return items.join(" · ");
}

/** Detailed capability tooltip (ports, memory vs fs snapshots/pause, isolation). */
export function formatCapabilityDetails(caps: CloudProviderInfo): string {
  const parts: string[] = [];
  if (caps.pty) parts.push("PTY");
  if (caps.desktop) parts.push(caps.desktopPort ? `Desktop :${caps.desktopPort}` : "Desktop");
  if (caps.ports) parts.push("Ports");
  if (caps.snapshots) parts.push(caps.memorySnapshot ? "Snapshots (mem)" : "Snapshots");
  if (caps.pause) parts.push(caps.memoryPause ? "Pause (mem)" : "Pause (fs)");
  if (caps.metrics) parts.push("Metrics");
  if (caps.logs) parts.push("Logs");
  if (caps.isolation && caps.isolation !== "none") parts.push(caps.isolation);
  return parts.join(" · ");
}

export function ProviderGroup({
  label,
  services,
  defaultTemplate,
  onEdit,
}: {
  label: string;
  services: CloudService[];
  defaultTemplate?: string;
  onEdit: (s: CloudService) => void;
}): React.JSX.Element {
  const reorder = useReorderCloudServices();
  const sorted = [...services].sort((a, b) => a.priority - b.priority);
  const move = (index: number, dir: -1 | 1) => {
    const next = [...sorted];
    const j = index + dir;
    if (j < 0 || j >= next.length) return;
    [next[index], next[j]] = [next[j]!, next[index]!];
    reorder.mutate({ ids: next.map((s) => s.id) }, { onError: (e) => toast.error(e.message) });
  };
  return (
    <div className="flex flex-col gap-1.5">
      <span className="px-0.5 text-caption text-muted-foreground-2">{label}</span>
      <SettingsCard>
        {sorted.map((svc, i) => (
          <ServiceRow
            key={svc.id}
            service={svc}
            defaultTemplate={defaultTemplate}
            first={i === 0}
            last={i === sorted.length - 1}
            reordering={reorder.isPending}
            onUp={() => move(i, -1)}
            onDown={() => move(i, 1)}
            onEdit={() => onEdit(svc)}
          />
        ))}
      </SettingsCard>
    </div>
  );
}

function ServiceRow({
  service: svc,
  defaultTemplate,
  first,
  last,
  reordering,
  onUp,
  onDown,
  onEdit,
}: {
  service: CloudService;
  defaultTemplate?: string;
  first: boolean;
  last: boolean;
  reordering: boolean;
  onUp: () => void;
  onDown: () => void;
  onEdit: () => void;
}): React.JSX.Element {
  const update = useUpdateCloudService();
  const del = useDeleteCloudService();
  const test = useTestCloudService();
  const configKey = `${svc.updatedAt ?? ""}|${svc.e2b?.template ?? ""}|${svc.e2b?.desktop ?? ""}|${svc.e2b?.desktopPort ?? ""}|${svc.open?.url ?? ""}|${svc.open?.image ?? ""}`;
  const [testState, setTestState] = React.useState<{
    result: CloudServiceTestResult;
    configKey: string;
  } | null>(null);
  const result = testState && testState.configKey === configKey ? testState.result : null;
  const health = HEALTH[svc.enabled ? svc.health : "disabled"] ?? HEALTH.unknown!;
  const endpoint = svc.open?.url || svc.e2b?.apiUrl || (svc.e2b?.domain ? `api.${svc.e2b.domain}` : "");
  const envBacked = svc.source === "env";
  const configurable = svc.provider === "e2b" || svc.provider === "open";
  const effectiveCaps = svc.capabilities ?? result?.capabilities;
  const templateName =
    effectiveCaps?.template || svc.e2b?.template || (svc.provider === "e2b" ? defaultTemplate || "" : "");
  const templateOS = effectiveCaps?.os || "";
  const customSizes = svc.sizes ?? [];
  const capabilityLine = effectiveCaps ? formatCapabilitySummary(effectiveCaps) : "";
  const capabilityTitle = effectiveCaps ? formatCapabilityDetails(effectiveCaps) : "";
  const runTest = () =>
    test.mutate(
      { id: svc.id },
      {
        onSuccess: (r) => {
          setTestState({ result: r, configKey });
          if (r.ok) toast.success(`${svc.name} answered in ${r.latencyMs} ms`);
        },
        onError: (e) => toast.error(e.message),
      },
    );

  return (
    <div data-slot="cloud-service-row" data-health={svc.health} className="flex flex-col">
      <div className="flex flex-col gap-2 px-4 py-3 sm:flex-row sm:items-start sm:gap-3">
        <div className="flex min-w-0 flex-1 items-start gap-2.5 sm:gap-3">
          <span className="flex flex-col items-center gap-0.5 pt-0.5">
            <Button
              type="button"
              variant="ghost"
              size="icon-xs"
              aria-label={`Move ${svc.name} up`}
              disabled={first || reordering}
              onClick={onUp}
              className="size-4 rounded-sm p-0 text-muted-foreground-3 hover:text-foreground [&_svg:not([class*='size-'])]:size-3"
            >
              <ArrowUp />
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="icon-xs"
              aria-label={`Move ${svc.name} down`}
              disabled={last || reordering}
              onClick={onDown}
              className="size-4 rounded-sm p-0 text-muted-foreground-3 hover:text-foreground [&_svg:not([class*='size-'])]:size-3"
            >
              <ArrowDown />
            </Button>
          </span>
          <span className="flex min-w-0 flex-1 flex-col gap-1">
            <span className="flex min-w-0 items-center justify-between gap-2">
              <span className="flex min-w-0 items-center gap-2 text-label">
                <span className="truncate font-medium text-foreground">{svc.name}</span>
                {envBacked && <span className="shrink-0 text-micro text-muted-foreground-3">from env</span>}
                <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">priority {svc.priority + 1}</span>
              </span>
            </span>
            <span className="flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-0.5 text-caption text-muted-foreground-2">
              <span aria-hidden className={cn("size-1.5 shrink-0 rounded-full", health.dot)} />
              <span className="shrink-0">{health.label}</span>
              {svc.enabled && svc.latencyMs ? <span className="shrink-0 tabular-nums">· {svc.latencyMs} ms</span> : null}
              {svc.lastCheckedAt && (
                <span className="shrink-0 text-muted-foreground-3">· checked {formatRelativeTimeAgo(svc.lastCheckedAt)}</span>
              )}
              {svc.healthError && svc.enabled && (
                <span className="min-w-0 truncate text-muted-foreground-3" title={svc.healthError}>
                  · {svc.healthError}
                </span>
              )}
            </span>
            {(endpoint || templateName || customSizes.length > 0) && (
              <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] text-muted-foreground-3">
                {endpoint && <span className="truncate font-mono">{endpoint}</span>}
                {templateName && (
                  <span className="inline-flex min-w-0 items-center gap-1">
                    {endpoint && <span aria-hidden>·</span>}
                    <span>template</span>
                    <span className="truncate font-mono text-muted-foreground-2">{templateName}</span>
                    {templateOS && <span className="shrink-0 text-muted-foreground-3">({templateOS})</span>}
                  </span>
                )}
                {customSizes.length > 0 && (
                  <span className="shrink-0">
                    {(endpoint || templateName) && <span aria-hidden>· </span>}
                    {customSizes.length} custom {customSizes.length === 1 ? "size" : "sizes"}
                  </span>
                )}
              </span>
            )}
            {effectiveCaps?.pause && !effectiveCaps.keepsPaused && (
              <span data-slot="cloud-service-deletes" className="text-[11px] break-words text-muted-foreground-1">
                It doesn't confirm that it keeps paused sandboxes, so no new one starts on it.
              </span>
            )}
            {capabilityLine && (
              <span
                data-slot="cloud-service-capabilities"
                title={capabilityTitle || capabilityLine}
                className="truncate text-[11px] text-muted-foreground-2"
              >
                {capabilityLine}
              </span>
            )}
          </span>
        </div>
        <span className="flex shrink-0 items-center justify-end gap-2 pl-6 sm:pl-0 sm:pt-0.5">
          <span className="mr-auto text-caption text-muted-foreground-1 tabular-nums sm:mr-0 sm:w-24 sm:text-right">
            {svc.running}
            <span className="text-muted-foreground-3">/{svc.maxRunning > 0 ? svc.maxRunning : "∞"} running</span>
          </span>
          <Button variant="ghost" size="sm" disabled={test.isPending} onClick={runTest}>
            {test.isPending && <DotGridLoader size={9} label="Testing" />}
            Test
          </Button>
          <Switch
            checked={svc.enabled}
            aria-label={svc.enabled ? `Disable ${svc.name}` : `Enable ${svc.name}`}
            disabled={!configurable || update.isPending}
            onCheckedChange={(checked) =>
              update.mutate({ id: svc.id, patch: { enabled: Boolean(checked) } }, { onError: (e) => toast.error(e.message) })
            }
          />
          {configurable && (
            <DropdownMenu>
              <DropdownMenuTrigger render={<Button variant="ghost" size="icon-sm" aria-label={`More for ${svc.name}`} />}>
                <MoreHorizontal />
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-44 flat-overlay">
                <DropdownMenuItem onClick={onEdit}>
                  <Pencil className="size-3.5" />
                  Edit
                </DropdownMenuItem>
                {!envBacked && (
                  <>
                    <DropdownMenuSeparator />
                    <DropdownMenuItem
                      className="text-destructive data-[highlighted]:text-destructive"
                      onClick={() => {
                        if (!window.confirm(`Remove ${svc.name}? Sandboxes still on it must end first.`)) return;
                        del.mutate({ id: svc.id }, { onError: (e) => toast.error(e.message) });
                      }}
                    >
                      <Trash2 className="size-3.5" />
                      Remove
                    </DropdownMenuItem>
                  </>
                )}
              </DropdownMenuContent>
            </DropdownMenu>
          )}
        </span>
      </div>
      {result && (
        <div data-slot="cloud-service-test" className="flex flex-wrap items-center gap-x-3 gap-y-1 border-t-[0.5px] border-border-1 bg-section/40 px-4 py-2 text-caption">
          {result.steps.map((step) => (
            <span key={step.name} className="inline-flex items-center gap-1.5">
              <span aria-hidden className={cn("size-1.5 rounded-full", step.ok ? "bg-success/70" : "bg-destructive/60")} />
              <span className="text-foreground/85">{step.name}</span>
              <span className="text-muted-foreground-3 tabular-nums">{step.ms} ms</span>
              {step.error && <span className="text-muted-foreground-2">{step.error}</span>}
            </span>
          ))}
          {result.capabilities && (
            <span className="inline-flex items-center gap-1.5 text-muted-foreground-2">
              <span aria-hidden>·</span>
              <span>{formatCapabilitySummary(result.capabilities)}</span>
            </span>
          )}
          {result.requestId && (
            <span className="ml-auto inline-flex items-center gap-1 text-muted-foreground-2">
              Request <CopyableId value={result.requestId} label="Request ID" iconAlways />
            </span>
          )}
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label="Hide test result"
            onClick={() => setTestState(null)}
            className="size-5 rounded-sm p-0 text-muted-foreground-3 hover:text-foreground [&_svg:not([class*='size-'])]:size-3"
          >
            <X />
          </Button>
        </div>
      )}
    </div>
  );
}

export function ServiceRowSkeleton(): React.JSX.Element {
  return (
    <div aria-hidden className="flex min-h-[82px] items-start gap-3 px-4 py-3">
      <Skeleton className="mt-0.5 h-6 w-3 rounded-[3px]" />
      <span className="flex flex-1 flex-col gap-2">
        <Skeleton className="h-3.5 w-32 rounded-[3px]" />
        <Skeleton className="h-3 w-56 rounded-[3px]" />
        <Skeleton className="h-3 w-52 rounded-[3px]" />
      </span>
      <Skeleton className="h-3 w-16 rounded-[3px]" />
      <Skeleton className="h-7 w-12 rounded-[4px]" />
      <Skeleton className="h-4 w-7 rounded-full" />
    </div>
  );
}

export function DeploymentDefaultsSection({
  loading,
  defaultTemplate,
  defaultSize,
  sizes,
}: {
  loading: boolean;
  defaultTemplate?: string;
  defaultSize?: string;
  sizes?: CloudSize[];
}): React.JSX.Element | null {
  if (!loading && !defaultTemplate && (!sizes || sizes.length === 0)) {
    return null;
  }
  return (
    <SettingsSection
      title="Template & sizes"
      description="Deployment defaults from server environment. Individual services can override their template and size ladder."
    >
      {loading ? (
        <SettingsCard>
          <div aria-hidden className="flex min-h-12 items-center justify-between gap-4 px-4 py-3">
            <Skeleton className="h-3.5 w-32 rounded-[3px]" />
            <Skeleton className="h-5 w-28 rounded-[4px]" />
          </div>
          <div aria-hidden className="flex flex-col gap-2 px-4 py-3">
            <Skeleton className="h-3.5 w-24 rounded-[3px]" />
            <Skeleton className="h-4 w-full max-w-sm rounded-[3px]" />
            <Skeleton className="h-4 w-full max-w-sm rounded-[3px]" />
          </div>
        </SettingsCard>
      ) : (
        <SettingsCard data-slot="cloud-deployment-defaults">
          {defaultTemplate && (
            <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3">
              <div className="flex min-w-0 flex-col gap-0.5">
                <span className="text-label text-foreground">Default template</span>
                <span className="text-caption text-muted-foreground-2">TON618_E2B_TEMPLATE</span>
              </div>
              <span className="rounded-[4px] border-[0.5px] border-border-1 bg-section/60 px-2 py-0.5 font-mono text-caption text-foreground/90">
                {defaultTemplate}
              </span>
            </div>
          )}
          {sizes && sizes.length > 0 && (
            <div className="flex flex-col gap-2 px-4 py-3">
              <div className="flex flex-wrap items-baseline justify-between gap-2">
                <span className="text-label text-foreground">Size ladder</span>
                <span className="text-micro text-muted-foreground-3">TON618_CLOUD_SIZES</span>
              </div>
              <div className="flex flex-col divide-y divide-border-1/60">
                {sizes.map((sz) => (
                  <div
                    key={sz.id}
                    data-slot="cloud-default-size-row"
                    className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 py-1.5 text-caption"
                  >
                    <span className="flex min-w-0 items-center gap-1.5">
                      <span className="font-medium text-foreground">{sz.label || sz.id}</span>
                      <span className="font-mono text-micro text-muted-foreground-3">{sz.id}</span>
                      {sz.id === defaultSize && (
                        <span className="rounded-[4px] border-[0.5px] border-border-1 bg-section/60 px-1.5 py-0.5 text-[10px] text-muted-foreground-1">
                          default
                        </span>
                      )}
                      {sz.template && (
                        <span className="truncate font-mono text-micro text-muted-foreground-2">· {sz.template}</span>
                      )}
                    </span>
                    <span className="flex shrink-0 items-center gap-2 text-muted-foreground-2 tabular-nums">
                      <span>{formatCloudSizeSpec(sz)}</span>
                      {sz.ratePerHourMicros ? (
                        <span className="text-muted-foreground-3">· {formatCloudCost(sz.ratePerHourMicros)}/h</span>
                      ) : null}
                    </span>
                  </div>
                ))}
              </div>
            </div>
          )}
        </SettingsCard>
      )}
    </SettingsSection>
  );
}
