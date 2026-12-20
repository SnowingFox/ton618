import * as React from "react";
import { ShieldCheck } from "lucide-react";
import {
  useLedger,
  useUpdateBillingPolicy,
  type BillingAccount,
  type BillingPolicyInput,
  type LedgerEntry,
  type Workspace,
} from "@ton618/core";
import {
  ModelName,
  OptionCard,
  SelectionIndicator,
  SettingsCard,
  SettingsRow,
  SettingsSection,
  Skeleton,
  cn,
  toast,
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
// Billing Policy Card (Out-of-Credits Policy + Credits Fallback)
// ---------------------------------------------------------------------------

function outOfCreditsOptions(official: boolean): readonly {
  value: NonNullable<BillingPolicyInput["outOfCreditsPolicy"]>;
  label: string;
  description: string;
}[] {
  return [
    {
      value: "block",
      label: official
        ? "Block new cloud runs & official calls"
        : "Block new cloud runs",
      description: official
        ? "Stop starting Cloud sandboxes and official model requests once allowances and balance reach $0."
        : "Stop starting Cloud sandboxes once allowances and balance reach $0.",
    },
    {
      value: "allow_overdraft",
      label: "Allow overdraft",
      description: official
        ? "Keep Cloud and official model calls running smoothly even if balance drops below $0."
        : "Keep Cloud sandboxes running smoothly even if balance drops below $0.",
    },
  ];
}

const CREDITS_FALLBACK_OPTIONS: readonly {
  value: NonNullable<BillingPolicyInput["creditsFallback"]>;
  label: string;
  description: string;
}[] = [
  {
    value: "ask_before_credits",
    label: "Ask before platform credits",
    description:
      "Prompt before falling back from personal subscriptions or BYOK keys to workspace credits.",
  },
  {
    value: "auto_credits",
    label: "Use platform credits automatically",
    description:
      "Seamlessly fall back to workspace credits when a personal connection is unavailable.",
  },
  {
    value: "block",
    label: "Never use platform credits",
    description:
      "Only allow local machines, SSH devboxes, personal subscriptions, and BYOK keys.",
  },
];

export function BillingPolicyCard({
  account,
  workspace,
  loading,
  canManage,
}: {
  account: BillingAccount | undefined;
  workspace: Workspace | undefined;
  loading: boolean;
  canManage: boolean;
}): React.JSX.Element {
  const updatePolicy = useUpdateBillingPolicy();
  const official = account?.officialRoutes !== false;
  const currentOutOfCredits = account?.outOfCreditsPolicy ?? "block";
  const currentFallback = workspace?.creditsFallback ?? "ask_before_credits";

  const handleUpdate = (patch: BillingPolicyInput, label: string) => {
    if (!canManage || updatePolicy.isPending) return;
    updatePolicy.mutate(patch, {
      onSuccess: () => toast.success(`Updated ${label}`),
      onError: (err) => toast.error(err.message),
    });
  };

  return (
    <SettingsSection
      title="Out-of-credits & fallback policy"
      description="Control what happens when workspace allowances run out or when a personal connection isn’t active."
    >
      <SettingsCard>
        <div className="flex flex-col gap-3 px-4 py-3.5">
          <div className="flex items-center justify-between gap-2">
            <span className="text-label font-medium text-foreground">
              Out-of-credits behavior
            </span>
            {!canManage && (
              <span className="inline-flex items-center gap-1 text-micro text-muted-foreground-2">
                <ShieldCheck className="size-3" />
                <span>Admin only</span>
              </span>
            )}
          </div>
          {loading ? (
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <Skeleton className="h-[68px] w-full rounded-lg" />
              <Skeleton className="h-[68px] w-full rounded-lg" />
            </div>
          ) : (
            <div
              role="radiogroup"
              aria-label="Out-of-credits behavior"
              className="grid grid-cols-1 gap-2 sm:grid-cols-2"
            >
              {outOfCreditsOptions(official).map((opt) => {
                const active = currentOutOfCredits === opt.value;
                // Overdraft runs past $0 on credit nobody collects: only the server operator
                // may turn it on (TON-106). Anyone who manages billing may turn it off.
                const operatorOnly =
                  opt.value === "allow_overdraft" && !account?.operator;
                return (
                  <OptionCard
                    key={opt.value}
                    selected={active}
                    disabled={
                      !canManage ||
                      updatePolicy.isPending ||
                      (operatorOnly && !active)
                    }
                    onClick={() => {
                      if (active) return;
                      handleUpdate(
                        { outOfCreditsPolicy: opt.value },
                        "out-of-credits policy",
                      );
                    }}
                    className="flex min-h-[68px] flex-col gap-1 px-3 py-2.5"
                  >
                    <span className="flex items-center justify-between gap-2 text-caption font-medium text-foreground">
                      <span>{opt.label}</span>
                      <SelectionIndicator checked={active} />
                    </span>
                    <span className="pr-6 text-micro leading-snug text-muted-foreground-2">
                      {operatorOnly && !active
                        ? "Only the server operator can allow overdraft."
                        : opt.description}
                    </span>
                  </OptionCard>
                );
              })}
            </div>
          )}
        </div>

        <SettingsRow
          title="Credits fallback"
          description="How requests behave when a member doesn't have an active BYOK key or Desktop Magpie relay."
          control={
            loading ? (
              <Skeleton className="h-8 w-52 rounded-md" />
            ) : (
              <div
                role="radiogroup"
                aria-label="Credits fallback"
                className="flex w-full flex-col gap-1.5 sm:w-auto sm:min-w-[240px]"
              >
                {CREDITS_FALLBACK_OPTIONS.map((opt) => {
                  const active = currentFallback === opt.value;
                  return (
                    <OptionCard
                      key={opt.value}
                      selected={active}
                      disabled={!canManage || updatePolicy.isPending}
                      onClick={() => {
                        if (active) return;
                        handleUpdate(
                          { creditsFallback: opt.value },
                          "credits fallback",
                        );
                      }}
                      title={opt.description}
                      className={cn(
                        "flex items-center justify-between gap-2 rounded-md px-2.5 py-1.5 text-caption",
                        active
                          ? "font-medium text-foreground"
                          : "text-muted-foreground-1 hover:text-foreground",
                      )}
                    >
                      <span className="truncate">{opt.label}</span>
                      <SelectionIndicator checked={active} className="size-3.5" />
                    </OptionCard>
                  );
                })}
              </div>
            )
          }
        />
      </SettingsCard>
    </SettingsSection>
  );
}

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
