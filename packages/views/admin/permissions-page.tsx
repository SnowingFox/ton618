import * as React from "react";
import { Plus, RefreshCw, Trash2 } from "lucide-react";
import type {
  AuditLogEntry,
  ConnectorAccount,
  ConnectorInfo,
  CreateGrantInput,
  GrantAction,
  PermissionGrant,
} from "@ton618/core";
import {
  useAuditLog,
  useCheckGrant,
  useCreateGrant,
  useDeleteGrant,
  useDiscoverPermissionConnector,
  useGrants,
  usePermissionConnectors,
  type CheckGrantResult,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DotGridLoader,
  Input,
  Label,
  ProviderLogo,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Skeleton,
  TextShimmer,
  cn,
  toast,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import { formatDate, formatTimestamp } from "./admin-format";
import {
  AdminCard,
  AdminPageHeader,
  AdminTable,
  IdText,
  LoadMoreFooter,
  Pill,
  SeverityDot,
  useCursorRows,
  type AdminColumn,
} from "./admin-shared";

const PRINCIPAL_TYPES: readonly PermissionGrant["principalType"][] = [
  "workspace",
  "user",
  "project",
  "machine",
  "thread",
  "api_key",
];

const ACTIONS: readonly GrantAction[] = ["read", "write", "admin"];

const CONNECTOR_NAMES: Record<string, string> = { github: "GitHub", lark: "Lark" };

function connectorName(id: string): string {
  return CONNECTOR_NAMES[id] ?? id.charAt(0).toUpperCase() + id.slice(1);
}

const PRINCIPAL_LABEL: Record<PermissionGrant["principalType"], string> = {
  workspace: "Workspace",
  user: "User",
  project: "Project",
  machine: "Machine",
  thread: "Thread",
  api_key: "API key",
};

function ConnectorLogo({ id, size = 14 }: { id: string; size?: number }): React.JSX.Element {
  if (id === "lark") {
    return (
      <span
        className="grid shrink-0 place-items-center rounded-[4px] bg-foreground text-[9px] font-semibold text-background"
        style={{ width: size, height: size }}
      >
        L
      </span>
    );
  }
  return <ProviderLogo provider={id} size={size} className="shrink-0" />;
}

function accountTone(status: ConnectorAccount["status"]): "credit" | "warn" | "neutral" {
  return status === "connected" ? "credit" : status === "needs_reconnect" ? "warn" : "neutral";
}

// ---------------------------------------------------------------------------
// Connectors
// ---------------------------------------------------------------------------

function ConnectorCard({ connector }: { connector: ConnectorInfo }): React.JSX.Element {
  const discover = useDiscoverPermissionConnector();
  const accounts = (connector.accounts ?? [])
    .slice()
    .sort((a, b) => Date.parse(a.createdAt) - Date.parse(b.createdAt) || a.id.localeCompare(b.id));
  return (
    <section className="flex min-w-0 flex-col overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
      <div className="flex min-h-11 items-center justify-between gap-3 px-4 py-2">
        <div className="flex min-w-0 items-center gap-2">
          <ConnectorLogo id={connector.id} />
          <h3 className="text-label font-medium text-foreground">{connector.name}</h3>
          <span className="truncate font-mono text-[11px] text-muted-foreground-2">{connector.resourceHint}</span>
        </div>
        <Button
          type="button"
          variant="ghost"
          size="xs"
          disabled={discover.isPending}
          onClick={() =>
            discover.mutate(connector.id, {
              onSuccess: (found) =>
                toast.success(`${connector.name}: ${found.length} ${found.length === 1 ? "account" : "accounts"} found`),
              onError: (err) => toast.error(err.message),
            })
          }
        >
          {discover.isPending ? (
            <>
              <DotGridLoader size={10} />
              <TextShimmer tone="tertiary">Discovering</TextShimmer>
            </>
          ) : (
            <>
              <RefreshCw className="size-3" />
              Discover
            </>
          )}
        </Button>
      </div>
      {accounts.length === 0 ? (
        <div className="border-t-[0.5px] border-border-1 px-4 py-6 text-center text-caption text-muted-foreground-2">
          No accounts connected. Discover looks for credentials on this host.
        </div>
      ) : (
        <div className="flex flex-col divide-y-[0.5px] divide-border-1 border-t-[0.5px] border-border-1">
          {accounts.map((acct) => (
            <div key={acct.id} className="flex min-h-12 items-center gap-3 px-4 py-2">
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="flex min-w-0 items-center gap-2 text-caption">
                  <span className="truncate font-medium text-foreground">{acct.accountLabel || acct.id}</span>
                  <Pill tone={accountTone(acct.status)}>{acct.status.replace("_", " ")}</Pill>
                </span>
                <span className="truncate text-micro text-muted-foreground-2">
                  {acct.source}
                  {acct.lastCheckedAt ? ` · checked ${formatRelativeTimeAgo(acct.lastCheckedAt)}` : ""}
                </span>
              </div>
              <div className="flex max-w-[50%] flex-wrap justify-end gap-1">
                {(acct.scopes ?? []).slice(0, 4).map((scope) => (
                  <Pill key={scope} className="font-mono">
                    {scope}
                  </Pill>
                ))}
                {(acct.scopes ?? []).length > 4 && (
                  <Pill title={acct.scopes.join(", ")}>+{acct.scopes.length - 4}</Pill>
                )}
              </div>
            </div>
          ))}
        </div>
      )}
    </section>
  );
}

function ConnectorSkeleton(): React.JSX.Element {
  return (
    <section className="flex min-w-0 flex-col overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card" aria-hidden="true">
      <div className="flex min-h-11 items-center justify-between gap-3 px-4 py-2">
        <Skeleton className="h-4 w-40" />
        <Skeleton className="h-6 w-20" />
      </div>
      {[0, 1].map((i) => (
        <div key={i} className="flex min-h-12 items-center gap-3 border-t-[0.5px] border-border-1 px-4 py-2">
          <div className="flex flex-1 flex-col gap-1">
            <Skeleton className="h-3.5 w-36" />
            <Skeleton className="h-3 w-24" />
          </div>
          <Skeleton className="h-5 w-24 rounded-full" />
        </div>
      ))}
    </section>
  );
}

// ---------------------------------------------------------------------------
// Grants
// ---------------------------------------------------------------------------

function CreateGrantDialog({
  open,
  onOpenChange,
  connectors,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  connectors: readonly ConnectorInfo[];
}): React.JSX.Element {
  const createGrant = useCreateGrant();
  const [connector, setConnector] = React.useState<string>("");
  const [accountId, setAccountId] = React.useState<string>("");
  const [principalType, setPrincipalType] = React.useState<PermissionGrant["principalType"]>("workspace");
  const [principalId, setPrincipalId] = React.useState("");
  const [resource, setResource] = React.useState("");
  const [actions, setActions] = React.useState<GrantAction[]>(["read"]);
  const [expires, setExpires] = React.useState("");

  React.useEffect(() => {
    if (!open) return;
    setConnector(connectors[0]?.id ?? "");
    setAccountId("");
    setPrincipalType("workspace");
    setPrincipalId("");
    setResource("");
    setActions(["read"]);
    setExpires("");
  }, [open, connectors]);

  const info = connectors.find((c) => c.id === connector);
  const expiresDays = expires.trim() === "" ? undefined : Number(expires);
  const expiresInvalid = expiresDays !== undefined && (!Number.isInteger(expiresDays) || expiresDays <= 0);
  const needsPrincipalId = principalType !== "workspace";
  const valid = Boolean(connector) && actions.length > 0 && !expiresInvalid && (!needsPrincipalId || principalId.trim() !== "");

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!valid) return;
    const input: CreateGrantInput = {
      connector,
      accountId: accountId || undefined,
      principalType,
      principalId: needsPrincipalId ? principalId.trim() : undefined,
      resource: resource.trim() || undefined,
      actions,
      expiresInDays: expiresDays,
    };
    createGrant.mutate(input, {
      onSuccess: () => {
        toast.success("Grant created");
        onOpenChange(false);
      },
      onError: (err) => toast.error(err.message),
    });
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <form onSubmit={submit} className="flex flex-col gap-4">
          <DialogHeader>
            <DialogTitle>Create grant</DialogTitle>
            <DialogDescription>
              Let a principal use a connector account for a resource. Machines get short-lived credentials only through grants.
            </DialogDescription>
          </DialogHeader>

          <div className="grid grid-cols-2 gap-3">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="grant-connector">Connector</Label>
              <Select
                value={connector}
                onValueChange={(v) => {
                  if (!v) return;
                  setConnector(v as string);
                  setAccountId("");
                }}
              >
                <SelectTrigger id="grant-connector" className="w-full">
                  <SelectValue>{info?.name ?? "Choose"}</SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {connectors.map((c) => (
                    <SelectItem key={c.id} value={c.id}>
                      {c.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="grant-account">Account</Label>
              <Select value={accountId || "any"} onValueChange={(v) => setAccountId(!v || v === "any" ? "" : (v as string))}>
                <SelectTrigger id="grant-account" className="w-full">
                  <SelectValue>
                    {accountId ? ((info?.accounts ?? []).find((a) => a.id === accountId)?.accountLabel ?? accountId) : "Any account"}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="any">Any account</SelectItem>
                  {(info?.accounts ?? []).map((a) => (
                    <SelectItem key={a.id} value={a.id}>
                      {a.accountLabel || a.id}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </div>

          <div className="grid grid-cols-2 gap-3">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="grant-principal-type">Principal</Label>
              <Select
                value={principalType}
                onValueChange={(v) => {
                  if (v) setPrincipalType(v as PermissionGrant["principalType"]);
                }}
              >
                <SelectTrigger id="grant-principal-type" className="w-full">
                  <SelectValue>{PRINCIPAL_LABEL[principalType]}</SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {PRINCIPAL_TYPES.map((t) => (
                    <SelectItem key={t} value={t}>
                      {PRINCIPAL_LABEL[t]}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="grant-principal-id">{needsPrincipalId ? `${PRINCIPAL_LABEL[principalType]} id` : "Applies to"}</Label>
              <Input
                id="grant-principal-id"
                value={needsPrincipalId ? principalId : ""}
                disabled={!needsPrincipalId}
                onChange={(e) => setPrincipalId(e.target.value)}
                placeholder={needsPrincipalId ? "id or *" : "Everyone in the workspace"}
                className="font-mono"
              />
            </div>
          </div>

          <div className="flex flex-col gap-1.5">
            <Label htmlFor="grant-resource">Resource</Label>
            <Input
              id="grant-resource"
              value={resource}
              onChange={(e) => setResource(e.target.value)}
              placeholder={info?.resourceHint ? `${info.resourceHint} (empty = *)` : "* (everything)"}
              className="font-mono"
            />
          </div>

          <div className="grid grid-cols-2 gap-3">
            <div className="flex flex-col gap-1.5">
              <Label>Actions</Label>
              <div className="flex h-[var(--h-control-base)] items-center gap-1">
                {ACTIONS.map((a) => {
                  const on = actions.includes(a);
                  return (
                    <Button variant="ghost"
                      key={a}
                      type="button"
                      aria-pressed={on}
                      onClick={() => setActions((prev) => (on ? prev.filter((x) => x !== a) : ACTIONS.filter((x) => x === a || prev.includes(x))))}
                      className={cn(
                        "h-7 flex-1 cursor-pointer rounded-md border-[0.5px] text-caption font-medium transition-colors",
                        on ? "border-ring bg-secondary text-foreground" : "border-border-2 text-muted-foreground-1 hover:bg-secondary/60",
                      )}
                    >
                      {a}
                    </Button>
                  );
                })}
              </div>
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="grant-expires">Expires in (days)</Label>
              <Input
                id="grant-expires"
                inputMode="numeric"
                value={expires}
                onChange={(e) => setExpires(e.target.value)}
                placeholder="Never"
                aria-invalid={expiresInvalid}
                className="tabular-nums"
              />
            </div>
          </div>

          <DialogFooter>
            <Button type="button" variant="ghost" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button variant="plate" type="submit" disabled={!valid || createGrant.isPending}>
              {createGrant.isPending ? "Creating…" : "Create grant"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function DeleteGrantButton({ grant }: { grant: PermissionGrant }): React.JSX.Element {
  const deleteGrant = useDeleteGrant();
  const [confirm, setConfirm] = React.useState(false);
  React.useEffect(() => {
    if (!confirm) return;
    const t = window.setTimeout(() => setConfirm(false), 3000);
    return () => window.clearTimeout(t);
  }, [confirm]);
  return (
    <Button
      type="button"
      variant={confirm ? "destructive" : "ghost"}
      size={confirm ? "xs" : "icon-xs"}
      aria-label={confirm ? "Confirm delete" : "Delete grant"}
      disabled={deleteGrant.isPending}
      onClick={(e) => {
        e.stopPropagation();
        if (!confirm) {
          setConfirm(true);
          return;
        }
        deleteGrant.mutate(grant.id, {
          onSuccess: () => toast.success("Grant deleted"),
          onError: (err) => toast.error(err.message),
        });
      }}
    >
      {confirm ? "Delete" : <Trash2 className="size-3.5" />}
    </Button>
  );
}

const GRANT_COLUMNS: AdminColumn<PermissionGrant>[] = [
  {
    key: "connector",
    header: "Connector",
    className: "w-[120px]",
    cell: (g) => (
      <span className="inline-flex items-center gap-1.5 text-foreground">
        <ConnectorLogo id={g.connector} size={12} />
        <span>{connectorName(g.connector)}</span>
      </span>
    ),
  },
  {
    key: "principal",
    header: "Principal",
    className: "w-[200px]",
    cell: (g) => (
      <span className="inline-flex min-w-0 items-center gap-1.5">
        <span className="text-muted-foreground-1">{PRINCIPAL_LABEL[g.principalType] ?? g.principalType}</span>
        {g.principalType !== "workspace" && <IdText id={g.principalId} />}
      </span>
    ),
  },
  {
    key: "resource",
    header: "Resource",
    cell: (g) => (
      <span className="font-mono text-[11px] text-foreground" title={g.resource}>
        {g.resource || "*"}
      </span>
    ),
  },
  {
    key: "actions",
    header: "Actions",
    className: "w-[168px]",
    skeleton: "w-24",
    cell: (g) => (
      <span className="inline-flex gap-1">
        {(g.actions ?? []).map((a) => (
          <Pill key={a} tone={a === "admin" ? "warn" : "neutral"}>
            {a}
          </Pill>
        ))}
      </span>
    ),
  },
  {
    key: "expires",
    header: "Expires",
    className: "w-[112px] text-muted-foreground-2 tabular-nums",
    cell: (g) => {
      if (!g.expiresAt) return "Never";
      const expired = Date.parse(g.expiresAt) < Date.now();
      return <span className={expired ? "text-destructive" : undefined}>{expired ? "Expired" : formatDate(g.expiresAt)}</span>;
    },
  },
  {
    key: "delete",
    header: <span className="sr-only">Delete</span>,
    className: "w-[76px] text-right",
    skeleton: "w-6",
    cell: (g) => <DeleteGrantButton grant={g} />,
  },
];

// ---------------------------------------------------------------------------
// Check access
// ---------------------------------------------------------------------------

function CheckAccessCard({ connectors }: { connectors: readonly ConnectorInfo[] }): React.JSX.Element {
  const check = useCheckGrant();
  const [connector, setConnector] = React.useState<string>("");
  const [principalType, setPrincipalType] = React.useState<PermissionGrant["principalType"]>("machine");
  const [principalId, setPrincipalId] = React.useState("");
  const [resource, setResource] = React.useState("");
  const [action, setAction] = React.useState<GrantAction>("read");
  const [result, setResult] = React.useState<(CheckGrantResult & { asked: string }) | null>(null);

  React.useEffect(() => {
    if (!connector && connectors[0]) setConnector(connectors[0].id);
  }, [connector, connectors]);
  const info = connectors.find((c) => c.id === connector);
  const valid = Boolean(connector) && resource.trim() !== "" && principalId.trim() !== "";

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!valid) return;
    const asked = `${PRINCIPAL_LABEL[principalType]} ${principalId.trim()} · ${action} ${resource.trim()}`;
    check.mutate(
      { connector, resource: resource.trim(), action, principalType, principalId: principalId.trim() },
      {
        onSuccess: (res) => setResult({ ...res, asked }),
        onError: (err) => toast.error(err.message),
      },
    );
  };

  return (
    <AdminCard title="Check access" aside="Dry run; nothing is minted">
      <form onSubmit={submit} className="flex flex-col gap-3">
        <div className="grid grid-cols-1 gap-2 @2xl:grid-cols-[120px_120px_minmax(0,1fr)_minmax(0,1.4fr)_96px_auto]">
          <Select value={connector} onValueChange={(v) => v && setConnector(v as string)}>
            <SelectTrigger size="sm" className="w-full" aria-label="Connector">
              <SelectValue>{info?.name ?? "Connector"}</SelectValue>
            </SelectTrigger>
            <SelectContent>
              {connectors.map((c) => (
                <SelectItem key={c.id} value={c.id}>
                  {c.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <Select value={principalType} onValueChange={(v) => v && setPrincipalType(v as PermissionGrant["principalType"])}>
            <SelectTrigger size="sm" className="w-full" aria-label="Principal type">
              <SelectValue>{PRINCIPAL_LABEL[principalType]}</SelectValue>
            </SelectTrigger>
            <SelectContent>
              {PRINCIPAL_TYPES.map((t) => (
                <SelectItem key={t} value={t}>
                  {PRINCIPAL_LABEL[t]}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <Input
            aria-label="Principal id"
            value={principalId}
            onChange={(e) => setPrincipalId(e.target.value)}
            placeholder="Principal id"
            className="h-[var(--h-control-sm)] font-mono"
          />
          <Input
            aria-label="Resource"
            value={resource}
            onChange={(e) => setResource(e.target.value)}
            placeholder={info?.resourceHint ?? "resource"}
            className="h-[var(--h-control-sm)] font-mono"
          />
          <Select value={action} onValueChange={(v) => v && setAction(v as GrantAction)}>
            <SelectTrigger size="sm" className="w-full" aria-label="Action">
              <SelectValue>{action}</SelectValue>
            </SelectTrigger>
            <SelectContent>
              {ACTIONS.map((a) => (
                <SelectItem key={a} value={a}>
                  {a}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <Button type="submit" size="sm" variant="outline" disabled={!valid || check.isPending}>
            Check
          </Button>
        </div>
        <div className="flex h-5 min-w-0 items-center gap-2 text-caption">
          {check.isPending ? (
            <>
              <DotGridLoader size={10} className="text-muted-foreground-2" />
              <TextShimmer tone="tertiary">Checking</TextShimmer>
            </>
          ) : result ? (
            <>
              <Pill tone={result.allowed ? "credit" : "danger"}>{result.allowed ? "Allowed" : "Denied"}</Pill>
              <span className="truncate text-muted-foreground-1" title={result.reason}>
                {result.reason}
              </span>
              <span className="ml-auto hidden truncate text-micro text-muted-foreground-3 @2xl:block">{result.asked}</span>
            </>
          ) : (
            <span className="text-muted-foreground-3">Pick a principal and a resource to see whether a grant covers it.</span>
          )}
        </div>
      </form>
    </AdminCard>
  );
}

// ---------------------------------------------------------------------------
// Audit log
// ---------------------------------------------------------------------------

const AUDIT_ACTIONS: readonly { id: string; label: string }[] = [
  { id: "", label: "All actions" },
  { id: "grant.create", label: "grant.create" },
  { id: "grant.delete", label: "grant.delete" },
  { id: "credential.mint", label: "credential.mint" },
  { id: "credential.deny", label: "credential.deny" },
  { id: "api_key.create", label: "api_key.create" },
  { id: "api_key.revoke", label: "api_key.revoke" },
  { id: "node.pair", label: "node.pair" },
  { id: "node.revoke", label: "node.revoke" },
  { id: "billing.topup", label: "billing.topup" },
  { id: "billing.plan_change", label: "billing.plan_change" },
  { id: "machine.delete", label: "machine.delete" },
];

const AUDIT_COLUMNS: AdminColumn<AuditLogEntry>[] = [
  {
    key: "time",
    header: "Time",
    className: "w-[132px] text-muted-foreground-2 tabular-nums",
    cell: (a) => formatTimestamp(a.time),
  },
  {
    key: "actor",
    header: "Actor",
    className: "w-[176px]",
    cell: (a) => (
      <span className="inline-flex min-w-0 items-center gap-1.5">
        <span className="text-muted-foreground-1">{a.actorKind}</span>
        <IdText id={a.actorId} />
      </span>
    ),
  },
  {
    key: "action",
    header: "Action",
    className: "w-[168px]",
    cell: (a) => <span className="font-mono text-[11px] text-foreground">{a.action}</span>,
  },
  {
    key: "resource",
    header: "Resource",
    cell: (a) => (
      <span className="font-mono text-[11px] text-muted-foreground-1" title={a.resource}>
        {a.resource || "—"}
      </span>
    ),
  },
  {
    key: "outcome",
    header: "Outcome",
    className: "w-[100px]",
    skeleton: "w-14",
    cell: (a) => (
      <span className="inline-flex items-center gap-1.5">
        <SeverityDot severity={a.outcome === "allowed" ? "info" : a.outcome === "denied" ? "denied" : "warn"} />
        <span className={a.outcome === "allowed" ? "text-foreground" : a.outcome === "denied" ? "text-destructive" : "text-warning-fg"}>
          {a.outcome}
        </span>
      </span>
    ),
  },
];

function AuditLogSection(): React.JSX.Element {
  const [action, setAction] = React.useState("");
  const query = useAuditLog({ action: action || undefined });
  const { rows, footer } = useCursorRows(query);
  return (
    <AdminTable
      title="Audit log"
      actions={
        <Select value={action || "all"} onValueChange={(v) => setAction(!v || v === "all" ? "" : (v as string))}>
          <SelectTrigger size="sm" className="w-44" aria-label="Action filter">
            <SelectValue>{action || "All actions"}</SelectValue>
          </SelectTrigger>
          <SelectContent>
            {AUDIT_ACTIONS.map((a) => (
              <SelectItem key={a.id || "all"} value={a.id || "all"}>
                {a.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      }
      columns={AUDIT_COLUMNS}
      rows={rows}
      rowKey={(a) => String(a.id)}
      loading={query.isLoading}
      error={query.error}
      skeletonRows={8}
      empty={action ? `No ${action} entries.` : "No audited actions yet."}
      minWidth={820}
      footer={<LoadMoreFooter noun="entries" {...footer} />}
    />
  );
}

// ---------------------------------------------------------------------------
// Page
// ---------------------------------------------------------------------------

export function AdminPermissionsPage(): React.JSX.Element {
  const connectorsQuery = usePermissionConnectors();
  const grantsQuery = useGrants();
  const [createOpen, setCreateOpen] = React.useState(false);
  const connectors = connectorsQuery.data ?? [];
  const grants = React.useMemo(
    () =>
      (grantsQuery.data ?? [])
        .slice()
        .sort((a, b) => Date.parse(a.createdAt) - Date.parse(b.createdAt) || a.id.localeCompare(b.id)),
    [grantsQuery.data],
  );

  return (
    <div className="flex min-w-0 flex-col gap-6">
      <AdminPageHeader
        title="Permissions"
        description="Connector accounts stay in the control plane. Grants decide who may use them, and every decision is audited."
      />

      <section className="flex flex-col gap-2.5">
        <div className="flex flex-col gap-0.5 px-0.5">
          <h2 className="text-label font-medium text-foreground">Connectors</h2>
          <p className="text-caption text-muted-foreground-2">Accounts the broker can mint short-lived credentials from.</p>
        </div>
        {connectorsQuery.isError ? (
          <span className="text-caption text-destructive">{connectorsQuery.error.message}</span>
        ) : (
          <div className="grid grid-cols-1 gap-4 @3xl:grid-cols-2">
            {connectorsQuery.isLoading
              ? [0, 1].map((i) => <ConnectorSkeleton key={i} />)
              : connectors.map((c) => <ConnectorCard key={c.id} connector={c} />)}
          </div>
        )}
      </section>

      <AdminTable
        title="Grants"
        aside={grantsQuery.data ? `${grants.length}` : undefined}
        actions={
          <Button type="button" size="xs" variant="outline" disabled={connectors.length === 0} onClick={() => setCreateOpen(true)}>
            <Plus className="size-3" />
            Create grant
          </Button>
        }
        columns={GRANT_COLUMNS}
        rows={grants}
        rowKey={(g) => g.id}
        loading={grantsQuery.isLoading}
        error={grantsQuery.error}
        skeletonRows={4}
        empty="No explicit grants. Connected GitHub accounts default to workspace read+write on repo:* until narrowed by a grant."
        minWidth={820}
      />

      <CheckAccessCard connectors={connectors} />

      <AuditLogSection />

      <CreateGrantDialog open={createOpen} onOpenChange={setCreateOpen} connectors={connectors} />
    </div>
  );
}
