import * as React from "react";
import {
  useLedger,
  type LedgerEntry,
} from "@ton618/core";
import {
  ModelName,
  cn,
} from "@ton618/ui";
import {
  LEDGER_SOURCE_LABEL,
  formatCount,
  formatTimestamp,
  ledgerAmount,
  ledgerTypeLabel,
} from "../admin/admin-format";
import {
  AdminTable,
  CellLink,
  LoadMoreFooter,
  Pill,
  useCursorRows,
  type AdminColumn,
} from "../admin/admin-shared";

// ---------------------------------------------------------------------------
// Paginated Ledger Table
// ---------------------------------------------------------------------------

function ledgerTypeTone(entry: LedgerEntry): "neutral" | "credit" | "debit" {
  if (entry.amountMicros > 0) return "credit";
  if (entry.amountMicros < 0) return "debit";
  return "neutral";
}

function ledgerDescription(entry: LedgerEntry): React.ReactNode {
  if (entry.description) return entry.description;
  if (entry.entryType === "model_usage" && entry.modelKey) {
    return <ModelName name={entry.modelKey} size={12} />;
  }
  if (entry.machineId) return `Machine ${entry.machineId.slice(0, 8)}`;
  return "—";
}

export const BILLING_LEDGER_COLUMNS: AdminColumn<LedgerEntry>[] = [
  {
    key: "time",
    header: "Time",
    className: "w-[132px] text-muted-foreground-2 tabular-nums",
    cell: (e) => formatTimestamp(e.createdAt),
  },
  {
    key: "type",
    header: "Type",
    className: "w-[128px]",
    skeleton: "w-20",
    cell: (e) => (
      <Pill tone={ledgerTypeTone(e)}>{ledgerTypeLabel(e.entryType)}</Pill>
    ),
  },
  {
    key: "description",
    header: "Description",
    cell: (e) => (
      <span className="inline-flex min-w-0 items-center gap-2">
        <span className="truncate text-foreground">{ledgerDescription(e)}</span>
        {e.threadId && (
          <CellLink
            to={`/threads/${e.threadId}`}
            className="shrink-0 text-micro text-muted-foreground-2"
          >
            thread
          </CellLink>
        )}
      </span>
    ),
  },
  {
    key: "source",
    header: "Source",
    className: "w-[164px] text-muted-foreground-1",
    cell: (e) => (e.source ? (LEDGER_SOURCE_LABEL[e.source] ?? e.source) : "—"),
  },
  {
    key: "minutes",
    header: "Machine minutes",
    className: "w-[132px] text-right tabular-nums text-muted-foreground-1",
    skeleton: "w-10",
    cell: (e) =>
      e.machineMinutes !== 0 ? (
        formatCount(e.machineMinutes)
      ) : (
        <span className="text-muted-foreground-3">—</span>
      ),
  },
  {
    key: "amount",
    header: "Amount",
    className: "w-[108px] text-right tabular-nums",
    cell: (e) => {
      const amount = ledgerAmount(e);
      return (
        <span
          className={cn(
            "font-medium",
            amount.tone === "credit" && "text-success",
            amount.tone === "debit" && "text-destructive",
            amount.tone === "neutral" && "text-muted-foreground-2",
          )}
        >
          {amount.text}
        </span>
      );
    },
  },
];

export function BillingLedgerTable({
  title = "Recent ledger",
  skeletonRows = 6,
}: {
  title?: string;
  skeletonRows?: number;
}): React.JSX.Element {
  const query = useLedger();
  const { rows, footer } = useCursorRows(query);
  return (
    <AdminTable
      title={title}
      columns={BILLING_LEDGER_COLUMNS}
      rows={rows}
      rowKey={(e) => String(e.id)}
      loading={query.isLoading}
      error={query.error}
      skeletonRows={skeletonRows}
      empty="No billing activity yet."
      minWidth={780}
      footer={<LoadMoreFooter noun="entries" {...footer} />}
    />
  );
}
