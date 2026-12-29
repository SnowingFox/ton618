import * as React from "react";
import { useAuditLog, type AuditLogEntry } from "@ton618/core";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@ton618/ui";
import { formatTimestamp } from "./admin-format";
import { AdminTable, IdText, LoadMoreFooter, SeverityDot, useCursorRows, type AdminColumn } from "./admin-shared";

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

/** What was allowed and denied in the organization. In Admin and in Settings. */
export function AuditLogSection({ title = "Audit log" }: { title?: React.ReactNode }): React.JSX.Element {
  const [action, setAction] = React.useState("");
  const query = useAuditLog({ action: action || undefined });
  const { rows, footer } = useCursorRows(query);
  return (
    <AdminTable
      title={title}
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
