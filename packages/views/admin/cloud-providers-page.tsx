import * as React from "react";
import { ArrowDown, ArrowUp, MoreHorizontal, Pencil, Plus, Search, Trash2, X } from "lucide-react";
import {
  Ton618ApiError,
  useAdminCloudSandbox,
  useAdminCloudSandboxes,
  useCloudServices,
  useCreateCloudService,
  useDeleteCloudService,
  useReorderCloudServices,
  useTestCloudService,
  useUpdateCloudService,
  type CloudProviderInfo,
  type CloudSandbox,
  type CloudService,
  type CloudServiceInput,
  type CloudServiceTestResult,
  type CloudSize,
} from "@ton618/core";
import { IconButton, Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Input,
  Label,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SettingsCard,
  SettingsSection,
  SideSheet,
  SideSheetBack,
  SideSheetBody,
  SideSheetClose,
  SideSheetHeader,
  Skeleton,
  Switch,
  cn,
  toast,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import {
  cloudServiceLabel,
  formatCloudCost,
  formatCloudRunTime,
  formatCloudSizeSpec,
  formatCloudStarted,
  cloudRunMs,
} from "../cloud/cloud-model";
import { CloudStateLabel, CopyableId } from "../cloud/cloud-state";
import { CloudSandboxDetailSkeleton, CloudSandboxDetailView } from "../cloud/cloud-sandbox-detail";
import { useThreadLayout } from "../thread/use-thread-layout";
import { AdminNotice, AdminPageHeader, useNow } from "./admin-shared";

/**
 * Cloud providers (TON-204, operator only): every configured service grouped by provider type,
 * with health, latency, running/max, priority, enable and Test connection; add, edit and remove.
 * Below, a cross-workspace sandbox search by request id, sandbox id, thread or workspace with the
 * same timeline detail users see. Workspace admins see a notice: the routes are operator-only.
 */
export function AdminCloudProvidersPage(): React.JSX.Element {
  const overview = useCloudServices({ retry: false });
  const forbidden =
    overview.error instanceof Ton618ApiError && (overview.error.status === 403 || overview.error.status === 401);
  const [editing, setEditing] = React.useState<CloudService | "new" | null>(null);

  if (forbidden) {
    return (
      <div className="flex min-w-0 flex-col gap-6">
        <AdminPageHeader title="Cloud providers" description="Sandbox services this server uses for Cloud." />
        <AdminNotice title="Server operator only">
          Cloud providers are set up by whoever runs this server, not by workspace admins.
        </AdminNotice>
      </div>
    );
  }

  const providers = overview.data?.providers ?? [];
  return (
    <div data-slot="admin-cloud-providers" className="flex min-w-0 flex-col gap-8">
      <AdminPageHeader
        title="Cloud providers"
        description="New machines start on the first healthy service in priority order and fail over on errors. A machine stays on the service it started on."
      />

      <SettingsSection
        title="Services"
        description={
          overview.data?.envSeeded
            ? "The default service comes from the E2B_* environment and is read-only here."
            : undefined
        }
        action={
          <Button variant="outline" size="sm" onClick={() => setEditing("new")}>
            <Plus />
            Add service
          </Button>
        }
      >
        {overview.isLoading ? (
          <SettingsCard>
            <ServiceRowSkeleton />
            <ServiceRowSkeleton />
          </SettingsCard>
        ) : overview.isError ? (
          <SettingsCard>
            <p className="px-4 py-5 text-center text-caption text-muted-foreground-2">
              Couldn't load services. {overview.error?.message}
            </p>
          </SettingsCard>
        ) : providers.length === 0 ? (
          <SettingsCard>
            <p className="px-4 py-6 text-center text-caption text-muted-foreground-2">
              No services yet. Add one, or set E2B_API_KEY on the server.
            </p>
          </SettingsCard>
        ) : (
          <div className="flex flex-col gap-4">
            {providers.map((p) => (
              <ProviderGroup
                key={p.id}
                label={p.label}
                services={p.services}
                defaultTemplate={overview.data?.defaultTemplate}
                onEdit={setEditing}
              />
            ))}
          </div>
        )}
      </SettingsSection>

      <DeploymentDefaultsSection
        loading={overview.isLoading}
        defaultTemplate={overview.data?.defaultTemplate}
        defaultSize={overview.data?.defaultSize}
        sizes={overview.data?.sizes}
      />

      <AdminSandboxSearch />

      <ServiceDialog
        key={editing === "new" ? "new" : (editing?.id ?? "none")}
        service={editing === "new" ? null : editing}
        defaultTemplate={overview.data?.defaultTemplate}
        open={editing !== null}
        onOpenChange={(o) => !o && setEditing(null)}
      />
    </div>
  );
}

// ---------------------------------------------------------------------------
// Services
// ---------------------------------------------------------------------------

const HEALTH: Record<string, { label: string; dot: string }> = {
  healthy: { label: "Healthy", dot: "bg-success/70" },
  unhealthy: { label: "Unhealthy", dot: "bg-destructive/60" },
  unknown: { label: "Not checked", dot: "bg-muted-foreground-3" },
  disabled: { label: "Disabled", dot: "bg-muted-foreground-3" },
  misconfigured: { label: "Misconfigured", dot: "bg-warning-fg/60" },
};

export interface CapabilityChip {
  key: string;
  label: string;
  kind: "interactive" | "lifecycle";
  enabled: boolean;
}

/** Ordered capability tags for a cloud service row (interactive PTY/Desktop/Ports first). */
export function buildCapabilityChips(caps: CloudProviderInfo): CapabilityChip[] {
  const chips: CapabilityChip[] = [
    { key: "pty", label: caps.pty ? "PTY" : "No PTY", kind: "interactive", enabled: Boolean(caps.pty) },
    {
      key: "desktop",
      label: caps.desktop ? (caps.desktopPort ? `Desktop :${caps.desktopPort}` : "Desktop") : "No desktop",
      kind: "interactive",
      enabled: Boolean(caps.desktop),
    },
    { key: "ports", label: caps.ports ? "Ports" : "No ports", kind: "interactive", enabled: Boolean(caps.ports) },
  ];
  if (caps.snapshots) {
    chips.push({
      key: "snapshots",
      label: caps.memorySnapshot ? "Snapshots (mem)" : "Snapshots",
      kind: "lifecycle",
      enabled: true,
    });
  }
  if (caps.pause) {
    chips.push({
      key: "pause",
      label: caps.memoryPause ? "Pause (mem)" : "Pause (fs)",
      kind: "lifecycle",
      enabled: true,
    });
  }
  if (caps.metrics) chips.push({ key: "metrics", label: "Metrics", kind: "lifecycle", enabled: true });
  if (caps.logs) chips.push({ key: "logs", label: "Logs", kind: "lifecycle", enabled: true });
  if (caps.isolation && caps.isolation !== "none") {
    chips.push({ key: "isolation", label: caps.isolation, kind: "lifecycle", enabled: true });
  }
  return chips;
}

function ProviderGroup({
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
  const configKey = `${svc.updatedAt ?? ""}|${svc.e2b?.template ?? ""}|${svc.e2b?.desktop ?? ""}|${svc.e2b?.desktopPort ?? ""}`;
  const [testState, setTestState] = React.useState<{
    result: CloudServiceTestResult;
    configKey: string;
  } | null>(null);
  const result = testState && testState.configKey === configKey ? testState.result : null;
  const health = HEALTH[svc.enabled ? svc.health : "disabled"] ?? HEALTH.unknown!;
  const endpoint = svc.e2b?.apiUrl || (svc.e2b?.domain ? `api.${svc.e2b.domain}` : "");
  const envBacked = svc.source === "env";
  const configurable = svc.provider === "e2b";
  const effectiveCaps = svc.capabilities ?? result?.capabilities;
  const templateName =
    effectiveCaps?.template || svc.e2b?.template || (svc.provider === "e2b" ? defaultTemplate || "" : "");
  const templateOS = effectiveCaps?.os || "";
  const customSizes = svc.sizes ?? [];
  const chips = effectiveCaps ? buildCapabilityChips(effectiveCaps) : [];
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
            <Button variant="ghost"
              type="button"
              aria-label={`Move ${svc.name} up`}
              disabled={first || reordering}
              onClick={onUp}
              className="inline-flex size-4 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 hover:text-foreground disabled:cursor-default disabled:opacity-30"
            >
              <ArrowUp className="size-3" />
            </Button>
            <Button variant="ghost"
              type="button"
              aria-label={`Move ${svc.name} down`}
              disabled={last || reordering}
              onClick={onDown}
              className="inline-flex size-4 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 hover:text-foreground disabled:cursor-default disabled:opacity-30"
            >
              <ArrowDown className="size-3" />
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
            {chips.length > 0 && (
              <span data-slot="cloud-service-capabilities" className="flex flex-wrap items-center gap-1 pt-0.5">
                {chips.map((chip) => (
                  <span
                    key={chip.key}
                    data-capability={chip.key}
                    data-enabled={chip.enabled ? "true" : "false"}
                    className={cn(
                      "inline-flex items-center gap-1 rounded-[4px] border-[0.5px] px-1.5 py-0.5 text-[11px] leading-tight",
                      chip.kind === "interactive" && chip.enabled
                        ? "border-border-2 bg-section/70 text-foreground/85"
                        : chip.kind === "interactive"
                          ? "border-border-1 bg-transparent text-muted-foreground-3"
                          : "border-border-1 bg-section/40 text-muted-foreground-1",
                    )}
                  >
                    {chip.kind === "interactive" && chip.enabled && (
                      <span aria-hidden className="size-1.5 shrink-0 rounded-full bg-success/70" />
                    )}
                    {chip.label}
                  </span>
                ))}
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
              <DropdownMenuTrigger render={<IconButton variant="ghost" size="icon-sm" label={`More for ${svc.name}`} />}>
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
              <span>
                {[
                  result.capabilities.pty ? "PTY" : null,
                  result.capabilities.desktop
                    ? result.capabilities.desktopPort
                      ? `Desktop :${result.capabilities.desktopPort}`
                      : "Desktop"
                    : "No desktop",
                  result.capabilities.ports ? "Ports" : null,
                ]
                  .filter(Boolean)
                  .join(" / ")}
              </span>
            </span>
          )}
          {result.requestId && (
            <span className="ml-auto inline-flex items-center gap-1 text-muted-foreground-2">
              Request <CopyableId value={result.requestId} label="Request ID" iconAlways />
            </span>
          )}
          <Button variant="ghost"
            type="button"
            aria-label="Hide test result"
            onClick={() => setTestState(null)}
            className="inline-flex size-5 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 hover:text-foreground"
          >
            <X className="size-3" />
          </Button>
        </div>
      )}
    </div>
  );
}

