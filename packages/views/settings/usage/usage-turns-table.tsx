import * as React from "react";
import { ArrowDown, ChevronLeft, ChevronRight } from "lucide-react";
import type { UsageTurnRow } from "@ton618/core";
import { IconButton, Button, HarnessLogo, ModelName, SpinningLoader, cn } from "@ton618/ui";
import { formatDurationMs } from "../../common/format";
import { AppLink } from "../../navigation";
import { formatTokenCount, formatUsd } from "./usage-model";

const PAGE_SIZE = 20;

type SortKey = "time" | "tokens" | "cost";

const TIME_FMT = new Intl.DateTimeFormat(undefined, {
  month: "short",
  day: "numeric",
  hour: "numeric",
  minute: "2-digit",
});

export interface UsageTurnsTableProps {
  turns: readonly UsageTurnRow[];
  /** Server cap reached: offer loading a larger window. */
  canLoadMore: boolean;
  loadingMore: boolean;
  onLoadMore: () => void;
  modelName: (key: string) => string;
}

export const UsageTurnsTable = React.memo(function UsageTurnsTable({
  turns,
  canLoadMore,
  loadingMore,
  onLoadMore,
  modelName,
}: UsageTurnsTableProps): React.JSX.Element {
  const [sort, setSort] = React.useState<SortKey>("time");
  const [page, setPage] = React.useState(0);

  const sorted = React.useMemo(() => {
    const copy = turns.map((turn, index) => ({ turn, index }));
    copy.sort((a, b) => {
      if (sort === "tokens") return b.turn.totalTokens - a.turn.totalTokens;
      if (sort === "cost") return b.turn.costUsd - a.turn.costUsd;
      return Date.parse(b.turn.createdAt) - Date.parse(a.turn.createdAt);
    });
    return copy;
  }, [sort, turns]);

  const pageCount = Math.max(1, Math.ceil(sorted.length / PAGE_SIZE));
  React.useEffect(() => {
    if (page > pageCount - 1) setPage(pageCount - 1);
  }, [page, pageCount]);
  const rows = sorted.slice(page * PAGE_SIZE, page * PAGE_SIZE + PAGE_SIZE);

  const header = (key: SortKey | null, label: string, className?: string) => (
    <th
      scope="col"
      className={cn(
        "h-8 px-3 text-left text-micro font-medium whitespace-nowrap text-muted-foreground-2",
        className,
      )}
    >
      {key ? (
        <Button variant="ghost"
          type="button"
          onClick={() => {
            setSort(key);
            setPage(0);
          }}
          className={cn(
            "inline-flex cursor-pointer items-center gap-1 transition-colors hover:text-foreground",
            sort === key && "text-foreground",
          )}
        >
          {label}
          {sort === key && <ArrowDown className="size-3" />}
        </Button>
      ) : (
        label
      )}
    </th>
  );

  return (
    <section className="flex min-w-0 flex-col overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
      <div className="flex items-center justify-between gap-3 px-4 py-3">
        <h3 className="text-label font-medium text-foreground">Turns</h3>
        <span className="text-caption text-muted-foreground-2 tabular-nums">
          {turns.length}
          {canLoadMore ? "+" : ""} {turns.length === 1 ? "turn" : "turns"}
        </span>
      </div>

      {turns.length === 0 ? (
        <div className="border-t-[0.5px] border-border-1 px-4 py-10 text-center text-caption text-muted-foreground-2">
          No turns in this range.
        </div>
      ) : (
        <>
        {/* Narrow containers: stacked rows, never a page-level horizontal scroll. */}
        <div className="flex flex-col border-t-[0.5px] border-border-1 @2xl:hidden">
          <div className="flex items-center gap-1 border-b-[0.5px] border-border-1 px-3 py-1.5 text-micro text-muted-foreground-2">
            <span className="mr-1">Sort</span>
            {(["time", "tokens", "cost"] as const).map((key) => (
              <Button variant="ghost"
                key={key}
                type="button"
                aria-pressed={sort === key}
                onClick={() => {
                  setSort(key);
                  setPage(0);
                }}
                className={cn(
                  "h-7 cursor-pointer rounded-md px-2 font-medium capitalize transition-colors",
                  sort === key ? "bg-card text-foreground shadow-plate" : "hover:text-foreground",
                )}
              >
                {key}
              </Button>
            ))}
          </div>
          {rows.map(({ turn, index }) => (
            <AppLink
              key={`${turn.turnId}-${index}-m`}
              to={`/threads/${turn.threadId}`}
              className="flex min-w-0 flex-col gap-1 border-b border-border-1/70 px-4 py-2.5 last:border-b-0 active:bg-section/60"
            >
              <div className="flex min-w-0 items-baseline gap-3">
                <span className="min-w-0 flex-1 truncate text-label text-foreground">
                  {turn.threadTitle || "Untitled thread"}
                </span>
                <span className="shrink-0 text-label text-foreground tabular-nums">{formatUsd(turn.costUsd)}</span>
              </div>
              <div className="flex min-w-0 items-center gap-1.5 text-micro text-muted-foreground-2 tabular-nums">
                <HarnessLogo harness={turn.harness as never} size={11} className="shrink-0" />
                <ModelName name={modelName(turn.model)} model={`${turn.model} ${modelName(turn.model)}`} size={11} title={turn.model} />
                <span className="ml-auto shrink-0">{TIME_FMT.format(new Date(turn.createdAt))}</span>
              </div>
              <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-0.5 text-micro text-muted-foreground-3 tabular-nums">
                <span className="text-muted-foreground-1">{formatTokenCount(turn.totalTokens)} tokens</span>
                <span>
                  {formatTokenCount(turn.inputTokens)} in · {formatTokenCount(turn.outputTokens)} out
                </span>
                <span>{formatTokenCount(turn.cacheReadTokens + turn.cacheWriteTokens)} cache</span>
                {turn.durationMs ? <span>{formatDurationMs(turn.durationMs)}</span> : null}
              </div>
            </AppLink>
          ))}
        </div>
        <div className="hidden overflow-x-auto border-t-[0.5px] border-border-1 @2xl:block">
          <table className="w-full min-w-[600px] table-fixed border-collapse text-caption">
            <thead className="border-b-[0.5px] border-border-1">
              <tr>
                {header("time", "Time", "w-[112px]")}
                {header(null, "Thread · model")}
                {header("tokens", "Tokens", "w-[132px] text-right")}
                {header(null, "Cache", "w-[72px] text-right")}
                {header("cost", "Cost", "w-[76px] text-right")}
                {header(null, "Duration", "w-[80px] text-right")}
              </tr>
            </thead>
            <tbody className="divide-y-[0.5px] divide-border-1">
              {rows.map(({ turn, index }) => (
                <tr
                  key={`${turn.turnId}-${index}`}
                  className="transition-colors hover:bg-row-hover"
                >
                  <td className="px-3 py-2 whitespace-nowrap text-muted-foreground-2 tabular-nums">
                    {TIME_FMT.format(new Date(turn.createdAt))}
                  </td>
                  <td className="max-w-0 px-3 py-2">
                    <AppLink
                      to={`/threads/${turn.threadId}`}
                      className="block truncate text-foreground underline-offset-2 hover:underline"
                      title={turn.threadTitle}
                    >
                      {turn.threadTitle || "Untitled thread"}
                    </AppLink>
                    <span className="mt-0.5 flex min-w-0 items-center gap-1.5 text-micro text-muted-foreground-2">
                      <HarnessLogo harness={turn.harness as never} size={11} className="shrink-0" />
                      <ModelName name={modelName(turn.model)} model={`${turn.model} ${modelName(turn.model)}`} size={11} title={turn.model} />
                    </span>
                  </td>
                  <td className="px-3 py-2 text-right whitespace-nowrap tabular-nums">
                    <span className="block text-foreground">{formatTokenCount(turn.totalTokens)}</span>
                    <span className="block text-micro text-muted-foreground-3">
                      {formatTokenCount(turn.inputTokens)} in · {formatTokenCount(turn.outputTokens)} out
                    </span>
                  </td>
                  <td className="px-3 py-2 text-right whitespace-nowrap text-muted-foreground-2 tabular-nums">
                    {formatTokenCount(turn.cacheReadTokens + turn.cacheWriteTokens)}
                  </td>
                  <td className="px-3 py-2 text-right whitespace-nowrap text-foreground tabular-nums">
                    {formatUsd(turn.costUsd)}
                  </td>
                  <td className="px-3 py-2 text-right whitespace-nowrap text-muted-foreground-2 tabular-nums">
                    {turn.durationMs ? formatDurationMs(turn.durationMs) : "—"}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        </>
      )}

      {(pageCount > 1 || canLoadMore) && (
        <div className="flex items-center justify-between gap-3 border-t-[0.5px] border-border-1 px-4 py-2">
          <span className="text-micro text-muted-foreground-2 tabular-nums">
            {page * PAGE_SIZE + 1}–{Math.min(sorted.length, (page + 1) * PAGE_SIZE)} of {sorted.length}
          </span>
          <div className="flex items-center gap-1">
            {canLoadMore && page === pageCount - 1 && (
              <Button type="button" variant="ghost" size="xs" disabled={loadingMore} onClick={onLoadMore}>
                {loadingMore && <SpinningLoader size={11} />}
                Load older
              </Button>
            )}
            <IconButton
              type="button"
              variant="ghost"
              size="icon-xs"
              label="Previous page"
              disabled={page === 0}
              onClick={() => setPage((p) => Math.max(0, p - 1))}
            >
              <ChevronLeft className="size-3.5" />
            </IconButton>
            <IconButton
              type="button"
              variant="ghost"
              size="icon-xs"
              label="Next page"
              disabled={page >= pageCount - 1}
              onClick={() => setPage((p) => Math.min(pageCount - 1, p + 1))}
            >
              <ChevronRight className="size-3.5" />
            </IconButton>
          </div>
        </div>
      )}
    </section>
  );
});
