import * as React from "react";
import { X } from "lucide-react";
import type { GatewayRequestLog } from "@ton618/core";
import { useGatewayRequests } from "@ton618/core";
import { Button, ProviderLogo } from "@ton618/ui";
import { formatTokenCount } from "../settings/usage/usage-model";
import { guessModelLogo } from "../settings/usage/usage-sections";
import { formatLatency, formatMicros, formatTimestamp } from "./admin-format";
import {
  AdminPageHeader,
  AdminTable,
  CellLink,
  LoadMoreFooter,
  Pill,
  Segmented,
  useCursorRows,
  type AdminColumn,
} from "./admin-shared";

type StatusFilter = "all" | "errors";

const STATUS_FILTERS: readonly { id: StatusFilter; label: string }[] = [
  { id: "all", label: "All" },
  { id: "errors", label: "Errors" },
];

function principalLabel(r: GatewayRequestLog): string {
  if (r.apiKeyId) return r.apiKeyId;
  return r.principalKind === "turn" ? "turn token" : r.principalKind;
}

export function AdminGatewayPage(): React.JSX.Element {
  const [apiKeyId, setApiKeyId] = React.useState<string>("");
  const [status, setStatus] = React.useState<StatusFilter>("all");
  const query = useGatewayRequests({ apiKeyId: apiKeyId || undefined });
  const { rows, footer } = useCursorRows(query);
  const visible = React.useMemo(
    () => (status === "errors" ? rows.filter((r) => r.status >= 400 || Boolean(r.error)) : rows),
    [rows, status],
  );

  const columns: AdminColumn<GatewayRequestLog>[] = [
    {
      key: "time",
      header: "Time",
      className: "w-[132px] text-muted-foreground-2 tabular-nums",
      cell: (r) => formatTimestamp(r.time),
    },
    {
      key: "principal",
      header: "Principal",
      className: "w-[152px]",
      cell: (r) =>
        r.apiKeyId ? (
          <button
            type="button"
            title={`Only show ${r.apiKeyId}`}
            onClick={() => setApiKeyId(r.apiKeyId ?? "")}
            className="max-w-full cursor-pointer truncate font-mono text-[11px] text-foreground underline-offset-2 hover:underline"
          >
            {r.apiKeyId}
          </button>
        ) : r.turnId ? (
          <CellLink to={`/admin/runs/${r.turnId}`} className="text-muted-foreground-1">
            {principalLabel(r)}
          </CellLink>
        ) : (
          <span className="text-muted-foreground-1">{principalLabel(r)}</span>
        ),
    },
    {
      key: "route",
      header: "Route",
      className: "w-[176px]",
      cell: (r) => (
        <span className="flex min-w-0 flex-col leading-tight">
          <span className="truncate text-foreground">{r.route}</span>
          <span className="truncate font-mono text-[10.5px] text-muted-foreground-2">{r.endpoint}</span>
        </span>
      ),
    },
    {
      key: "model",
      header: "Model",
      cell: (r) => (
        <span className="inline-flex min-w-0 items-center gap-1.5 text-muted-foreground-1">
          <ProviderLogo provider={guessModelLogo(r.model)} size={12} mono className="shrink-0" />
          <span className="truncate" title={r.model}>
            {r.model || "—"}
          </span>
        </span>
      ),
    },
    {
      key: "status",
      header: "Status",
      className: "w-[96px]",
      skeleton: "w-10",
      cell: (r) => (
        <span title={r.error} className="inline-flex items-center gap-1.5">
          <Pill tone={r.status >= 500 || r.error ? "danger" : r.status >= 400 ? "warn" : "neutral"}>{r.status}</Pill>
          {r.stream && <span className="text-micro text-muted-foreground-3">sse</span>}
        </span>
      ),
    },
    {
      key: "latency",
      header: "Latency · TTFB",
      className: "w-[124px] text-right tabular-nums",
      cell: (r) => (
        <span>
          <span className="text-foreground">{formatLatency(r.latencyMs)}</span>
          <span className="text-muted-foreground-3"> · {r.stream ? formatLatency(r.ttfbMs) : "—"}</span>
        </span>
      ),
    },
    {
      key: "tokens",
      header: "Tokens in · out",
      className: "w-[128px] text-right tabular-nums",
      cell: (r) => (
        <span
          className="text-muted-foreground-1"
          title={`${r.inputTokens.toLocaleString()} in · ${r.outputTokens.toLocaleString()} out · ${r.cacheReadTokens.toLocaleString()} cache read · ${r.cacheWriteTokens.toLocaleString()} cache write`}
        >
          {formatTokenCount(r.inputTokens)} · {formatTokenCount(r.outputTokens)}
        </span>
      ),
    },
    {
      key: "cost",
      header: "Cost",
      className: "w-[88px] text-right tabular-nums",
      cell: (r) => <span className="text-foreground">{formatMicros(r.costMicros)}</span>,
    },
  ];

  return (
    <div className="flex min-w-0 flex-col gap-6">
      <AdminPageHeader
        title="Gateway"
        description="Every model call through the official gateway and route proxies, newest first."
        actions={
          <div className="flex flex-wrap items-center gap-2">
            {apiKeyId && (
              <Button type="button" variant="outline" size="xs" onClick={() => setApiKeyId("")}>
                <span className="font-mono text-[11px]">{apiKeyId}</span>
                <X className="size-3" />
              </Button>
            )}
            <Segmented label="Status" options={STATUS_FILTERS} value={status} onChange={setStatus} />
          </div>
        }
      />
      <AdminTable
        columns={columns}
        rows={visible}
        rowKey={(r) => r.id}
        loading={query.isLoading}
        error={query.error}
        skeletonRows={10}
        empty={
          status === "errors"
            ? "No failed requests among the loaded rows."
            : apiKeyId
              ? "No requests from this API key."
              : "No gateway requests yet."
        }
        minWidth={1100}
        footer={<LoadMoreFooter noun="requests" {...footer} />}
      />
    </div>
  );
}
