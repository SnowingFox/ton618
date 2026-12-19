import * as React from "react";
import { ArrowDown, ArrowUp, MoreHorizontal, Pencil, Plus, Search, Trash2, X } from "lucide-react";
import {
  GalaxiaApiError,
  useAdminCloudSandbox,
  useAdminCloudSandboxes,
  useCloudServices,
  useCreateCloudService,
  useDeleteCloudService,
  useReorderCloudServices,
  useTestCloudService,
  useUpdateCloudService,
  type CloudSandbox,
  type CloudService,
  type CloudServiceInput,
  type CloudServiceTestResult,
} from "@galaxia/core";
import {
  Button,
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
} from "@galaxia/ui";
import { formatRelativeTimeAgo } from "../common/format";
import {
  cloudServiceLabel,
  formatCloudCost,
  formatCloudRunTime,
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
    overview.error instanceof GalaxiaApiError && (overview.error.status === 403 || overview.error.status === 401);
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
        description="Creates try enabled, healthy services in priority order and fail over on errors. A sandbox stays on the service it started on."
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
              <ProviderGroup key={p.id} label={p.label} services={p.services} onEdit={setEditing} />
            ))}
          </div>
        )}
      </SettingsSection>

      <AdminSandboxSearch />

      <ServiceDialog
        key={editing === "new" ? "new" : (editing?.id ?? "none")}
        service={editing === "new" ? null : editing}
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

function ProviderGroup({
  label,
  services,
  onEdit,
}: {
  label: string;
  services: CloudService[];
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
  first,
  last,
  reordering,
  onUp,
  onDown,
  onEdit,
}: {
  service: CloudService;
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
  const [result, setResult] = React.useState<CloudServiceTestResult | null>(null);
  const health = HEALTH[svc.enabled ? svc.health : "disabled"] ?? HEALTH.unknown!;
  const endpoint = svc.e2b?.apiUrl || (svc.e2b?.domain ? `api.${svc.e2b.domain}` : "");
  const envBacked = svc.source === "env";
  const runTest = () =>
    test.mutate(
      { id: svc.id },
      {
        onSuccess: (r) => {
          setResult(r);
          if (r.ok) toast.success(`${svc.name} answered in ${r.latencyMs} ms`);
        },
        onError: (e) => toast.error(e.message),
      },
    );

  return (
    <div data-slot="cloud-service-row" data-health={svc.health} className="flex flex-col">
      <div className="flex min-h-14 items-center gap-3 px-4 py-2.5">
        <span className="flex flex-col items-center gap-0.5">
          <button
            type="button"
            aria-label={`Move ${svc.name} up`}
            disabled={first || reordering}
            onClick={onUp}
            className="inline-flex size-4 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 hover:text-foreground disabled:cursor-default disabled:opacity-30"
          >
            <ArrowUp className="size-3" />
          </button>
          <button
            type="button"
            aria-label={`Move ${svc.name} down`}
            disabled={last || reordering}
            onClick={onDown}
            className="inline-flex size-4 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 hover:text-foreground disabled:cursor-default disabled:opacity-30"
          >
            <ArrowDown className="size-3" />
          </button>
        </span>
        <span className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="flex min-w-0 items-center gap-2 text-label">
            <span className="truncate font-medium text-foreground">{svc.name}</span>
            {envBacked && <span className="shrink-0 text-micro text-muted-foreground-3">from env</span>}
            <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">priority {svc.priority + 1}</span>
          </span>
          <span className="flex min-w-0 items-center gap-1.5 text-caption text-muted-foreground-2">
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
          {endpoint && <span className="truncate font-mono text-[11px] text-muted-foreground-3">{endpoint}</span>}
        </span>
        <span className="hidden w-24 shrink-0 text-right text-caption text-muted-foreground-1 tabular-nums sm:block">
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
          disabled={update.isPending}
          onCheckedChange={(checked) =>
            update.mutate({ id: svc.id, patch: { enabled: Boolean(checked) } }, { onError: (e) => toast.error(e.message) })
          }
        />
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
          {result.requestId && (
            <span className="ml-auto inline-flex items-center gap-1 text-muted-foreground-2">
              Request <CopyableId value={result.requestId} label="Request ID" iconAlways />
            </span>
          )}
          <button
            type="button"
            aria-label="Hide test result"
            onClick={() => setResult(null)}
            className="inline-flex size-5 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 hover:text-foreground"
          >
            <X className="size-3" />
          </button>
        </div>
      )}
    </div>
  );
}

function ServiceRowSkeleton(): React.JSX.Element {
  return (
    <div aria-hidden className="flex min-h-14 items-center gap-3 px-4 py-2.5">
      <Skeleton className="h-6 w-3 rounded-[3px]" />
      <span className="flex flex-1 flex-col gap-1.5">
        <Skeleton className="h-3.5 w-32 rounded-[3px]" />
        <Skeleton className="h-3 w-56 rounded-[3px]" />
      </span>
      <Skeleton className="h-3 w-16 rounded-[3px]" />
      <Skeleton className="h-7 w-12 rounded-[4px]" />
      <Skeleton className="h-4 w-7 rounded-full" />
    </div>
  );
}

/** Add or edit a service. The API key is write-only: leave it empty to keep the stored key. */
function ServiceDialog({
  service,
  open,
  onOpenChange,
}: {
  service: CloudService | null;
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
  const [memory, setMemory] = React.useState<"auto" | "true" | "false">(service?.e2b?.memorySnapshots ?? "auto");
  const [apiKey, setApiKey] = React.useState("");
  const [maxRunning, setMaxRunning] = React.useState(String(service?.maxRunning ?? 0));
  const pending = create.isPending || update.isPending;

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!name.trim()) {
      toast.error("Give the service a name");
      return;
    }
    const input: CloudServiceInput = {
      name: name.trim(),
      maxRunning: Math.max(0, Number(maxRunning) || 0),
    };
    if (!envBacked) {
      input.provider = "e2b";
      input.e2b = {
        apiUrl: apiUrl.trim() || undefined,
        sandboxUrl: sandboxUrl.trim() || undefined,
        domain: domain.trim() || undefined,
        memorySnapshots: memory,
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
      <DialogContent className="flat-overlay sm:max-w-[480px]">
        <form onSubmit={submit} className="flex flex-col gap-4">
          <DialogHeader>
            <DialogTitle>{service ? `Edit ${service.name}` : "Add an E2B service"}</DialogTitle>
            <DialogDescription>
              {envBacked
                ? "Endpoint and key come from the server's E2B_* environment."
                : "Any E2B-compatible endpoint. Same settings as the official E2B SDKs."}
            </DialogDescription>
          </DialogHeader>
          <Field label="Name" htmlFor="svc-name">
            <Input id="svc-name" value={name} onChange={(e) => setName(e.target.value)} placeholder="us-east" />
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
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field label="Memory snapshots" htmlFor="svc-mem">
              <Select value={memory} onValueChange={(v) => v && setMemory(v as typeof memory)} disabled={envBacked}>
                <SelectTrigger id="svc-mem" size="sm">
                  <SelectValue />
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
          <input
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
    <button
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
    </button>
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