function ServiceRowSkeleton(): React.JSX.Element {
  return (
    <div aria-hidden className="flex min-h-[86px] items-start gap-3 px-4 py-3">
      <Skeleton className="mt-0.5 h-6 w-3 rounded-[3px]" />
      <span className="flex flex-1 flex-col gap-2">
        <Skeleton className="h-3.5 w-32 rounded-[3px]" />
        <Skeleton className="h-3 w-56 rounded-[3px]" />
        <span className="flex gap-1.5">
          <Skeleton className="h-4 w-10 rounded-[4px]" />
          <Skeleton className="h-4 w-20 rounded-[4px]" />
          <Skeleton className="h-4 w-11 rounded-[4px]" />
          <Skeleton className="h-4 w-16 rounded-[4px]" />
        </span>
      </span>
      <Skeleton className="h-3 w-16 rounded-[3px]" />
      <Skeleton className="h-7 w-12 rounded-[4px]" />
      <Skeleton className="h-4 w-7 rounded-full" />
    </div>
  );
}

function DeploymentDefaultsSection({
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

interface SizeDraft {
  id: string;
  label: string;
  vcpu: string;
  memoryMb: string;
  diskMb: string;
  template: string;
}

function toSizeDraft(sz: CloudSize): SizeDraft {
  return {
    id: sz.id,
    label: sz.label,
    vcpu: String(sz.vcpu),
    memoryMb: String(sz.memoryMb),
    diskMb: String(sz.diskMb),
    template: sz.template ?? "",
  };
}

type TriStateMode = "auto" | "true" | "false";

function normalizeTriState(value: string | undefined): TriStateMode {
  const v = value?.trim().toLowerCase();
  if (v === "true" || v === "false") return v;
  return "auto";
}

const DESKTOP_MODE_LABELS: Record<TriStateMode, string> = {
  auto: "Detect from template",
  true: "Enabled",
  false: "Disabled",
};

const MEMORY_MODE_LABELS: Record<TriStateMode, string> = {
  auto: "Detect",
  true: "Yes",
  false: "Filesystem only",
};

/** Add or edit a service. The API key is write-only: leave it empty to keep the stored key. */
function ServiceDialog({
  service,
  defaultTemplate,
  open,
  onOpenChange,
}: {
  service: CloudService | null;
  defaultTemplate?: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}): React.JSX.Element {
  const create = useCreateCloudService();
  const update = useUpdateCloudService();
  const envBacked = service?.source === "env";
  const [name, setName] = React.useState(service?.name ?? "");
  const [apiUrl, setApiUrl] = React.useState(service?.e2b?.apiUrl ?? "");
  const [sandboxUrl, setSandboxUrl] = React.useState(service?.e2b?.sandboxUrl ?? "");
  const [domain, setDomain] = React.useState(service?.e2b?.domain ?? "");
  const [template, setTemplate] = React.useState(service?.e2b?.template ?? "");
  const [memory, setMemory] = React.useState<TriStateMode>(() => normalizeTriState(service?.e2b?.memorySnapshots));
  const [desktop, setDesktop] = React.useState<TriStateMode>(() => normalizeTriState(service?.e2b?.desktop));
  const [desktopPort, setDesktopPort] = React.useState(
    service?.e2b?.desktopPort ? String(service.e2b.desktopPort) : "",
  );
  const [apiKey, setApiKey] = React.useState("");
  const [maxRunning, setMaxRunning] = React.useState(String(service?.maxRunning ?? 0));
  const [sizes, setSizes] = React.useState<SizeDraft[]>(() => (service?.sizes ?? []).map(toSizeDraft));
  const pending = create.isPending || update.isPending;

  const updateSize = (idx: number, patch: Partial<SizeDraft>) =>
    setSizes((prev) => prev.map((row, i) => (i === idx ? { ...row, ...patch } : row)));

  const addSize = () =>
    setSizes((prev) => [
      ...prev,
      { id: prev.length === 0 ? "large" : "", label: prev.length === 0 ? "Large" : "", vcpu: "4", memoryMb: "8192", diskMb: "40960", template: "" },
    ]);

  const removeSize = (idx: number) => setSizes((prev) => prev.filter((_, i) => i !== idx));

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!envBacked && !name.trim()) {
      toast.error("Give the service a name");
      return;
    }
    const parsedPort = !envBacked && desktop !== "false" && desktopPort.trim() ? Number(desktopPort.trim()) : 0;
    if (!envBacked && desktop !== "false" && desktopPort.trim() && (!Number.isInteger(parsedPort) || parsedPort < 1 || parsedPort > 65535)) {
      toast.error("Desktop port must be between 1 and 65535");
      return;
    }
    const parsedSizes: CloudSize[] = [];
    const seenIds = new Set<string>();
    for (const row of sizes) {
      const id = row.id.trim();
      if (!id) {
        toast.error("Every custom size needs an ID");
        return;
      }
      if (seenIds.has(id)) {
        toast.error(`Duplicate size ID "${id}"`);
        return;
      }
      seenIds.add(id);
      const vcpu = Number(row.vcpu);
      const memoryMb = Number(row.memoryMb);
      const diskMb = Number(row.diskMb || 0);
      if (!Number.isInteger(vcpu) || vcpu < 1 || !Number.isInteger(memoryMb) || memoryMb < 128 || !Number.isInteger(diskMb) || diskMb < 0) {
        toast.error(`Size "${id}" needs vCPU >= 1, RAM >= 128 MiB, and non-negative disk`);
        return;
      }
      parsedSizes.push({
        id,
        label: row.label.trim() || id,
        vcpu,
        memoryMb,
        diskMb,
        template: row.template.trim() || undefined,
      });
    }
    const input: CloudServiceInput = {
      maxRunning: Math.max(0, Number(maxRunning) || 0),
      sizes: parsedSizes,
    };
    if (!envBacked) {
      input.name = name.trim();
      input.provider = "e2b";
      input.e2b = {
        apiUrl: apiUrl.trim() || undefined,
        sandboxUrl: sandboxUrl.trim() || undefined,
        domain: domain.trim() || undefined,
        template: template.trim() || undefined,
        memorySnapshots: memory,
        desktop,
        desktopPort: desktop === "false" ? undefined : parsedPort || undefined,
        caPem: service?.e2b?.caPem || undefined,
      };
      if (apiKey.trim()) input.apiKey = apiKey.trim();
    }
    const done = {
      onSuccess: () => {
        toast.success(service ? "Service saved" : "Service added");
        onOpenChange(false);
      },
      onError: (err: Error) => toast.error(err.message),
    };
    if (service) update.mutate({ id: service.id, patch: input }, done);
    else create.mutate({ input }, done);
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flat-overlay max-h-[85vh] overflow-y-auto sm:max-w-[540px]">
        <form onSubmit={submit} className="flex flex-col gap-4">
          <DialogHeader>
            <DialogTitle>{service ? `Edit ${service.name}` : "Add an E2B service"}</DialogTitle>
            <DialogDescription>
              {envBacked
                ? "Endpoint, template and key come from the server's E2B_* environment."
                : "Any E2B-compatible endpoint. Same settings as the official E2B SDKs."}
            </DialogDescription>
          </DialogHeader>
          <Field label="Name" htmlFor="svc-name">
            <Input id="svc-name" value={name} disabled={envBacked} onChange={(e) => setName(e.target.value)} placeholder="us-east" />
          </Field>
          <Field label="API URL" htmlFor="svc-api" hint="Default https://api.<domain>">
            <Input id="svc-api" value={apiUrl} disabled={envBacked} onChange={(e) => setApiUrl(e.target.value)} placeholder="https://api.e2b.app" className="font-mono text-caption" />
          </Field>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field label="Sandbox URL" htmlFor="svc-sbx" hint="Optional single endpoint">
              <Input id="svc-sbx" value={sandboxUrl} disabled={envBacked} onChange={(e) => setSandboxUrl(e.target.value)} className="font-mono text-caption" />
            </Field>
            <Field label="Domain" htmlFor="svc-domain" hint="Default e2b.app">
              <Input id="svc-domain" value={domain} disabled={envBacked} onChange={(e) => setDomain(e.target.value)} className="font-mono text-caption" />
            </Field>
          </div>
          <Field label="Template" htmlFor="svc-template" hint="Leave empty to use the server default">
            <Input
              id="svc-template"
              value={template}
              disabled={envBacked}
              onChange={(e) => setTemplate(e.target.value)}
              placeholder={defaultTemplate || "ton618-agent"}
              className="font-mono text-caption"
            />
          </Field>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field label="Desktop" htmlFor="svc-desktop" hint="On-demand XFCE + VNC stack">
              <Select value={desktop} onValueChange={(v) => v && setDesktop(v as typeof desktop)} disabled={envBacked}>
                <SelectTrigger id="svc-desktop" size="sm" className="w-full">
                  <SelectValue>{(v) => DESKTOP_MODE_LABELS[normalizeTriState(v as string | undefined)]}</SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="auto">Detect from template</SelectItem>
                  <SelectItem value="true">Enabled</SelectItem>
                  <SelectItem value="false">Disabled</SelectItem>
                </SelectContent>
              </Select>
            </Field>
            <Field label="Desktop port" htmlFor="svc-desktop-port" hint="WebSocket VNC port (default 6080)">
              <Input
                id="svc-desktop-port"
                inputMode="numeric"
                disabled={envBacked || desktop === "false"}
                value={desktopPort}
                onChange={(e) => setDesktopPort(e.target.value.replace(/[^0-9]/g, ""))}
                placeholder="6080"
                className="font-mono text-caption"
              />
            </Field>
          </div>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field label="Memory snapshots" htmlFor="svc-mem">
              <Select value={memory} onValueChange={(v) => v && setMemory(v as typeof memory)} disabled={envBacked}>
                <SelectTrigger id="svc-mem" size="sm" className="w-full">
                  <SelectValue>{(v) => MEMORY_MODE_LABELS[normalizeTriState(v as string | undefined)]}</SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="auto">Detect</SelectItem>
                  <SelectItem value="true">Yes</SelectItem>
                  <SelectItem value="false">Filesystem only</SelectItem>
                </SelectContent>
              </Select>
            </Field>
            <Field label="Max running" htmlFor="svc-max" hint="0 = no cap">
              <Input id="svc-max" inputMode="numeric" value={maxRunning} onChange={(e) => setMaxRunning(e.target.value.replace(/[^0-9]/g, ""))} />
            </Field>
          </div>
          {!envBacked && (
            <Field
              label="API key"
              htmlFor="svc-key"
              hint={service?.apiKeySet ? `Stored ${service.apiKeyHint ?? ""}. Leave empty to keep it.` : "Sent as X-API-Key. Never shown again."}
            >
              <Input id="svc-key" type="password" autoComplete="off" value={apiKey} onChange={(e) => setApiKey(e.target.value)} placeholder={service?.apiKeySet ? "••••••••" : ""} />
            </Field>
          )}
          <div className="flex flex-col gap-2 border-t-[0.5px] border-border-1 pt-3">
            <div className="flex items-center justify-between gap-2">
              <div className="flex flex-col gap-0.5">
                <span className="text-caption font-medium text-foreground">Size ladder override</span>
                <span className="text-micro text-muted-foreground-3">
                  {sizes.length === 0 ? "Inherits deployment sizes." : "Overrides deployment sizes on this service."}
                </span>
              </div>
              <Button type="button" variant="outline" size="sm" onClick={addSize}>
                <Plus />
                Add size
              </Button>
            </div>
            {sizes.length > 0 && (
              <div className="flex flex-col gap-2">
                {sizes.map((row, idx) => (
                  <div
                    key={idx}
                    data-slot="cloud-service-size-editor"
                    className="grid grid-cols-2 gap-2 rounded-[6px] border-[0.5px] border-border-1 bg-section/40 p-2.5 sm:grid-cols-[1fr_1fr_64px_84px_84px_auto]"
                  >
                    <label className="flex flex-col gap-1">
                      <span className="text-[10px] text-muted-foreground-3">ID</span>
                      <Input
                        aria-label={`Size ${idx + 1} ID`}
                        value={row.id}
                        onChange={(e) => updateSize(idx, { id: e.target.value })}
                        placeholder="large"
                        className="font-mono text-caption"
                      />
                    </label>
                    <label className="flex flex-col gap-1">
                      <span className="text-[10px] text-muted-foreground-3">Label</span>
                      <Input
                        aria-label={`Size ${idx + 1} label`}
                        value={row.label}
                        onChange={(e) => updateSize(idx, { label: e.target.value })}
                        placeholder="Large"
                        className="text-caption"
                      />
                    </label>
                    <label className="flex flex-col gap-1">
                      <span className="text-[10px] text-muted-foreground-3">vCPU</span>
                      <Input
                        aria-label={`Size ${idx + 1} vCPU`}
                        inputMode="numeric"
                        value={row.vcpu}
                        onChange={(e) => updateSize(idx, { vcpu: e.target.value.replace(/[^0-9]/g, "") })}
                        placeholder="4"
                        className="font-mono text-caption"
                      />
                    </label>
                    <label className="flex flex-col gap-1">
                      <span className="text-[10px] text-muted-foreground-3">RAM MiB</span>
                      <Input
                        aria-label={`Size ${idx + 1} RAM MiB`}
                        inputMode="numeric"
                        value={row.memoryMb}
                        onChange={(e) => updateSize(idx, { memoryMb: e.target.value.replace(/[^0-9]/g, "") })}
                        placeholder="8192"
                        className="font-mono text-caption"
                      />
                    </label>
                    <label className="flex flex-col gap-1">
                      <span className="text-[10px] text-muted-foreground-3">Disk MiB</span>
                      <Input
                        aria-label={`Size ${idx + 1} Disk MiB`}
                        inputMode="numeric"
                        value={row.diskMb}
                        onChange={(e) => updateSize(idx, { diskMb: e.target.value.replace(/[^0-9]/g, "") })}
                        placeholder="40960"
                        className="font-mono text-caption"
                      />
                    </label>
                    <div className="flex items-end pb-0.5">
                      <IconButton
                        type="button"
                        variant="ghost"
                        size="icon-sm"
                        label={`Remove size ${idx + 1}`}
                        onClick={() => removeSize(idx)}
                      >
                        <X className="size-3.5" />
                      </IconButton>
                    </div>
                    <label className="col-span-full flex flex-col gap-1">
                      <span className="text-[10px] text-muted-foreground-3">Template override (optional)</span>
                      <Input
                        aria-label={`Size ${idx + 1} template`}
                        value={row.template}
                        onChange={(e) => updateSize(idx, { template: e.target.value })}
                        placeholder="Leave empty to use service template"
                        className="font-mono text-caption"
                      />
                    </label>
                  </div>
                ))}
              </div>
            )}
          </div>
          <DialogFooter>
            <Button type="button" variant="ghost" size="sm" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" variant="plate" size="sm" disabled={pending}>
              {pending && <DotGridLoader size={9} label="Saving" />}
              {service ? "Save" : "Add service"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function Field({
  label,
  htmlFor,
  hint,
  children,
}: {
  label: string;
  htmlFor: string;
  hint?: string;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <Label htmlFor={htmlFor} className="text-caption text-foreground">
        {label}
      </Label>
      {children}
      {hint && <span className="text-micro text-muted-foreground-3">{hint}</span>}
    </div>
  );
}

// ---------------------------------------------------------------------------
// Cross-workspace sandbox search
// ---------------------------------------------------------------------------

function AdminSandboxSearch(): React.JSX.Element {
  const layout = useThreadLayout();
  const [q, setQ] = React.useState("");
  const [query, setQuery] = React.useState("");
  const [openId, setOpenId] = React.useState<string | null>(null);
  React.useEffect(() => {
    const id = window.setTimeout(() => setQuery(q.trim()), 250);
    return () => window.clearTimeout(id);
  }, [q]);
  const list = useAdminCloudSandboxes({ q: query || undefined, limit: 50 });
  const rows = list.data?.sandboxes ?? [];
  const now = useNow(1000, rows.some((r) => r.state === "running"));

  return (
    <SettingsSection
      title="Sandboxes"
      description="Every workspace. Search by request ID, sandbox ID, thread or workspace."
    >
      <div ref={layout.containerRef} className="flex flex-col gap-2">
        <label className="flex h-8 items-center gap-2 rounded-[var(--radius-button)] border-[0.5px] border-border-2 bg-field-bg px-2.5 text-caption focus-within:border-border-3">
          <Search className="size-3.5 shrink-0 text-muted-foreground-3" />
          <Input
            value={q}
            onChange={(e) => setQ(e.target.value)}
            placeholder="req_…, sbx_…, TH-123, workspace"
            aria-label="Search sandboxes"
            className="h-full min-w-0 flex-1 bg-transparent font-mono text-foreground outline-none placeholder:font-sans placeholder:text-muted-foreground-3"
          />
          {list.isFetching && <DotGridLoader size={9} label="Searching" className="text-muted-foreground-2" />}
        </label>
        <SettingsCard>
          {list.isLoading ? (
            Array.from({ length: 4 }, (_, i) => <AdminSandboxRowSkeleton key={i} />)
          ) : rows.length === 0 ? (
            <p className="px-4 py-5 text-center text-caption text-muted-foreground-2">
              {query ? "No sandbox matches." : "No sandboxes yet."}
            </p>
          ) : (
            rows.map((sb) => <AdminSandboxRow key={sb.id} sandbox={sb} now={now} onOpen={() => setOpenId(sb.id)} />)
          )}
        </SettingsCard>
      </div>
      {openId && <AdminSandboxSheet id={openId} onClose={() => setOpenId(null)} presentation={layout.mode} now={now} />}
    </SettingsSection>
  );
}

function AdminSandboxRow({
  sandbox: sb,
  now,
  onOpen,
}: {
  sandbox: CloudSandbox;
  now: number;
  onOpen: () => void;
}): React.JSX.Element {
  return (
    <Button variant="ghost"
      type="button"
      onClick={onOpen}
      data-slot="admin-cloud-sandbox-row"
      className="grid h-10 w-full cursor-pointer grid-cols-[96px_minmax(0,1fr)_88px] items-center gap-3 px-4 text-left text-caption outline-none transition-colors duration-100 hover:bg-row-hover focus-visible:bg-row-active md:grid-cols-[96px_minmax(0,1fr)_140px_120px_72px_64px_minmax(0,180px)]"
    >
      <CloudStateLabel sandbox={sb} />
      <span className="flex min-w-0 items-center gap-1.5">
        {sb.thread?.code && <span className="shrink-0 font-mono text-micro text-muted-foreground-2">{sb.thread.code}</span>}
        <span className="min-w-0 truncate text-foreground/90">
          {sb.kind === "prebuild" ? `Snapshot build${sb.projectName ? ` · ${sb.projectName}` : ""}` : sb.thread?.title || "—"}
        </span>
      </span>
      <span className="truncate text-muted-foreground-2 max-md:hidden">{sb.workspaceId ?? "—"}</span>
      <span className="truncate text-muted-foreground-2 max-md:hidden">{cloudServiceLabel(sb)}</span>
      <span className="text-right text-muted-foreground-1 tabular-nums max-md:hidden">{formatCloudRunTime(cloudRunMs(sb, now))}</span>
      <span className="text-right text-muted-foreground-1 tabular-nums max-md:hidden">{formatCloudCost(sb.costMicros)}</span>
      <span className="min-w-0 truncate text-right font-mono text-micro text-muted-foreground-2 md:text-left" title={sb.requestId}>
        {sb.requestId || formatCloudStarted(sb.requestedAt, now)}
      </span>
    </Button>
  );
}

function AdminSandboxRowSkeleton(): React.JSX.Element {
  return (
    <div aria-hidden className="flex h-10 items-center gap-3 px-4">
      <Skeleton className="h-3 w-16 rounded-[3px]" />
      <Skeleton className="h-3 w-48 rounded-[3px]" />
      <span className="flex-1" />
      <Skeleton className="h-3 w-24 rounded-[3px]" />
    </div>
  );
}

function AdminSandboxSheet({
  id,
  onClose,
  presentation,
  now,
}: {
  id: string;
  onClose: () => void;
  presentation: "docked" | "overlay" | "fullscreen";
  now: number;
}): React.JSX.Element {
  const q = useAdminCloudSandbox(id);
  return (
    <SideSheet label="Sandbox" onClose={onClose} presentation={presentation === "docked" ? "overlay" : presentation} defaultWidth={520}>
      {q.data ? (
        <CloudSandboxDetailView detail={q.data} now={now} />
      ) : q.isError ? (
        <>
          <SideSheetHeader className="items-center">
            <SideSheetBack />
            <span className="flex-1 text-label font-medium">Sandbox not found</span>
            <SideSheetClose />
          </SideSheetHeader>
          <SideSheetBody>
            <p className="py-10 text-center text-caption text-muted-foreground-2">{q.error?.message}</p>
          </SideSheetBody>
        </>
      ) : (
        <CloudSandboxDetailSkeleton />
      )}
    </SideSheet>
  );
}
