import * as React from "react";
import { useLedger, type LedgerEntry } from "@ton618/core";
import { ModelName, SettingsSection, cn } from "@ton618/ui";
import { formatTimestamp, ledgerAmount, ledgerTypeLabel } from "../admin/admin-format";
import { AdminTable, CellLink, LoadMoreFooter, useCursorRows, type AdminColumn } from "../admin/admin-shared";

function whatFor(entry: LedgerEntry): React.ReactNode {
  if (entry.entryType === "model_usage" && entry.modelKey) return <ModelName name={entry.modelKey} size={12} />;
  return entry.description || ledgerTypeLabel(entry.entryType);
}

const COLUMNS: AdminColumn<LedgerEntry>[] = [
  { key: "time", header: "Time", className: "w-[124px] text-muted-foreground-2 tabular-nums", cell: (e) => formatTimestamp(e.createdAt) },
  {
    key: "what",
    header: "What",
    cell: (e) => (e.threadId ? <CellLink to={`/threads/${e.threadId}`}>{whatFor(e)}</CellLink> : <span className="text-foreground">{whatFor(e)}</span>),
  },
  {
    key: "amount",
    header: "Amount",
    className: "w-[104px] text-right tabular-nums",
    cell: (e) => {
      const { text, tone } = ledgerAmount(e);
      return <span className={cn(tone === "credit" ? "text-success" : tone === "debit" ? "text-foreground" : "text-muted-foreground-2")}>{text}</span>;
    },
  },
];

/** Every payment and charge, newest first. */
export function BillingHistory({ action }: { action?: React.ReactNode }): React.JSX.Element {
  const query = useLedger();
  const { rows, footer } = useCursorRows(query);
  return (
    <SettingsSection title="History" action={action}>
      <div className="max-md:-mx-4">
        <AdminTable
          columns={COLUMNS}
          rows={rows}
          rowKey={(e) => String(e.id)}
          loading={query.isLoading}
          error={query.error}
          skeletonRows={4}
          empty="Nothing yet"
          minWidth={340}
          footer={<LoadMoreFooter noun="entries" {...footer} />}
        />
      </div>
    </SettingsSection>
  );
}
